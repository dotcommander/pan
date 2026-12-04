package spec

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExecutableSniffPreservesFourBytePolicy(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		header []byte
		want   bool
	}{
		{"elf", []byte{0x7f, 'E', 'L', 'F'}, true},
		{"thin-mach-o", []byte{0xcf, 0xfa, 0xed, 0xfe}, true},
		{"fat-big-endian", []byte{0xca, 0xfe, 0xba, 0xbe}, true},
		{"fat-little-endian", []byte{0xbe, 0xba, 0xfe, 0xca}, false},
		{"fat-64", []byte{0xca, 0xfe, 0xba, 0xbf}, false},
		{"mz-sniff", []byte{'M', 'Z', 0, 0}, true},
		{"short-mz", []byte{'M', 'Z'}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "binary")
			if err := os.WriteFile(path, test.header, 0600); err != nil {
				t.Fatal(err)
			}
			if got := isExecutableBinary(path); got != test.want {
				t.Fatalf("sniff = %v, want %v", got, test.want)
			}
		})
	}
}
