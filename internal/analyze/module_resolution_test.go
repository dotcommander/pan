package analyze

import (
	"slices"
	"testing"
)

func resolverFixture() *ModuleResolver {
	return NewModuleResolver(map[string][]byte{
		"package.json": []byte(`{
			"name": "fixture-app",
			"imports": {
				"#core": "./src/core/index.ts",
				"#core/*": "./src/core/*.ts"
			}
		}`),
		"tsconfig.json": []byte(`{
			// comments are legal here
			"compilerOptions": {
				"paths": {
					"@fixture/*": ["src/lib/*",],
				},
			},
		}`),
	}, map[string]string{
		"#manual": "src/manual/index.ts",
	})
}

func TestModuleResolverResolvesAliasesAndPaths(t *testing.T) {
	t.Parallel()
	r := resolverFixture()
	cases := []struct {
		from   string
		module string
		want   string // first candidate that exists-free resolution returns; "" means nil
	}{
		{"src/app/main.ts", "#core", "src/core/index.ts"},
		{"src/app/main.ts", "#core/helper", "src/core/helper.ts"},
		{"src/app/main.ts", "@fixture/util", "src/lib/util.ts"},
		{"src/app/main.ts", "#manual", "src/manual/index.ts"},
		{"src/app/main.ts", "fixture-app", "index.ts"},
		{"src/app/main.ts", "fixture-app/deep/mod", "deep/mod.ts"},
		{"src/app/main.ts", "external-pkg", ""},
		{"src/app/main.py", "#core", ""},
	}
	for _, tc := range cases {
		got := r.Resolve(tc.from, tc.module)
		if tc.want == "" {
			if got != nil {
				t.Fatalf("Resolve(%q, %q) = %v, want nil", tc.from, tc.module, got)
			}
			continue
		}
		if got == nil || !slices.Contains(got, tc.want) {
			t.Fatalf("Resolve(%q, %q) = %v, want %q among candidates", tc.from, tc.module, got, tc.want)
		}
	}
}

func TestModuleResolverExpansionFollowsIndexConvention(t *testing.T) {
	t.Parallel()
	r := NewModuleResolver(map[string][]byte{
		"package.json": []byte(`{"imports":{"#core":"./src/core"}}`),
	}, nil)
	got := r.Resolve("src/app/a.ts", "#core")
	want := []string{"src/core.ts", "src/core/index.ts", "src/core.tsx", "src/core/index.tsx"}
	for _, candidate := range want[:2] {
		if !slices.Contains(got, candidate) {
			t.Fatalf("Resolve #core = %v, want %q present", got, candidate)
		}
	}
}

func TestModuleResolverRejectsEscapingTargets(t *testing.T) {
	t.Parallel()
	r := NewModuleResolver(nil, map[string]string{"#evil": "../outside"})
	if got := r.Resolve("src/a.ts", "#evil"); got != nil {
		t.Fatalf("resolver must refuse targets outside the repository, got %v", got)
	}
}

func TestRelaxJSONC(t *testing.T) {
	t.Parallel()
	in := []byte("{ // line\n\"a\": \"has // and /* in string\", /* block\nstill comment */\n\"b\": [1, 2,],\n}")
	want := []byte("{ \n\"a\": \"has // and /* in string\", \n\"b\": [1, 2]\n}")
	if got := relaxJSONC(in); string(got) != string(want) {
		t.Fatalf("relaxJSONC = %q, want %q", got, want)
	}
}
