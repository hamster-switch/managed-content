package contentapi

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestVerifyAsset(t *testing.T) {
	body := []byte("verified")
	digest := sha256.Sum256(body)
	manifest := Manifest{Assets: []Asset{{ReleaseName: "asset.json", SHA256: hex.EncodeToString(digest[:])}}}
	if err := VerifyAsset(manifest, "asset.json", body); err != nil {
		t.Fatal(err)
	}
	if err := VerifyAsset(manifest, "asset.json", []byte("tampered")); err == nil {
		t.Fatal("expected hash mismatch")
	}
	if err := VerifyAsset(manifest, "missing.json", body); err == nil {
		t.Fatal("expected undeclared asset rejection")
	}
}
