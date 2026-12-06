package analyze

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/printer"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/dotcommander/pan/internal/config"
)

// Skip reasons recorded in Status.Skipped entries formatted "<path> (<reason>)".
const (
	reasonExcluded  = "excluded"
	reasonSymlink   = "symlink"
	reasonIrregular = "irregular"
	reasonOversized = "oversized"
	reasonStatError = "stat-error"
	reasonWalkError = "walk-error"
	reasonReadError = "read-error"
)

// Limit reasons recorded in Status.Limits when a bound truncates discovery.
const (
	limitMaxFiles      = "max_files"
	limitMaxFileBytes  = "max_file_bytes"
	limitMaxTotalBytes = "max_total_bytes"
	limitMaxNodes      = "max_nodes"
)

// Bounds on reported diagnostics and skipped entries keep the snapshot itself
// bounded regardless of repository shape. Totals are preserved via
// Status.SkippedCount and a trailing sentinel entry.
const (
	maxSkippedReported = 100
	maxDiagnosticsKept = 100
)

// Build walks root within cfg's bounds and returns a finalized snapshot.
// Discovery is bounded by file count, per-file size, cumulative size, and
// graph nodes; every truncation is reported explicitly through Status.Limits,
// and every skipped path through Status.Skipped. The result is deterministic:
// two runs over the same tree produce deeply equal snapshots.
func Build(ctx context.Context, root string, cfg config.Config) (Snapshot, error) {
	return build(ctx, root, cfg, true, false)
}

// Capture builds a snapshot from bounded source bytes without a live Go loader.
func Capture(ctx context.Context, root string, cfg config.Config) (Snapshot, error) {
	return build(ctx, root, cfg, false, false)
}

func build(ctx context.Context, root string, cfg config.Config, semanticGo, goProjection bool) (Snapshot, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return Snapshot{}, fmt.Errorf("resolve root: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return Snapshot{}, fmt.Errorf("repository root must be a directory: %s", root)
	}
	before, err := stamps(ctx, root, cfg, goProjection)
	if err != nil {
		return Snapshot{}, err
	}
	b := &builder{ctx: ctx, cfg: cfg.Normalized(), complete: true, goProjection: goProjection}
	scope, scopeErr := os.OpenRoot(root)
	if scopeErr != nil {
		return Snapshot{}, fmt.Errorf("open repository root: %w", scopeErr)
	}
	defer func() { _ = scope.Close() }()
	b.scope = scope
	defer b.treeSitter.close()
	b.snap = Snapshot{Root: root, Captured: make(map[string][]byte), GoSyntax: newGoSyntax()}
	if walkErr := filepath.WalkDir(root, b.visit); walkErr != nil {
		return Snapshot{}, fmt.Errorf("walk repository: %w", walkErr)
	}
	out := b.finalizeWithGo(semanticGo)
	after, err := stamps(ctx, root, cfg, goProjection)
	if err != nil {
		return Snapshot{}, err
	}
	for path := range b.readSkipped {
		delete(before, path)
	}
	comparison := make(map[string]FileStamp, len(after))
	for path, stamp := range after {
		if !b.readSkipped[path] {
			comparison[path] = stamp
		}
	}
	if changedStamps(before, comparison) {
		return Snapshot{}, errors.New("repository_changed_during_capture")
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	out.CapturedStamps = after
	return out, nil
}

func changedStamps(a, b map[string]FileStamp) bool {
	if len(a) != len(b) {
		return true
	}
	for p, x := range a {
		y, ok := b[p]
		if !ok || x.Size != y.Size || !x.ModTime.Equal(y.ModTime) {
			return true
		}
	}
	return false
}

// builder accumulates one analysis pass. It is confined to Build and its
// methods; only the finalized Snapshot escapes.
type builder struct {
	goProjection bool
	scope        *os.Root
	treeSitter   treeSitterAnalysis
	ctx          context.Context
	cfg          config.Config
	resolver     *ModuleResolver
	snap         Snapshot
	total        int64
	nodes        int
	complete     bool
	limits       []string
	skipped      []string
	diags        []Diagnostic
	references   map[string][]sourceReference
	bindings     map[string][]sourceBinding
	shadows      map[string]map[string]bool
	readSkipped  map[string]bool
}

func (b *builder) visit(path string, d fs.DirEntry, walkErr error) error {
	if err := b.ctx.Err(); err != nil {
		return err
	}
	rel, err := filepath.Rel(b.snap.Root, path)
	if err != nil {
		return err
	}
	slashRel := filepath.ToSlash(rel)
	if walkErr != nil {
		if rel == "." {
			return walkErr
		}
		b.skip(slashRel, reasonWalkError)
		return nil
	}
	if rel == "." {
		return nil
	}
	if b.goProjection {
		if d.IsDir() && goProjectionExcludedDir(d.Name()) {
			return b.visitExcluded(slashRel, d)
		}
		if !d.IsDir() && !strings.HasSuffix(slashRel, ".go") && slashRel != "go.mod" && slashRel != "package.json" {
			return nil
		}
	}
	if excludedEntry(slashRel, d.IsDir(), b.cfg.Exclude, b.cfg.IncludePaths) {
		return b.visitExcluded(slashRel, d)
	}
	if d.IsDir() {
		b.snap.Directories = append(b.snap.Directories, slashRel)
	}
	_, admitted, walkAction := b.admitEntry(slashRel, d)
	if walkAction != nil {
		return walkAction
	}
	if !admitted {
		return nil
	}
	limit := min(b.captureFileLimit(slashRel), b.cfg.MaxTotalBytes-b.total)
	var contents []byte
	var readErr error
	if b.scope != nil {
		contents, readErr = readCaptureInRoot(b.scope, filepath.FromSlash(slashRel), limit)
	} else {
		contents, readErr = readCapture(path, limit)
	}
	if err := b.ctx.Err(); err != nil {
		return err
	}
	if readErr != nil {
		b.skip(slashRel, reasonReadError)
		if b.readSkipped == nil {
			b.readSkipped = make(map[string]bool)
		}
		b.readSkipped[slashRel] = true
		b.diag(Diagnostic{Level: diagnosticWarning, Message: fmt.Sprintf("read %s: %v", slashRel, readErr), Location: &Location{Path: slashRel}})
		return nil
	}
	b.total += int64(len(contents))
	file := File{Path: slashRel, Language: LanguageForPath(rel), Size: int64(len(contents)), Generated: generated(path)}
	b.snap.Files = append(b.snap.Files, file)
	b.snap.Captured[file.Path] = contents
	b.parseSource(file, contents)
	return nil
}

// visitExcluded records one excluded entry and stops the walk below
// excluded directories.
func (b *builder) visitExcluded(slashRel string, d fs.DirEntry) error {
	b.skip(slashRel, reasonExcluded)
	if d.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

// admitEntry applies the per-entry eligibility checks in walk order: plain
// directories descend without admission, symlinks and irregular entries are
// skipped, and the file-count and size bounds truncate discovery. It reports
// whether the entry is admitted for capture plus the walk continuation error
// (nil or fs.SkipAll) when the entry was skipped or truncated the walk.
func (b *builder) admitEntry(slashRel string, d fs.DirEntry) (fs.FileInfo, bool, error) {
	if d.IsDir() {
		return nil, false, nil
	}
	if d.Type()&fs.ModeSymlink != 0 {
		b.skip(slashRel, reasonSymlink)
		return nil, false, nil
	}
	if !d.Type().IsRegular() {
		b.skip(slashRel, reasonIrregular)
		return nil, false, nil
	}
	if len(b.snap.Files) >= b.cfg.MaxFiles {
		b.limit(limitMaxFiles)
		return nil, false, fs.SkipAll
	}
	info, ok := entryInfo(d)
	if !ok {
		b.skip(slashRel, reasonStatError)
		return nil, false, nil
	}
	if info.Size() > b.captureFileLimit(slashRel) {
		b.skip(slashRel, reasonOversized)
		b.limit(limitMaxFileBytes)
		return nil, false, nil
	}
	if b.total+info.Size() > b.cfg.MaxTotalBytes {
		b.limit(limitMaxTotalBytes)
		return nil, false, fs.SkipAll
	}
	return info, true, nil
}

func (b *builder) captureFileLimit(path string) int64 {
	if b.goProjection && (path == "go.mod" || path == "package.json") {
		return 1_000_000
	}
	return b.cfg.MaxFileBytes
}

func (b *builder) parseSource(file File, contents []byte) {
	if file.Language == LanguageGo {
		b.parseGoBytes(contents, file.Path)
		return
	}
	if b.goProjection {
		return
	}
	parsed, err := b.treeSitter.parse(contents, file.Path, file.Language)
	b.admitParsedSource(file, parsed, err)
}

func (b *builder) admitParsedSource(file File, parsed parsedSource, err error) {
	if err != nil {
		b.complete = false
		b.diag(Diagnostic{Level: diagnosticWarning, Message: err.Error(), Location: &Location{Path: file.Path}})
		return
	}
	for _, symbol := range parsed.Symbols {
		b.addSymbol(symbol)
	}
	for _, imported := range parsed.Imports {
		b.addEdge(Edge{From: file.Path, To: imported, Kind: "imports", Confidence: ConfidenceSyntactic, Location: Location{Path: file.Path, Line: 1}})
	}
	if len(parsed.References) > 0 {
		if b.references == nil {
			b.references = make(map[string][]sourceReference)
		}
		b.references[file.Path] = append(b.references[file.Path], parsed.References...)
	}
	if len(parsed.Bindings) > 0 {
		if b.bindings == nil {
			b.bindings = make(map[string][]sourceBinding)
		}
		b.bindings[file.Path] = parsed.Bindings
	}
	if len(parsed.Shadows) > 0 {
		if b.shadows == nil {
			b.shadows = make(map[string]map[string]bool)
		}
		b.shadows[file.Path] = parsed.Shadows
	}
}

func (b *builder) parseGoBytes(contents []byte, rel string) {
	if b.snap.GoSyntax == nil {
		b.snap.GoSyntax = newGoSyntax()
	}
	file, err := b.snap.GoSyntax.parse(rel, contents, b.goProjection)
	fset := b.snap.GoSyntax.FileSet
	if err != nil {
		b.complete = false
		b.diag(Diagnostic{Level: diagnosticWarning, Message: err.Error(), Location: &Location{Path: rel}})
		return
	}
	if b.goProjection {
		return
	}
	pkg := file.Name.Name
	for _, imp := range file.Imports {
		b.addEdge(Edge{From: rel, To: strings.Trim(imp.Path.Value, "\""), Kind: "imports", Confidence: ConfidenceSyntactic, Location: locate(fset, imp.Pos(), rel)})
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			b.addSymbol(goFuncSymbol(fset, rel, pkg, d))
			b.addCallEdges(fset, rel, d)
		case *ast.GenDecl:
			for _, symbol := range goGenSymbols(fset, rel, pkg, d) {
				b.addSymbol(symbol)
			}
		}
	}
}

// addCallEdges records lexical call edges from one function body. Call edges
// match by bare callee name, so they are lower-confidence evidence than the
// semantic import edges recorded from file.Imports.
func (b *builder) addCallEdges(fset *token.FileSet, rel string, fn *ast.FuncDecl) {
	if fn.Body == nil {
		return
	}
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if name := callName(call.Fun); name != "" {
			position := fset.Position(call.Pos())
			b.addEdge(Edge{From: fn.Name.Name, To: name, Kind: "calls", Confidence: ConfidenceLexical, Location: Location{Path: rel, Line: position.Line, Column: position.Column}})
		}
		return true
	})
}

func (b *builder) addSymbol(symbol Symbol) {
	if b.nodeFull() {
		return
	}
	b.snap.Symbols = append(b.snap.Symbols, symbol)
	b.nodes++
}

func (b *builder) addEdge(edge Edge) {
	if b.nodeFull() {
		return
	}
	b.snap.Edges = append(b.snap.Edges, edge)
	b.nodes++
}

func (b *builder) nodeFull() bool {
	if b.nodes >= b.cfg.MaxNodes {
		b.limit(limitMaxNodes)
		return true
	}
	return false
}

func (b *builder) skip(rel, reason string) {
	b.skipped = append(b.skipped, rel+" ("+reason+")")
	if reason == reasonWalkError || reason == reasonStatError || reason == reasonReadError {
		b.complete = false
	}
}

func (b *builder) limit(reason string) {
	b.limits = append(b.limits, reason)
	b.complete = false
}

func (b *builder) diag(d Diagnostic) {
	b.diags = append(b.diags, d)
}

// finalizeWithGo sorts, dedupes, and caps all accumulated state into an immutable
// snapshot. It must be called at most once, after the walk completes.
func (b *builder) finalizeWithGo(semanticGo bool) Snapshot {
	if semanticGo {
		b.addSemanticGoCalls()
	}
	if !b.goProjection {
		b.resolveReferences()
	}
	s := b.snap
	sort.Slice(s.Files, func(i, j int) bool { return s.Files[i].Path < s.Files[j].Path })
	sort.Slice(s.Symbols, func(i, j int) bool {
		if s.Symbols[i].Location.Path != s.Symbols[j].Location.Path {
			return s.Symbols[i].Location.Path < s.Symbols[j].Location.Path
		}
		if s.Symbols[i].Location.Line != s.Symbols[j].Location.Line {
			return s.Symbols[i].Location.Line < s.Symbols[j].Location.Line
		}
		return s.Symbols[i].Name < s.Symbols[j].Name
	})
	sort.Slice(s.Edges, func(i, j int) bool {
		if s.Edges[i].From != s.Edges[j].From {
			return s.Edges[i].From < s.Edges[j].From
		}
		if s.Edges[i].To != s.Edges[j].To {
			return s.Edges[i].To < s.Edges[j].To
		}
		if s.Edges[i].Kind != s.Edges[j].Kind {
			return s.Edges[i].Kind < s.Edges[j].Kind
		}
		if s.Edges[i].Symbol != s.Edges[j].Symbol {
			return s.Edges[i].Symbol < s.Edges[j].Symbol
		}
		if s.Edges[i].Location.Path != s.Edges[j].Location.Path {
			return s.Edges[i].Location.Path < s.Edges[j].Location.Path
		}
		if s.Edges[i].Location.Line != s.Edges[j].Location.Line {
			return s.Edges[i].Location.Line < s.Edges[j].Location.Line
		}
		return s.Edges[i].Location.Column < s.Edges[j].Location.Column
	})
	skipped := sortedUnique(b.skipped)
	if len(skipped) > maxSkippedReported {
		sentinel := fmt.Sprintf("... (%d more skipped)", len(skipped)-maxSkippedReported)
		skipped = append(skipped[:maxSkippedReported:maxSkippedReported], sentinel)
	}
	s.Status = Status{
		Complete:     b.complete,
		Limits:       sortedUnique(b.limits),
		Skipped:      skipped,
		SkippedCount: len(b.skipped),
	}
	diags := sortedDiagnostics(b.diags)
	if len(diags) > maxDiagnosticsKept {
		suppressed := len(diags) - maxDiagnosticsKept
		summary := Diagnostic{Level: "info", Message: fmt.Sprintf("%d additional diagnostics suppressed", suppressed)}
		diags = append(diags[:maxDiagnosticsKept:maxDiagnosticsKept], summary)
	}
	s.Diagnostics = diags
	s.SchemaVersion = SchemaVersion
	return s
}

func sortedUnique(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := slices.Clone(values)
	slices.Sort(out)
	return slices.Compact(out)
}

func sortedDiagnostics(diags []Diagnostic) []Diagnostic {
	if len(diags) == 0 {
		return nil
	}
	out := slices.Clone(diags)
	sort.Slice(out, func(i, j int) bool { return diagLess(out[i], out[j]) })
	seen := make(map[string]struct{}, len(out))
	deduped := out[:0]
	for _, d := range out {
		key := diagKey(d)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		deduped = append(deduped, d)
	}
	return deduped
}

func diagLess(a, b Diagnostic) bool {
	ap, al, bp, bl := "", 0, "", 0
	if a.Location != nil {
		ap, al = a.Location.Path, a.Location.Line
	}
	if b.Location != nil {
		bp, bl = b.Location.Path, b.Location.Line
	}
	if ap != bp {
		return ap < bp
	}
	if al != bl {
		return al < bl
	}
	if a.Level != b.Level {
		return a.Level < b.Level
	}
	return a.Message < b.Message
}

func diagKey(d Diagnostic) string {
	path, line := "", 0
	if d.Location != nil {
		path, line = d.Location.Path, d.Location.Line
	}
	return fmt.Sprintf("%s|%s|%d|%s", d.Level, path, line, d.Message)
}

func locate(fset *token.FileSet, pos token.Pos, path string) Location {
	p := fset.Position(pos)
	return Location{Path: path, Line: p.Line}
}

// goFuncSymbol extracts one function or method declaration into a Symbol
// with a printed parameter/result signature, receiver, first-sentence doc,
// exportedness, and source span.
func goFuncSymbol(fset *token.FileSet, rel, pkg string, fn *ast.FuncDecl) Symbol {
	kind := "function"
	receiver := ""
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		kind = "method"
		receiver = typeString(fset, fn.Recv.List[0].Type)
	}
	start := locate(fset, fn.Pos(), rel)
	return Symbol{
		Name:      fn.Name.Name,
		Kind:      kind,
		Signature: funcSignature(fset, fn),
		Receiver:  receiver,
		Package:   pkg,
		Exported:  token.IsExported(fn.Name.Name),
		Doc:       firstSentence(fn.Doc),
		EndLine:   fset.Position(fn.End()).Line,
		Location:  start,
	}
}

// goGenSymbols extracts package-level type, constant, and variable
// declarations. Import declarations are handled separately through
// file.Imports and yield no symbols.
func goGenSymbols(fset *token.FileSet, rel, pkg string, decl *ast.GenDecl) []Symbol {
	if decl.Tok == token.TYPE {
		return goTypeSymbols(fset, rel, pkg, decl)
	}
	if decl.Tok == token.CONST {
		return goValueSymbols(fset, rel, pkg, decl, "constant")
	}
	if decl.Tok == token.VAR {
		return goValueSymbols(fset, rel, pkg, decl, "variable")
	}
	return nil
}

func goTypeSymbols(fset *token.FileSet, rel, pkg string, decl *ast.GenDecl) []Symbol {
	var out []Symbol
	for _, spec := range decl.Specs {
		ts, ok := spec.(*ast.TypeSpec)
		if !ok {
			continue
		}
		kind, signature := "type", ""
		switch t := ts.Type.(type) {
		case *ast.StructType:
			kind = "struct"
			signature = fieldNames(fset, t.Fields)
		case *ast.InterfaceType:
			kind = "interface"
			signature = fieldNames(fset, t.Methods)
		}
		doc := firstSentence(decl.Doc)
		if ts.Doc != nil {
			doc = firstSentence(ts.Doc)
		}
		out = append(out, Symbol{
			Name:      ts.Name.Name,
			Kind:      kind,
			Signature: signature,
			Package:   pkg,
			Exported:  token.IsExported(ts.Name.Name),
			Doc:       doc,
			EndLine:   fset.Position(ts.End()).Line,
			Location:  locate(fset, ts.Pos(), rel),
		})
	}
	return out
}

func goValueSymbols(fset *token.FileSet, rel, pkg string, decl *ast.GenDecl, kind string) []Symbol {
	var out []Symbol
	for _, spec := range decl.Specs {
		vs, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}
		doc := firstSentence(decl.Doc)
		if vs.Doc != nil {
			doc = firstSentence(vs.Doc)
		}
		for _, name := range vs.Names {
			out = append(out, Symbol{
				Name:     name.Name,
				Kind:     kind,
				Package:  pkg,
				Exported: token.IsExported(name.Name),
				Doc:      doc,
				EndLine:  fset.Position(vs.End()).Line,
				Location: locate(fset, vs.Pos(), rel),
			})
		}
	}
	return out
}

// funcSignature renders "(params) results" without the func keyword.
func funcSignature(fset *token.FileSet, fn *ast.FuncDecl) string {
	var b strings.Builder
	b.WriteString("(")
	if fn.Type.Params != nil {
		for i, field := range fn.Type.Params.List {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(fieldString(fset, field))
		}
	}
	b.WriteString(")")
	results := fn.Type.Results
	if results == nil || len(results.List) == 0 {
		return b.String()
	}
	if len(results.List) == 1 && len(results.List[0].Names) == 0 {
		b.WriteString(" ")
		b.WriteString(typeString(fset, results.List[0].Type))
		return b.String()
	}
	b.WriteString(" (")
	for i, field := range results.List {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(fieldString(fset, field))
	}
	b.WriteString(")")
	return b.String()
}

// fieldString renders "name1, name2 Type" or just "Type" for unnamed fields.
func fieldString(fset *token.FileSet, field *ast.Field) string {
	if len(field.Names) == 0 {
		return typeString(fset, field.Type)
	}
	names := make([]string, 0, len(field.Names))
	for _, name := range field.Names {
		names = append(names, name.Name)
	}
	return strings.Join(names, ", ") + " " + typeString(fset, field.Type)
}

// fieldNames renders struct fields or interface methods as "{A, B}" for the
// compact type signature carried on struct and interface symbols.
func fieldNames(fset *token.FileSet, fields *ast.FieldList) string {
	if fields == nil || len(fields.List) == 0 {
		return "{}"
	}
	names := make([]string, 0, len(fields.List))
	for _, field := range fields.List {
		if len(field.Names) == 0 {
			names = append(names, typeString(fset, field.Type))
			continue
		}
		for _, name := range field.Names {
			names = append(names, name.Name)
		}
	}
	return "{" + strings.Join(names, ", ") + "}"
}

func typeString(fset *token.FileSet, expr ast.Expr) string {
	var b strings.Builder
	if err := printer.Fprint(&b, fset, expr); err != nil {
		return ""
	}
	return b.String()
}

// firstSentence collapses a doc comment to its first sentence, bounded in
// length so one pathological comment cannot inflate a snapshot.
func firstSentence(doc *ast.CommentGroup) string {
	if doc == nil {
		return ""
	}
	text := strings.Join(strings.Fields(doc.Text()), " ")
	if text == "" {
		return ""
	}
	if end := strings.IndexByte(text, '.'); end >= 0 {
		text = text[:end+1]
	}
	if runes := []rune(text); len(runes) > maxDocRunes {
		text = string(runes[:maxDocRunes])
	}
	return text
}

// maxDocRunes bounds the doc comment stored per symbol.
const maxDocRunes = 160

func callName(expr ast.Expr) string {
	switch n := expr.(type) {
	case *ast.Ident:
		return n.Name
	case *ast.SelectorExpr:
		return n.Sel.Name
	}
	return ""
}

// excludedEntry opens only selected files and their traversal ancestors.
// Other descendants remain excluded even while an ancestor is traversed.
func excludedEntry(path string, directory bool, names, includes []string) bool {
	if !excluded(path, names) {
		return false
	}
	for _, selected := range includes {
		if path == selected || directory && strings.HasPrefix(selected, path+"/") {
			return false
		}
	}
	return true
}

func excluded(path string, names []string) bool {
	for _, name := range names {
		if path == name || strings.HasPrefix(path, name+"/") {
			return true
		}
	}
	return false
}

// LanguageForPath returns the public analysis language identifier selected for path.
func LanguageForPath(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return LanguageGo
	case ".c", ".h":
		return LanguageC
	case ".cc", ".cpp", ".cxx", ".hh", ".hpp", ".hxx":
		return LanguageCpp
	case ".java":
		return LanguageJava
	case ".php":
		return LanguagePhp
	case ".py":
		return LanguagePython
	case ".rb":
		return LanguageRuby
	case ".rs":
		return LanguageRust
	case ".ts":
		return LanguageTypescript
	case ".tsx":
		return LanguageTsx
	case ".js", ".mjs", ".cjs":
		return LanguageJavascript
	case ".jsx":
		return LanguageJsx
	default:
		return LanguageUnknown
	}
}

func generated(path string) bool {
	return strings.HasSuffix(path, ".gen.go") || strings.HasSuffix(path, "_generated.go")
}

// readCaptureInRoot bounds allocation and stays inside scope even if a
// symlink or file is swapped after admission.
func readCaptureInRoot(scope *os.Root, rel string, limit int64) ([]byte, error) {
	file, err := scope.Open(rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, statErr := file.Stat()
	if statErr != nil {
		return nil, statErr
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("capture target is not a regular file")
	}
	data, readErr := io.ReadAll(io.LimitReader(file, limit+1))
	if readErr != nil {
		return nil, readErr
	}
	if int64(len(data)) > limit {
		return nil, errors.New("capture byte limit exceeded")
	}
	return data, nil
}

// readCapture bounds allocation even if a file grows after admission.
func readCapture(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(file, limit+1))
	closeErr := file.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("capture byte limit exceeded")
	}
	return data, nil
}

// SourcePathExcluded applies the walker's regular-file exclusion rule to a
// repository-relative path from another source inventory.
func SourcePathExcluded(name string, cfg config.Config) bool {
	return excludedEntry(name, false, cfg.Exclude, cfg.IncludePaths)
}
