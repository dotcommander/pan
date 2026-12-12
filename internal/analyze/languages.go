package analyze

import (
	"path/filepath"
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

type languageSpec struct {
	extensions []string
	grammar    func() *tree_sitter.Language // nil for Go's native parser
}

var languages = map[string]languageSpec{
	LanguageGo:         {extensions: []string{".go"}},
	LanguageC:          {[]string{".c", ".h"}, func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_c.Language()) }},
	LanguageCpp:        {[]string{".cc", ".cpp", ".cxx", ".hh", ".hpp", ".hxx"}, func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_cpp.Language()) }},
	LanguageJava:       {[]string{".java"}, func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_java.Language()) }},
	LanguagePhp:        {[]string{".php"}, func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_php.LanguagePHP()) }},
	LanguagePython:     {[]string{".py"}, func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_python.Language()) }},
	LanguageRuby:       {[]string{".rb"}, func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_ruby.Language()) }},
	LanguageRust:       {[]string{".rs"}, func() *tree_sitter.Language { return tree_sitter.NewLanguage(tree_sitter_rust.Language()) }},
	LanguageTypescript: {[]string{".ts"}, typescriptGrammar},
	LanguageJavascript: {[]string{".js", ".mjs", ".cjs"}, typescriptGrammar},
	LanguageTsx:        {[]string{".tsx"}, tsxGrammar},
	LanguageJsx:        {[]string{".jsx"}, tsxGrammar},
}

func typescriptGrammar() *tree_sitter.Language {
	return tree_sitter.NewLanguage(tree_sitter_typescript.LanguageTypescript())
}

func tsxGrammar() *tree_sitter.Language {
	return tree_sitter.NewLanguage(tree_sitter_typescript.LanguageTSX())
}

var languageByExtension = func() map[string]string {
	index := make(map[string]string)
	for id, spec := range languages {
		for _, ext := range spec.extensions {
			if _, exists := index[ext]; exists {
				panic("analyze: duplicate language extension " + ext)
			}
			index[ext] = id
		}
	}
	return index
}()

// LanguageForPath returns the public analysis language identifier selected for path.
func LanguageForPath(path string) string {
	if id, ok := languageByExtension[strings.ToLower(filepath.Ext(path))]; ok {
		return id
	}
	return LanguageUnknown
}

func treeSitterLanguage(language string) *tree_sitter.Language {
	if grammar := languages[language].grammar; grammar != nil {
		return grammar()
	}
	return nil
}

// SupportsTreeSitter reports whether language has a configured Tree-sitter grammar.
func SupportsTreeSitter(language string) bool {
	return languages[language].grammar != nil
}
