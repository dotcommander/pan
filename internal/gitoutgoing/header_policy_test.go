package gitoutgoing

import (
	"encoding/binary"
	"testing"
)

func TestExecutableValidationPreservesPEAndFatStructure(t *testing.T) {
	t.Parallel()
	pe := make([]byte, 68)
	copy(pe, "MZ")
	binary.LittleEndian.PutUint32(pe[0x3c:0x40], 64)
	copy(pe[64:], "PE\x00\x00")
	if executableFormat(pe) != "PE" || executableFormat(pe[:64]) != "" || executableFormat([]byte{'M', 'Z', 0, 0}) != "" {
		t.Fatal("PE structure validation changed")
	}
	for _, header := range [][]byte{{0xca, 0xfe, 0xba, 0xbf}, {0xbf, 0xba, 0xfe, 0xca}} {
		fat := make([]byte, 40)
		copy(fat, header)
		if header[0] == 0xca {
			binary.BigEndian.PutUint32(fat[4:8], 1)
		} else {
			binary.LittleEndian.PutUint32(fat[4:8], 1)
		}
		if executableFormat(fat) != "Mach-O" || executableFormat(fat[:39]) != "" {
			t.Fatalf("fat structure validation changed for %x", header)
		}
	}
}
