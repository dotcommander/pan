// Package executable identifies header facts for callers with different validation policies.
package executable

import "encoding/binary"

type Header uint8

const (
	Unknown Header = iota
	ELF
	MachO
	Fat32BE
	Fat32LE
	Fat64BE
	Fat64LE
	MZ
)

// Recognize inspects four bytes. Complete PE and fat Mach-O validation belongs
// to callers that have the remaining executable structure available.
func Recognize(data []byte) Header {
	if len(data) < 4 {
		return Unknown
	}
	switch binary.BigEndian.Uint32(data[:4]) {
	case 0x7f454c46:
		return ELF
	case 0xfeedface, 0xfeedfacf, 0xcefaedfe, 0xcffaedfe:
		return MachO
	case 0xcafebabe:
		return Fat32BE
	case 0xbebafeca:
		return Fat32LE
	case 0xcafebabf:
		return Fat64BE
	case 0xbfbafeca:
		return Fat64LE
	}
	if data[0] == 'M' && data[1] == 'Z' {
		return MZ
	}
	return Unknown
}
