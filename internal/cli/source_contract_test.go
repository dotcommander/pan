package cli

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
)

// The sealed mapping must resolve without loading or retaining the five source
// repositories. Behavioral proof lives in each command's domain fixtures.
func walkCommandModel(node *kong.Node, key string, visit func(*kong.Node, string)) {
	visit(node, key)
	for _, child := range node.Children {
		if child.Hidden || child.Type != kong.CommandNode {
			continue
		}
		walkCommandModel(child, key+"/"+child.Name, visit)
	}
}

func commandOptions(node *kong.Node) []string {
	values := []string{"--help", "-h"}
	for _, child := range node.Children {
		if !child.Hidden && child.Type == kong.CommandNode {
			values = append(values, child.Name)
		}
	}
	for _, group := range node.AllFlags(true) {
		for _, flag := range group {
			values = append(values, "--"+flag.Name)
			for _, alias := range flag.Aliases {
				values = append(values, "--"+alias)
			}
			if flag.Short != 0 {
				values = append(values, "-"+string(flag.Short))
			}
		}
	}
	slices.Sort(values)
	return slices.Compact(values)
}

func TestSealedSourceCommandMap(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../testdata/parity/commands.json")
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Revisions map[string]string `json:"revisions"`
		Commands  []struct {
			Source string   `json:"source"`
			Pan    string   `json:"pan"`
			Flags  []string `json:"flags"`
		} `json:"commands"`
	}
	if decodeErr := json.Unmarshal(data, &contract); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	parser, err := kong.New(&Root{}, kong.Name("pan"))
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]*kong.Node{}
	walkCommandModel(parser.Model.Node, "", func(node *kong.Node, key string) {
		nodes[strings.ReplaceAll(strings.TrimPrefix(key, "/"), "/", " ")] = node
	})
	excisedCommands := map[string]bool{
		"flow scan":           true,
		"flow init":           true,
		"flow config":         true,
		"flow render":         true,
		"flow validate":       true,
		"flow review":         true,
		"flow blast":          true,
		"flow serve":          true,
		"flow storyboard":     true,
		"clean plan":          true,
		"clean findings":      true,
		"clean commands":      true,
		"clean apply":         true,
		"clean missing":       true,
		"improve refactor":    true,
		"improve prep":        true,
		"improve recommend":   true,
		"improve stats":       true,
		"improve census":      true,
		"improve probe":       true,
		"review outputs":      true,
		"agent stdio":         true,
		"review risks":        true,
		"context endpoint":    true,
		"context lsp status":  true,
		"context lsp refs":    true,
		"context lsp def":     true,
		"context lsp hover":   true,
		"context lsp symbols": true,
	}
	excisedFlags := map[string]map[string]bool{
		"review report": {
			"model":       true,
			"base-url":    true,
			"api-key-env": true,
			"local":       true,
			"no-cache":    true,
		},
		"review brief": {
			"limit":     true,
			"top-files": true,
		},
		"scan surface": {
			"limit":     true,
			"top-files": true,
		},
		"scan effects": {
			"limit":     true,
			"top-files": true,
		},
	}
	seen := map[string]bool{}
	for _, mapping := range contract.Commands {
		if seen[mapping.Source] {
			t.Errorf("duplicate source contract %s", mapping.Source)
		}
		seen[mapping.Source] = true
		product, _, _ := strings.Cut(mapping.Source, " ")
		if len(contract.Revisions[product]) != 40 {
			t.Errorf("missing source revision for %s", product)
		}
		if excisedCommands[mapping.Pan] {
			if nodes[mapping.Pan] != nil {
				t.Errorf("excised command %s still registered", mapping.Pan)
			}
			continue
		}
		node := nodes[mapping.Pan]
		if node == nil {
			t.Errorf("%s maps to missing command %s", mapping.Source, mapping.Pan)
			continue
		}
		options := commandOptions(node)
		for _, flag := range mapping.Flags {
			if excisedFlags[mapping.Pan][flag] {
				if slices.Contains(options, "--"+flag) {
					t.Errorf("excised flag --%s still registered on %s", flag, mapping.Pan)
				}
				continue
			}
			if !slices.Contains(options, "--"+flag) {
				t.Errorf("%s: pan %s lacks mapped --%s", mapping.Source, mapping.Pan, flag)
			}
		}
	}
}
