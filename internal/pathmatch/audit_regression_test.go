package pathmatch

import (
	"strings"
	"testing"
	"time"
)

func TestMatchPathologicalDoublestarLinearTime(t *testing.T) {
	t.Parallel()
	pattern := strings.Repeat("**/", 15) + "target.go"
	value := strings.Repeat("a/", 30) + "other.go"
	start := time.Now()
	if Match(pattern, value) {
		t.Fatal("expected non-match")
	}
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("pathmatch took %v, expected <50ms", elapsed)
	}
}
