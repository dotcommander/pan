package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/app"
)

func TestStructuralDiffValidatesRevisionBeforeSnapshot(t *testing.T) {
	t.Parallel()
	svc := app.New(app.Deps{})
	_, _, err := svc.StructuralDiff(context.Background(), "/nonexistent-pan-dogfood-repo", "--output=/tmp/evil", 10)
	if err == nil || !strings.Contains(err.Error(), "invalid revision") {
		t.Fatalf("StructuralDiff error = %v, want invalid revision before snapshot", err)
	}
}
