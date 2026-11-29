package retrieval

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
	tree_sitter_typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

// TraceRequests extracts supported global fetch calls from captured client bytes.
// A fetch binding anywhere in a file makes its calls unresolved. This conservative
// rule avoids attributing calls to the browser global across lexical scopes.
func TraceRequests(ctx context.Context, snap analyze.Snapshot) ([]TraceRequest, []TraceGap, error) {
	requests := []TraceRequest{}
	var gaps []TraceGap
	paths := make([]string, 0, len(snap.Captured))
	for name := range snap.Captured {
		switch analyze.LanguageForPath(name) {
		case analyze.LanguageJavascript, analyze.LanguageJsx, analyze.LanguageTypescript, analyze.LanguageTsx:
			paths = append(paths, name)
		}
	}
	sort.Strings(paths)
	for _, name := range paths {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		found, unresolved, err := traceRequestFile(ctx, snap.Root, name, snap.Captured[name])
		if err != nil {
			return nil, nil, err
		}
		requests = append(requests, found...)
		gaps = append(gaps, unresolved...)
	}
	return requests, gaps, nil
}

func traceRequestFile(ctx context.Context, root, name string, source []byte) ([]TraceRequest, []TraceGap, error) {
	parser := tree_sitter.NewParser()
	defer parser.Close()
	language := tree_sitter_typescript.LanguageTypescript()
	if kind := analyze.LanguageForPath(name); kind == analyze.LanguageTsx || kind == analyze.LanguageJsx {
		language = tree_sitter_typescript.LanguageTSX()
	}
	if err := parser.SetLanguage(tree_sitter.NewLanguage(language)); err != nil {
		return nil, nil, err
	}
	tree := parser.Parse(source, nil)
	if tree == nil {
		return nil, nil, fmt.Errorf("parse client source %s", name)
	}
	defer tree.Close()
	gap := func(node *tree_sitter.Node, reason string) TraceGap {
		position := node.StartPosition()
		return TraceGap{Root: root, Site: analyze.Location{Path: name, Line: int(position.Row) + 1, Column: int(position.Column) + 1}, Reason: reason}
	}
	if tree.RootNode().HasError() {
		return nil, []TraceGap{gap(tree.RootNode(), "client syntax errors prevent reliable fetch extraction")}, nil
	}
	stack := []*tree_sitter.Node{tree.RootNode()}
	var calls []*tree_sitter.Node
	shadowed := false
	visited := 0
	for len(stack) != 0 {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		visited++
		if visited > 100000 {
			return nil, []TraceGap{gap(node, "client syntax traversal limit reached")}, nil
		}
		if node.Kind() == "call_expression" {
			callee := node.ChildByFieldName("function")
			if callee != nil && callee.Kind() == "identifier" && callee.Utf8Text(source) == "fetch" {
				calls = append(calls, node)
			}
		}
		var binding *tree_sitter.Node
		switch node.Kind() {
		case "variable_declarator", "function_declaration", "class_declaration", "function_expression":
			binding = node.ChildByFieldName("name")
		case "formal_parameters", "required_parameter", "optional_parameter", "import_clause", "catch_clause":
			binding = node
		case "arrow_function":
			binding = node.ChildByFieldName("parameter")
		case "assignment_expression", "augmented_assignment_expression":
			binding = node.ChildByFieldName("left")
		}
		if binding != nil && traceBindingContainsFetch(binding, source) {
			shadowed = true
		}
		for i := int(node.NamedChildCount()) - 1; i >= 0; i-- {
			stack = append(stack, node.NamedChild(uint(i)))
		}
	}
	var requests []TraceRequest
	var gaps []TraceGap
	for _, call := range calls {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if shadowed {
			gaps = append(gaps, gap(call, "fetch has a local binding or assignment in this file"))
			continue
		}
		args := call.ChildByFieldName("arguments")
		if args == nil || args.NamedChildCount() < 1 || args.NamedChildCount() > 2 {
			gaps = append(gaps, gap(call, "fetch arguments require inspection"))
			continue
		}
		literal, ok := traceLiteral(args.NamedChild(0), source)
		if !ok {
			gaps = append(gaps, gap(call, "dynamic fetch URL requires inspection"))
			continue
		}
		parsed, err := url.Parse(literal)
		if err != nil || !strings.HasPrefix(literal, "/") || strings.HasPrefix(literal, "//") || parsed.Host != "" || parsed.Scheme != "" {
			gaps = append(gaps, gap(call, "fetch URL service identity is unresolved"))
			continue
		}
		method := "GET"
		if args.NamedChildCount() == 2 {
			var reason string
			method, reason = traceFetchMethod(args.NamedChild(1), source)
			if reason != "" {
				gaps = append(gaps, gap(call, reason))
				continue
			}
		}
		requests = append(requests, TraceRequest{Method: method, Path: parsed.EscapedPath(), Site: gap(call, "").Site})
	}
	return requests, gaps, nil
}

func traceBindingContainsFetch(node *tree_sitter.Node, source []byte) bool {
	stack := []*tree_sitter.Node{node}
	for len(stack) != 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch current.Kind() {
		case "identifier", "shorthand_property_identifier_pattern":
			if current.Utf8Text(source) == "fetch" {
				return true
			}
		}
		for i := uint(0); i < current.NamedChildCount(); i++ {
			stack = append(stack, current.NamedChild(i))
		}
	}
	return false
}

func traceLiteral(node *tree_sitter.Node, source []byte) (string, bool) {
	if node == nil || (node.Kind() != "string" && node.Kind() != "template_string") {
		return "", false
	}
	text := node.Utf8Text(source)
	if len(text) < 2 || strings.Contains(text, "\\") || strings.Contains(text, "${") {
		return "", false
	}
	return text[1 : len(text)-1], true
}

func traceFetchMethod(options *tree_sitter.Node, source []byte) (string, string) {
	if options.Kind() != "object" {
		return "", "dynamic fetch options require inspection"
	}
	method := "GET"
	seen := false
	for i := uint(0); i < options.NamedChildCount(); i++ {
		property := options.NamedChild(i)
		if property.Kind() == "comment" {
			continue
		}
		if property.Kind() != "pair" {
			return "", "fetch options contain spread or unsupported properties"
		}
		key := property.ChildByFieldName("key")
		if key == nil {
			return "", "fetch option key requires inspection"
		}
		keyText := key.Utf8Text(source)
		if key.Kind() == "string" {
			var ok bool
			keyText, ok = traceLiteral(key, source)
			if !ok {
				return "", "fetch option key requires inspection"
			}
		} else if key.Kind() != "property_identifier" {
			return "", "computed fetch options require inspection"
		}
		if keyText != "method" {
			continue
		}
		if seen {
			return "", "duplicate fetch method requires inspection"
		}
		seen = true
		literal, ok := traceLiteral(property.ChildByFieldName("value"), source)
		if !ok || literal == "" {
			return "", "dynamic fetch method requires inspection"
		}
		for _, c := range literal {
			if c < 'A' || c > 'Z' {
				if c < 'a' || c > 'z' {
					return "", "fetch method is not a supported literal verb"
				}
			}
		}
		method = strings.ToUpper(literal)
	}
	return method, ""
}
