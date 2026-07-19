package contentapi

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/hamster-switch/managed-content/internal/contract"
)

const PublicKeyBase64 = "7Hd2E2OF8wLrBrrYJXwBHCE+Y0SfgjzOAZI9VCZ2r2c="

type Manifest = contract.Manifest
type Asset = contract.Asset
type Tutorial = contract.Tutorial
type TemplateMetadata = contract.TemplateMetadata

func VerifyManifest(manifestBytes, signatureBytes []byte) (Manifest, error) {
	publicKey, err := base64.StdEncoding.DecodeString(PublicKeyBase64)
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return Manifest{}, errors.New("embedded managed-content public key is invalid")
	}
	signature, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(signatureBytes)))
	if err != nil || len(signature) != ed25519.SignatureSize {
		return Manifest{}, errors.New("managed-content signature encoding is invalid")
	}
	if !ed25519.Verify(ed25519.PublicKey(publicKey), manifestBytes, signature) {
		return Manifest{}, errors.New("managed-content manifest signature verification failed")
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode signed managed-content manifest: %w", err)
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, fmt.Errorf("invalid signed managed-content manifest: %w", err)
	}
	return manifest, nil
}

func VerifyAsset(manifest Manifest, releaseName string, body []byte) error {
	for _, asset := range manifest.Assets {
		if asset.ReleaseName != releaseName {
			continue
		}
		digest := sha256.Sum256(body)
		if hex.EncodeToString(digest[:]) != asset.SHA256 {
			return fmt.Errorf("managed-content asset %q failed SHA-256 verification", releaseName)
		}
		return nil
	}
	return fmt.Errorf("managed-content asset %q is not declared", releaseName)
}
