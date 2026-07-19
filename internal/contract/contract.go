package contract

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	SchemaVersion = 1
	DSLVersion    = "hamster-template/v1"
)

var (
	idPattern      = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*$`)
	sha256Pattern  = regexp.MustCompile(`^[a-f0-9]{64}$`)
	versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?$`)
)

type Manifest struct {
	SchemaVersion int       `json:"schema_version"`
	ReleaseID     string    `json:"release_id"`
	Version       string    `json:"version"`
	PublishedAt   time.Time `json:"published_at"`
	DSLVersion    string    `json:"dsl_version"`
	Assets        []Asset   `json:"assets"`
}

type Asset struct {
	ID          string `json:"id"`
	Path        string `json:"path"`
	ReleaseName string `json:"release_name"`
	Type        string `json:"type"`
	Version     string `json:"version"`
	SHA256      string `json:"sha256"`
	MediaType   string `json:"media_type"`
}

type Tutorial struct {
	SchemaVersion int            `json:"schema_version"`
	ID            string         `json:"id"`
	Version       string         `json:"version"`
	Locale        string         `json:"locale"`
	Title         string         `json:"title"`
	Steps         []TutorialStep `json:"steps"`
}

type TutorialStep struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	BodyMD   string     `json:"body_md"`
	Assets   []AssetRef `json:"assets,omitempty"`
	Optional bool       `json:"optional,omitempty"`
}

type AssetRef struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	URL  string `json:"url,omitempty"`
}

type TemplateMetadata struct {
	SchemaVersion    int      `json:"schema_version"`
	ID               string   `json:"id"`
	Version          string   `json:"version"`
	Name             string   `json:"name"`
	DSLVersion       string   `json:"dsl_version"`
	TemplatePath     string   `json:"template_path"`
	AllowedVariables []string `json:"allowed_variables"`
}

func (m Manifest) Validate() error {
	if m.SchemaVersion != SchemaVersion || m.DSLVersion != DSLVersion {
		return errors.New("unsupported manifest schema or DSL version")
	}
	if !validID(m.ReleaseID) || !validVersion(m.Version) || m.PublishedAt.IsZero() {
		return errors.New("release_id, version and published_at are required")
	}
	if len(m.Assets) == 0 {
		return errors.New("a content Release must contain at least one asset")
	}
	seenIDs := map[string]struct{}{}
	seenPaths := map[string]struct{}{}
	seenReleaseNames := map[string]struct{}{}
	for _, asset := range m.Assets {
		if !validID(asset.ID) || !safeRelativePath(asset.Path) || asset.ReleaseName == "" || filepath.Base(asset.ReleaseName) != asset.ReleaseName || !sha256Pattern.MatchString(asset.SHA256) {
			return fmt.Errorf("invalid asset %q", asset.ID)
		}
		if asset.Type != "tutorial" && asset.Type != "template-metadata" && asset.Type != "template" && asset.Type != "image" {
			return fmt.Errorf("unsupported asset type %q", asset.Type)
		}
		if !validVersion(asset.Version) || asset.MediaType == "" {
			return fmt.Errorf("asset %q is missing version or media_type", asset.ID)
		}
		if _, ok := seenIDs[asset.ID]; ok {
			return fmt.Errorf("duplicate asset ID %q", asset.ID)
		}
		if _, ok := seenPaths[asset.Path]; ok {
			return fmt.Errorf("duplicate asset path %q", asset.Path)
		}
		if _, ok := seenReleaseNames[asset.ReleaseName]; ok {
			return fmt.Errorf("duplicate Release asset name %q", asset.ReleaseName)
		}
		seenIDs[asset.ID] = struct{}{}
		seenPaths[asset.Path] = struct{}{}
		seenReleaseNames[asset.ReleaseName] = struct{}{}
	}
	return nil
}

func (t Tutorial) Validate() error {
	if t.SchemaVersion != SchemaVersion || !validID(t.ID) || !validVersion(t.Version) || t.Title == "" {
		return errors.New("invalid tutorial metadata")
	}
	if t.Locale != "zh-CN" && t.Locale != "en-US" {
		return fmt.Errorf("unsupported tutorial locale %q", t.Locale)
	}
	if len(t.Steps) == 0 {
		return errors.New("tutorial must contain at least one stable step")
	}
	seen := map[string]struct{}{}
	for _, step := range t.Steps {
		if !validID(step.ID) || strings.TrimSpace(step.Title) == "" || strings.TrimSpace(step.BodyMD) == "" {
			return fmt.Errorf("invalid tutorial step %q", step.ID)
		}
		if _, ok := seen[step.ID]; ok {
			return fmt.Errorf("duplicate tutorial step ID %q", step.ID)
		}
		seen[step.ID] = struct{}{}
		for _, asset := range step.Assets {
			if err := asset.Validate(); err != nil {
				return fmt.Errorf("step %s: %w", step.ID, err)
			}
		}
	}
	return nil
}

func (a AssetRef) Validate() error {
	switch a.Kind {
	case "release", "site":
		if !validID(a.ID) || a.URL != "" {
			return errors.New("release/site asset requires only a stable ID")
		}
	case "external":
		parsed, err := url.Parse(a.URL)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || a.ID != "" {
			return errors.New("external asset requires only an absolute HTTPS URL")
		}
	default:
		return fmt.Errorf("unsupported asset reference kind %q", a.Kind)
	}
	return nil
}

func (m TemplateMetadata) Validate() error {
	if m.SchemaVersion != SchemaVersion || !validID(m.ID) || !validVersion(m.Version) || m.Name == "" {
		return errors.New("invalid template metadata")
	}
	if m.DSLVersion != DSLVersion || !safeRelativePath(m.TemplatePath) {
		return errors.New("unsupported template DSL or unsafe template path")
	}
	if len(m.AllowedVariables) == 0 {
		return errors.New("allowed_variables must not be empty")
	}
	seen := map[string]struct{}{}
	for _, variable := range m.AllowedVariables {
		if !AllowedVariables[variable] {
			return fmt.Errorf("variable %q is outside the closed context", variable)
		}
		if _, ok := seen[variable]; ok {
			return fmt.Errorf("duplicate allowed variable %q", variable)
		}
		seen[variable] = struct{}{}
	}
	return nil
}

var AllowedVariables = map[string]bool{
	"subscription.id":                true,
	"subscription.name":              true,
	"subscription.client_credential": true,
	"endpoint.base_url":              true,
	"settings_config":                true,
	"provider.id":                    true,
	"provider.name":                  true,
	"provider.application":           true,
	"provider.group":                 true,
	"provider.sort":                  true,
	"provider.models":                true,
	"provider.aliases":               true,
	"provider.pricing":               true,
	"provider.features":              true,
}

func validID(value string) bool      { return idPattern.MatchString(value) }
func validVersion(value string) bool { return versionPattern.MatchString(value) }

func safeRelativePath(value string) bool {
	if value == "" || filepath.IsAbs(value) {
		return false
	}
	cleaned := filepath.Clean(filepath.FromSlash(value))
	return cleaned != "." && cleaned != ".." && !strings.HasPrefix(cleaned, ".."+string(filepath.Separator))
}
