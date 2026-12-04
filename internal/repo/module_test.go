package repo

import "testing"

func TestModulePathBytes(t *testing.T) {
	t.Parallel()
	const manifest = "// module old.example\nmodule\t\"example.org/shared/v2\" // current module\n"
	if got := ModulePathBytes([]byte(manifest)); got != "example.org/shared/v2" {
		t.Fatalf("module = %q", got)
	}
	if got := ModulePathBytes([]byte("go 1.25\n")); got != "" {
		t.Fatalf("unexpected module = %q", got)
	}
}
