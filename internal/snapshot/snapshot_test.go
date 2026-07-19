package snapshot

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/hamster-switch/managed-content/internal/contract"
)

func TestCompareClassifiesChanges(t *testing.T) {
	current := contract.Manifest{Assets: []contract.Asset{
		{ID: "delete", Type: "tutorial", SHA256: "a", Version: "1"},
		{ID: "modify", Type: "template", SHA256: "a", Version: "1"},
	}}
	candidate := contract.Manifest{Assets: []contract.Asset{
		{ID: "add", Type: "image", SHA256: "a", Version: "1"},
		{ID: "modify", Type: "template", SHA256: "b", Version: "2"},
	}}
	diff := Compare(current, candidate)
	if len(diff.Added) != 1 || diff.Added[0].ID != "add" || len(diff.Modified) != 1 || len(diff.Deleted) != 1 {
		t.Fatalf("unexpected diff: %#v", diff)
	}
}

func TestVerifyRejectsWrongSigningRoot(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"schema_version":1}`)
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, body))
	_, err = Verify(body, []byte(signature))
	if err == nil || !strings.Contains(err.Error(), "verification failed") {
		t.Fatalf("expected signing-root rejection, got %v", err)
	}
}

func TestValidateSourceRequiresWarningAcknowledgement(t *testing.T) {
	_, err := ValidateSource("../../content", "1.0.0", map[string]bool{})
	if err == nil {
		t.Fatal("expected unacknowledged warning failure")
	}
	result, err := ValidateSource("../../content", "1.0.0", map[string]bool{"SECRET_OUTPUT": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) != 1 || result.Manifest.Assets[0].SHA256 == "filled-by-builder" {
		t.Fatalf("unexpected validation: %#v", result)
	}
}
