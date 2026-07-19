package contentapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReleaseClientSkipsDraftAndPrerelease(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/releases" {
			http.NotFound(response, request)
			return
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`[
          {"tag_name":"content-v2.0.0","draft":true,"prerelease":false,"assets":[]},
          {"tag_name":"content-v1.0.0","draft":false,"prerelease":true,"assets":[]},
          {"tag_name":"cli-v1.0.0","draft":false,"prerelease":false,"assets":[]}
        ]`))
	}))
	defer server.Close()
	client := ReleaseClient{HTTP: server.Client(), BaseURL: server.URL}
	_, err := client.Fetch(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "no formal") {
		t.Fatalf("expected no formal content release, got %v", err)
	}
}

func TestReleaseClientRefusesMalformedFormalReleaseWithoutFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/releases" {
			http.NotFound(response, request)
			return
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`[{"tag_name":"content-v1.0.0","draft":false,"prerelease":false,"assets":[]}]`))
	}))
	defer server.Close()
	client := ReleaseClient{HTTP: server.Client(), BaseURL: server.URL}
	_, err := client.Fetch(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "missing manifest.json") {
		t.Fatalf("expected malformed newest formal release to stop, got %v", err)
	}
}
