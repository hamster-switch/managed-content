package contentapi

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hamster-switch/managed-content/internal/contract"
	"github.com/hamster-switch/managed-content/internal/dsl"
)

const PublicKeyBase64 = "7Hd2E2OF8wLrBrrYJXwBHCE+Y0SfgjzOAZI9VCZ2r2c="

type Manifest = contract.Manifest
type Asset = contract.Asset
type Tutorial = contract.Tutorial
type TutorialStep = contract.TutorialStep
type AssetRef = contract.AssetRef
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

func ValidateSnapshotAssets(manifest Manifest, assets map[string][]byte) error {
	if len(assets) != len(manifest.Assets) {
		return errors.New("managed-content asset set is incomplete or contains undeclared assets")
	}
	assetByPath := map[string]Asset{}
	metadata := []TemplateMetadata{}
	for _, asset := range manifest.Assets {
		body, ok := assets[asset.ReleaseName]
		if !ok {
			return fmt.Errorf("managed-content asset %q is missing", asset.ReleaseName)
		}
		if err := VerifyAsset(manifest, asset.ReleaseName, body); err != nil {
			return err
		}
		switch asset.Type {
		case "tutorial":
			var tutorial Tutorial
			if err := json.Unmarshal(body, &tutorial); err != nil {
				return fmt.Errorf("decode tutorial %s: %w", asset.ID, err)
			}
			if err := tutorial.Validate(); err != nil {
				return fmt.Errorf("validate tutorial %s: %w", asset.ID, err)
			}
		case "template-metadata":
			var item TemplateMetadata
			if err := json.Unmarshal(body, &item); err != nil {
				return fmt.Errorf("decode template metadata %s: %w", asset.ID, err)
			}
			if err := item.Validate(); err != nil {
				return fmt.Errorf("validate template metadata %s: %w", asset.ID, err)
			}
			metadata = append(metadata, item)
		case "image":
			detected := http.DetectContentType(body)
			if detected != "image/png" && detected != "image/jpeg" && detected != "image/gif" {
				return fmt.Errorf("asset %s is not a supported image", asset.ID)
			}
			if asset.MediaType != detected {
				return fmt.Errorf("asset %s image MIME does not match manifest", asset.ID)
			}
		}
		assetByPath[asset.Path] = asset
	}
	for _, item := range metadata {
		bodyAsset, ok := assetByPath[item.TemplatePath]
		if !ok || bodyAsset.Type != "template" {
			return fmt.Errorf("template metadata %s references an undeclared template body", item.ID)
		}
		result, err := dsl.Validate(string(assets[bodyAsset.ReleaseName]), item.AllowedVariables)
		if err != nil {
			return fmt.Errorf("validate template body %s: %w", item.ID, err)
		}
		if len(result.Warnings) > 0 && !containsString(result.Warnings, dsl.SecretWarning) {
			return fmt.Errorf("template %s returned an unknown warning", item.ID)
		}
	}
	for _, body := range assets {
		if len(bytes.TrimSpace(body)) == 0 {
			return errors.New("managed-content assets must not be empty")
		}
	}
	return nil
}

func containsString(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}
