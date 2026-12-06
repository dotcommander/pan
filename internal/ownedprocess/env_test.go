package ownedprocess

import (
	"slices"
	"testing"
)

func TestScrubEnvRemovesSecretsAndPreservesBuildVars(t *testing.T) {
	t.Parallel()
	in := []string{
		"PATH=/usr/bin",
		"GOPATH=/go",
		"OPENAI_API_KEY=sk-123",
		"CUSTOM_TOKEN=tok-456",
		"PAN_API_KEY=pan-789",
		"MY_CUSTOM_CRED=secret",
	}
	got := ScrubEnv(in, "MY_CUSTOM_CRED")
	want := []string{"PATH=/usr/bin", "GOPATH=/go"}
	if !slices.Equal(got, want) {
		t.Fatalf("ScrubEnv = %v, want %v", got, want)
	}
}
