package snapshot

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hamster-switch/managed-content/contentapi"
	"github.com/hamster-switch/managed-content/internal/contract"
	"github.com/hamster-switch/managed-content/internal/dsl"
)

type Validation struct {
	Manifest contract.Manifest `json:"manifest"`
	Warnings []string          `json:"warnings"`
}

type Change struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type Diff struct {
	Added    []Change `json:"added"`
	Modified []Change `json:"modified"`
	Deleted  []Change `json:"deleted"`
}

func ValidateSource(root, version string, acknowledged map[string]bool) (Validation, error) {
	templatePath := filepath.Join(root, "release.template.json")
	body, err := os.ReadFile(templatePath)
	if err != nil {
		return Validation{}, err
	}
	var manifest contract.Manifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return Validation{}, fmt.Errorf("decode release.template.json: %w", err)
	}
	manifest.Version = version
	manifest.PublishedAt = time.Now().UTC().Truncate(time.Second)
	warnings := []string{}
	templateMetadata := []contract.TemplateMetadata{}
	assetByPath := map[string]contract.Asset{}
	for index := range manifest.Assets {
		asset := &manifest.Assets[index]
		assetPath := filepath.Join(root, filepath.FromSlash(asset.Path))
		assetBody, err := os.ReadFile(assetPath)
		if err != nil {
			return Validation{}, fmt.Errorf("read asset %s: %w", asset.ID, err)
		}
		digest := sha256.Sum256(assetBody)
		asset.SHA256 = hex.EncodeToString(digest[:])
		switch asset.Type {
		case "tutorial":
			var tutorial contract.Tutorial
			if err := json.Unmarshal(assetBody, &tutorial); err != nil {
				return Validation{}, fmt.Errorf("decode tutorial %s: %w", asset.ID, err)
			}
			if err := tutorial.Validate(); err != nil {
				return Validation{}, fmt.Errorf("tutorial %s: %w", asset.ID, err)
			}
		case "template-metadata":
			var metadata contract.TemplateMetadata
			if err := json.Unmarshal(assetBody, &metadata); err != nil {
				return Validation{}, fmt.Errorf("decode template metadata %s: %w", asset.ID, err)
			}
			if err := metadata.Validate(); err != nil {
				return Validation{}, fmt.Errorf("template metadata %s: %w", asset.ID, err)
			}
			templateMetadata = append(templateMetadata, metadata)
		}
		assetByPath[asset.Path] = *asset
	}
	for _, metadata := range templateMetadata {
		bodyAsset, ok := assetByPath[metadata.TemplatePath]
		if !ok || bodyAsset.Type != "template" {
			return Validation{}, fmt.Errorf("template metadata %s references an undeclared template body", metadata.ID)
		}
		templateBody, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(metadata.TemplatePath)))
		if err != nil {
			return Validation{}, fmt.Errorf("read template body %s: %w", metadata.ID, err)
		}
		result, err := dsl.Validate(string(templateBody), metadata.AllowedVariables)
		if err != nil {
			return Validation{}, fmt.Errorf("template body %s: %w", metadata.ID, err)
		}
		for _, warning := range result.Warnings {
			warnings = appendUnique(warnings, warning)
		}
	}
	if err := manifest.Validate(); err != nil {
		return Validation{}, err
	}
	for _, warning := range warnings {
		if !acknowledged[warning] {
			return Validation{}, fmt.Errorf("warning %s requires explicit --ack-warning %s", warning, warning)
		}
	}
	sort.Strings(warnings)
	return Validation{Manifest: manifest, Warnings: warnings}, nil
}

func Build(root, output, version string, acknowledged map[string]bool) (Validation, error) {
	validation, err := ValidateSource(root, version, acknowledged)
	if err != nil {
		return Validation{}, err
	}
	canonical, err := json.MarshalIndent(validation.Manifest, "", "  ")
	if err != nil {
		return Validation{}, err
	}
	canonical = append(canonical, '\n')
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("HAMSTER_CONTENT_ED25519_PRIVATE_KEY")))
	if err != nil || len(seed) != ed25519.SeedSize {
		return Validation{}, errors.New("HAMSTER_CONTENT_ED25519_PRIVATE_KEY must be a base64 Ed25519 seed")
	}
	if err := os.MkdirAll(output, 0o755); err != nil {
		return Validation{}, err
	}
	for _, asset := range validation.Manifest.Assets {
		source := filepath.Join(root, filepath.FromSlash(asset.Path))
		destination := filepath.Join(output, asset.ReleaseName)
		body, err := os.ReadFile(source)
		if err != nil {
			return Validation{}, err
		}
		if err := os.WriteFile(destination, body, 0o644); err != nil {
			return Validation{}, err
		}
	}
	if err := os.WriteFile(filepath.Join(output, "manifest.json"), canonical, 0o644); err != nil {
		return Validation{}, err
	}
	signature := ed25519.Sign(ed25519.NewKeyFromSeed(seed), canonical)
	encoded := append([]byte(base64.StdEncoding.EncodeToString(signature)), '\n')
	if err := os.WriteFile(filepath.Join(output, "manifest.json.sig"), encoded, 0o644); err != nil {
		return Validation{}, err
	}
	return validation, nil
}

func Verify(manifestBytes, signatureBytes []byte) (contract.Manifest, error) {
	return contentapi.VerifyManifest(manifestBytes, signatureBytes)
}

func Compare(current, candidate contract.Manifest) Diff {
	currentByID := map[string]contract.Asset{}
	candidateByID := map[string]contract.Asset{}
	for _, asset := range current.Assets {
		currentByID[asset.ID] = asset
	}
	for _, asset := range candidate.Assets {
		candidateByID[asset.ID] = asset
	}
	var result Diff
	for id, next := range candidateByID {
		previous, ok := currentByID[id]
		if !ok {
			result.Added = append(result.Added, Change{ID: id, Type: next.Type})
		} else if previous.SHA256 != next.SHA256 || previous.Version != next.Version || previous.Path != next.Path || previous.ReleaseName != next.ReleaseName {
			result.Modified = append(result.Modified, Change{ID: id, Type: next.Type})
		}
	}
	for id, previous := range currentByID {
		if _, ok := candidateByID[id]; !ok {
			result.Deleted = append(result.Deleted, Change{ID: id, Type: previous.Type})
		}
	}
	sortChanges(result.Added)
	sortChanges(result.Modified)
	sortChanges(result.Deleted)
	return result
}

func ParseManifest(path string) (contract.Manifest, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return contract.Manifest{}, err
	}
	var manifest contract.Manifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return contract.Manifest{}, err
	}
	if err := manifest.Validate(); err != nil {
		return contract.Manifest{}, err
	}
	return manifest, nil
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func sortChanges(values []Change) {
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
}
