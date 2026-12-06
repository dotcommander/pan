package provider

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestNewRejectsCleartextRemoteHTTPWithCredentials(t *testing.T) {
	t.Parallel()
	if _, err := New(Config{BaseURL: "http://remote.example/v1", APIKey: "sk-secret", Model: "gpt-4o"}); err == nil {
		t.Fatal("expected error for non-loopback http:// with APIKey")
	}
	if _, err := New(Config{BaseURL: "http://127.0.0.1:8000/v1", APIKey: "sk-secret", Model: "gpt-4o"}); err != nil {
		t.Fatalf("unexpected error for loopback http://: %v", err)
	}
}

func TestHTTPErrorRedactsBearerToken(t *testing.T) {
	t.Parallel()
	client, err := New(Config{BaseURL: "https://api.example/v1", AuthHeader: "Bearer sk-bare-secret", Model: "gpt-4o"})
	if err != nil {
		t.Fatal(err)
	}
	res := &http.Response{
		StatusCode: 401,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"invalid token sk-bare-secret"}}`)),
	}
	httpErr := client.httpError(res)
	if strings.Contains(httpErr.Detail, "sk-bare-secret") {
		t.Fatalf("bare token leaked in HTTPError.Detail: %q", httpErr.Detail)
	}
}
