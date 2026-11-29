package analyze

import (
	"fmt"
	"strings"

	tree_sitter "github.com/tree-sitter/go-tree-sitter"
	tree_sitter_c "github.com/tree-sitter/tree-sitter-c/bindings/go"
	tree_sitter_cpp "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
	tree_sitter_java "github.com/tree-sitter/tree-sitter-java/bindings/go"
	tree_sitter_php "github.com/tree-sitter/tree-sitter-php/bindings/go"
	tree_sitter_python "github.com/tree-sitter/tree-sitter-python/bindings/go"
	tree_sitter_ruby "github.com/tree-sitter/tree-sitter-ruby/bindings/go"
	tree_sitter_rust "github.com/tree-sitter/tree-sitter-rust/bindings/go"
	tree_sitter_typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

type parsedSource struct {
	Symbols    []Symbol
	Imports    []string
	References []sourceReference
	Bindings   []sourceBinding
	Shadows    map[string]bool
}

type sourceReference struct {
	Name   string
	Line   int
	Column int
}

var treeSitterLanguages = map[string]func() *tree_sitter.Language{
	LanguageC:      func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_c.Language()) },
	LanguageCpp:    func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_cpp.Language()) },
	LanguageJava:   func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_java.Language()) },
	LanguagePhp:    func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_php.LanguagePHP()) },
	LanguagePython: func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_python.Language()) },
	LanguageRuby:   func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_ruby.Language()) },
	LanguageRust:   func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_rust.Language()) },
	LanguageTypescript: func() *tree_sitter.Language {
		return tree_sitter.NewLanguage(tree_sitter_typescript.LanguageTypescript())
	},
	LanguageJavascript: func() *tree_sitter.Language {
		return tree_sitter.NewLanguage(tree_sitter_typescript.LanguageTypescript())
	},
	LanguageTsx: func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_typescript.LanguageTSX()) },
	LanguageJsx: func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_typescript.LanguageTSX()) },
}

func parseTreeSitterBytes(source []byte, relative, language string) (parsedSource, error) {
	analysis := treeSitterAnalysis{}
	defer analysis.close()
	return analysis.parse(source, relative, language)
}

func (a *treeSitterAnalysis) parse(source []byte, relative, language string) (parsedSource, error) {
	grammar := treeSitterLanguage(language)
	if grammar == nil {
		return parsedSource{}, nil
	}
	parser := tree_sitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(grammar); err != nil {
		return parsedSource{}, err
	}
	tree := parser.Parse(source, nil)
	if tree == nil {
		return parsedSource{}, fmt.Errorf("parse %s source", language)
	}
	defer tree.Close()
	parsed := extractTreeSitter(tree.RootNode(), source, relative, language)
	references, queryErr := a.queryReferences(tree.RootNode(), source, language)
	if queryErr != nil {
		return parsedSource{}, queryErr
	}
	parsed.References = references
	parsed.Bindings, parsed.Shadows = namedBindings(tree.RootNode(), source, language)
	return parsed, nil
}

func treeSitterLanguage(language string) *tree_sitter.Language {
	newLanguage, ok := treeSitterLanguages[language]
	if !ok {
		return nil
	}
	return newLanguage()
}

// SupportsTreeSitter reports whether language has a configured Tree-sitter
// grammar. It keeps capability checks aligned with the parser's actual registry.
func SupportsTreeSitter(language string) bool {
	_, ok := treeSitterLanguages[language]
	return ok
}

func extractTreeSitter(root *tree_sitter.Node, source []byte, relative, language string) parsedSource {
	extractor := treeSitterExtractor{source: source, relative: relative, language: language, symbols: map[string]struct{}{}, imports: map[string]struct{}{}}
	var walk func(*tree_sitter.Node)
	walk = func(node *tree_sitter.Node) {
		if node == nil {
			return
		}
		extractor.add(node)
		cursor := node.Walk()
		children := node.NamedChildren(cursor)
		cursor.Close()
		for _, child := range children {
			walk(&child)
		}
	}
	walk(root)
	return extractor.parsedSource
}

type treeSitterExtractor struct {
	parsedSource
	source           []byte
	relative         string
	language         string
	symbols, imports map[string]struct{}
}

func (e *treeSitterExtractor) add(node *tree_sitter.Node) {
	e.addSymbol(node)
	e.addImport(node)
}

func (e *treeSitterExtractor) addSymbol(node *tree_sitter.Node) {
	kind := treeSitterSymbolKind(node.Kind())
	if kind == "" {
		return
	}
	// Resolve names only for declarations; searching every expression's
	// descendants repeats subtree walks without producing any symbols.
	name := treeSitterName(node, e.source)
	if name == "" {
		return
	}
	position, end := node.StartPosition(), node.EndPosition()
	key := fmt.Sprintf("%s:%d:%s", kind, position.Row, name)
	if _, exists := e.symbols[key]; exists {
		return
	}
	e.symbols[key] = struct{}{}
	exported := e.isExported(node, name)
	e.Symbols = append(e.Symbols, Symbol{Name: name, Kind: kind, Exported: exported, EndLine: int(end.Row) + 1, Location: Location{Path: e.relative, Line: int(position.Row) + 1}})
}

func (e *treeSitterExtractor) isExported(node *tree_sitter.Node, name string) bool {
	if isInsideFunction(node) {
		return false
	}
	switch e.language {
	case LanguageJavascript, LanguageTypescript, LanguageTsx, LanguageJsx:
		parent := node.Parent()
		if parent != nil && (parent.Kind() == "export_statement" || parent.Kind() == "export_default_declaration") {
			return true
		}
		for i := uint(0); i < node.ChildCount(); i++ {
			c := node.Child(i)
			if c != nil && (c.Kind() == "export" || c.Kind() == "export_statement") {
				return true
			}
		}
		return false
	case LanguagePython:
		return !strings.HasPrefix(name, "_")
	case LanguageRust:
		for i := uint(0); i < node.ChildCount(); i++ {
			c := node.Child(i)
			if c != nil && c.Kind() == "visibility_modifier" {
				vis := string(e.source[c.StartByte():c.EndByte()])
				return vis == "pub"
			}
		}
		return false
	case LanguageJava:
		for i := uint(0); i < node.ChildCount(); i++ {
			c := node.Child(i)
			if c != nil && c.Kind() == "modifiers" {
				text := string(e.source[c.StartByte():c.EndByte()])
				return strings.Contains(text, "public")
			}
		}
		return false
	case LanguageC, LanguageCpp:
		text := string(e.source[node.StartByte():node.EndByte()])
		if strings.HasPrefix(text, "static ") || strings.Contains(text, " static ") {
			return false
		}
		return !strings.HasPrefix(name, "_")
	case LanguagePhp:
		text := string(e.source[node.StartByte():node.EndByte()])
		if strings.Contains(text, "private ") || strings.Contains(text, "protected ") {
			return false
		}
		return !strings.HasPrefix(name, "_")
	case LanguageRuby:
		return !strings.HasPrefix(name, "_")
	default:
		return !strings.HasPrefix(name, "_")
	}
}

func isInsideFunction(node *tree_sitter.Node) bool {
	for p := node.Parent(); p != nil; p = p.Parent() {
		kind := p.Kind()
		if kind == "statement_block" || kind == "block" || kind == "function_body" ||
			kind == "compound_statement" {
			return true
		}
	}
	return false
}

func (e *treeSitterExtractor) addImport(node *tree_sitter.Node) {
	if !isTreeSitterImport(node.Kind()) {
		return
	}
	imported := treeSitterImport(node, e.source)
	if imported == "" {
		return
	}
	if _, exists := e.imports[imported]; exists {
		return
	}
	e.imports[imported] = struct{}{}
	e.Imports = append(e.Imports, imported)
}

func treeSitterSymbolKind(kind string) string {
	switch kind {
	case "function_definition", "function_declaration", "function_item", "method", "method_declaration", "method_definition", "constructor_declaration":
		return "function"
	case "class_declaration", "class_definition", "record_declaration":
		return "class"
	case "interface_declaration", "interface_definition":
		return "interface"
	case "struct_specifier", "struct_item":
		return "struct"
	case "enum_specifier", "enum_declaration", "enum_item":
		return "enum"
	case "trait_item":
		return "trait"
	case "type_definition", "type_alias_declaration", "type_item":
		return "type"
	case "const_item", "const_declaration":
		return "constant"
	default:
		return ""
	}
}

func treeSitterName(node *tree_sitter.Node, source []byte) string {
	if name := node.ChildByFieldName("name"); name != nil {
		return name.Utf8Text(source)
	}
	return firstTreeSitterIdentifier(node, source)
}

func firstTreeSitterIdentifier(node *tree_sitter.Node, source []byte) string {
	cursor := node.Walk()
	children := node.NamedChildren(cursor)
	cursor.Close()
	for _, child := range children {
		switch child.Kind() {
		case "identifier", "type_identifier", "property_identifier":
			return child.Utf8Text(source)
		}
		if name := firstTreeSitterIdentifier(&child, source); name != "" {
			return name
		}
	}
	return ""
}

func isTreeSitterImport(kind string) bool {
	switch kind {
	case "import_declaration", "import_statement", "import_from_statement", "preproc_include", "use_declaration", "require_once_expression", "require_expression", "include_expression", "include_once_expression":
		return true
	default:
		return false
	}
}

func treeSitterImport(node *tree_sitter.Node, source []byte) string {
	// Structured fields first: JS/TS import statements expose the module as
	// the "source" string, Python import-from statements as "module_name".
	// Clause text is ambiguous for named imports (`{ x } from "m"`), so the
	// textual fallback is only for grammars without those fields.
	if specifier := node.ChildByFieldName("source"); specifier != nil {
		return unquoteSource(specifier.Utf8Text(source))
	}
	if specifier := node.ChildByFieldName("module_name"); specifier != nil {
		return specifier.Utf8Text(source)
	}
	text := strings.TrimSpace(node.Utf8Text(source))
	for _, prefix := range []string{"import", "from", "use", "#include"} {
		text = strings.TrimPrefix(text, prefix)
	}
	return strings.Trim(strings.TrimSpace(strings.TrimRight(text, ";")), "\"'<> ")
}

// unquoteSource strips matching surrounding quotes from one module string.
func unquoteSource(text string) string {
	if len(text) >= 2 {
		if (text[0] == '"' && text[len(text)-1] == '"') || (text[0] == '\'' && text[len(text)-1] == '\'') {
			return text[1 : len(text)-1]
		}
	}
	return text
}
