package contentapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

var safeOverrideID = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*$`)
var safeVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?$`)

type Store struct {
	root string
	mu   sync.Mutex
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

type storeState struct {
	SchemaVersion    int      `json:"schema_version"`
	CandidateVersion string   `json:"candidate_version,omitempty"`
	AdoptedVersion   string   `json:"adopted_version,omitempty"`
	History          []string `json:"history,omitempty"`
}

type Preview struct {
	CandidateVersion string         `json:"candidate_version"`
	AdoptedVersion   string         `json:"adopted_version,omitempty"`
	Assets           Diff           `json:"assets"`
	TutorialSteps    []TutorialDiff `json:"tutorial_steps,omitempty"`
	Conflicts        []Conflict     `json:"conflicts,omitempty"`
}

type TutorialDiff struct {
	TutorialID string   `json:"tutorial_id"`
	Added      []string `json:"added,omitempty"`
	Modified   []string `json:"modified,omitempty"`
	Deleted    []string `json:"deleted,omitempty"`
}

type Conflict struct {
	Kind       string `json:"kind"`
	AssetID    string `json:"asset_id"`
	StepID     string `json:"step_id,omitempty"`
	OverrideID string `json:"override_id"`
}

type Override struct {
	Kind      string    `json:"kind"`
	AssetID   string    `json:"asset_id"`
	StepID    string    `json:"step_id,omitempty"`
	SHA256    string    `json:"sha256"`
	UpdatedAt time.Time `json:"updated_at"`
}

type AssetContent struct {
	Version string `json:"version"`
	Asset   Asset  `json:"asset"`
	Body    []byte `json:"body"`
}

type overrideRecord struct {
	Override
	ContentBase64 string `json:"content_base64"`
}

func NewStore(root string) (*Store, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absolute, 0o700); err != nil {
		return nil, err
	}
	return &Store{root: filepath.Clean(absolute)}, nil
}

func (s *Store) StageCandidate(manifestBytes, signatureBytes []byte, assets map[string][]byte) error {
	manifest, err := VerifyManifest(manifestBytes, signatureBytes)
	if err != nil {
		return err
	}
	return s.stageVerifiedCandidate(manifest, manifestBytes, signatureBytes, assets)
}

func (s *Store) StageSnapshot(snapshot Snapshot) error {
	return s.StageCandidate(snapshot.ManifestBytes, snapshot.SignatureBytes, snapshot.Assets)
}

func (s *Store) stageVerifiedCandidate(manifest Manifest, manifestBytes, signatureBytes []byte, assets map[string][]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := manifest.Validate(); err != nil {
		return err
	}
	if err := ValidateSnapshotAssets(manifest, assets); err != nil {
		return err
	}
	destination := s.snapshotDir("candidates", manifest.Version)
	if existing, err := os.ReadFile(filepath.Join(destination, "manifest.json")); err == nil {
		if digestBytes(existing) == digestBytes(manifestBytes) {
			return s.updateCandidateState(manifest.Version)
		}
		return fmt.Errorf("candidate version %s already exists with different content", manifest.Version)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	temporary := destination + fmt.Sprintf(".tmp-%d", time.Now().UnixNano())
	if err := os.MkdirAll(filepath.Join(temporary, "assets"), 0o700); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(temporary)
		}
	}()
	if err := os.WriteFile(filepath.Join(temporary, "manifest.json"), manifestBytes, 0o600); err != nil {
		return err
	}
	if len(signatureBytes) > 0 {
		if err := os.WriteFile(filepath.Join(temporary, "manifest.json.sig"), signatureBytes, 0o600); err != nil {
			return err
		}
	}
	for _, asset := range manifest.Assets {
		if err := os.WriteFile(filepath.Join(temporary, "assets", asset.ReleaseName), assets[asset.ReleaseName], 0o600); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	if err := os.Rename(temporary, destination); err != nil {
		return err
	}
	committed = true
	return s.updateCandidateState(manifest.Version)
}

func (s *Store) PreviewCandidate() (Preview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.loadState()
	if err != nil {
		return Preview{}, err
	}
	if state.CandidateVersion == "" {
		return Preview{}, errors.New("no verified candidate is staged")
	}
	candidate, err := s.loadManifest("candidates", state.CandidateVersion)
	if err != nil {
		return Preview{}, err
	}
	preview := Preview{CandidateVersion: candidate.Version, AdoptedVersion: state.AdoptedVersion}
	var current Manifest
	if state.AdoptedVersion != "" {
		current, err = s.loadManifest("adopted", state.AdoptedVersion)
		if err != nil {
			return Preview{}, err
		}
	}
	preview.Assets = compareManifests(current, candidate)
	overrides, err := s.listOverridesUnlocked()
	if err != nil {
		return Preview{}, err
	}
	preview.TutorialSteps, preview.Conflicts, err = s.previewAssetDetails(current, candidate, overrides)
	if err != nil {
		return Preview{}, err
	}
	return preview, nil
}

func (s *Store) ReadCandidateAsset(assetID string) (AssetContent, error) {
	return s.readSelectedAsset("candidate", assetID)
}

func (s *Store) ReadAdoptedAsset(assetID string) (AssetContent, error) {
	return s.readSelectedAsset("adopted", assetID)
}

func (s *Store) readSelectedAsset(selection, assetID string) (AssetContent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !safeOverrideID.MatchString(assetID) {
		return AssetContent{}, errors.New("invalid asset ID")
	}
	state, err := s.loadState()
	if err != nil {
		return AssetContent{}, err
	}
	version := state.CandidateVersion
	kind := "candidates"
	if selection == "adopted" {
		version = state.AdoptedVersion
		kind = "adopted"
	}
	if version == "" {
		return AssetContent{}, fmt.Errorf("no %s snapshot is selected", selection)
	}
	manifest, err := s.loadManifest(kind, version)
	if err != nil {
		return AssetContent{}, err
	}
	for _, asset := range manifest.Assets {
		if asset.ID != assetID {
			continue
		}
		body, err := os.ReadFile(filepath.Join(s.snapshotDir(kind, version), "assets", asset.ReleaseName))
		if err != nil {
			return AssetContent{}, err
		}
		if err := VerifyAsset(manifest, asset.ReleaseName, body); err != nil {
			return AssetContent{}, err
		}
		return AssetContent{Version: version, Asset: asset, Body: body}, nil
	}
	return AssetContent{}, fmt.Errorf("asset %q is not present in the %s snapshot", assetID, selection)
}

func (s *Store) AdoptedVersions() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.loadState()
	if err != nil {
		return nil, err
	}
	versions := append([]string(nil), state.History...)
	if state.AdoptedVersion != "" {
		versions = appendUnique(versions, state.AdoptedVersion)
	}
	sort.Strings(versions)
	return versions, nil
}

func (s *Store) AdoptCandidate(confirmVersion string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.loadState()
	if err != nil {
		return err
	}
	if state.CandidateVersion == "" || confirmVersion != state.CandidateVersion {
		return errors.New("adoption requires the exact staged candidate version")
	}
	source := s.snapshotDir("candidates", state.CandidateVersion)
	destination := s.snapshotDir("adopted", state.CandidateVersion)
	if _, err := os.Stat(destination); errors.Is(err, os.ErrNotExist) {
		if err := copyTree(source, destination); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if state.AdoptedVersion != "" && state.AdoptedVersion != state.CandidateVersion {
		state.History = appendUnique(state.History, state.AdoptedVersion)
	}
	state.AdoptedVersion = state.CandidateVersion
	return s.writeState(state)
}

func (s *Store) RejectCandidate(confirmVersion string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.loadState()
	if err != nil {
		return err
	}
	if state.CandidateVersion == "" || confirmVersion != state.CandidateVersion {
		return errors.New("rejection requires the exact staged candidate version")
	}
	state.CandidateVersion = ""
	return s.writeState(state)
}

func (s *Store) Rollback(confirmVersion string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.loadState()
	if err != nil {
		return err
	}
	if !safeVersion.MatchString(confirmVersion) || confirmVersion == state.AdoptedVersion {
		return errors.New("rollback requires a different exact adopted version")
	}
	if _, err := os.Stat(filepath.Join(s.snapshotDir("adopted", confirmVersion), "manifest.json")); err != nil {
		return fmt.Errorf("rollback snapshot is unavailable: %w", err)
	}
	if state.AdoptedVersion != "" {
		state.History = appendUnique(state.History, state.AdoptedVersion)
	}
	state.AdoptedVersion = confirmVersion
	return s.writeState(state)
}

func (s *Store) PutTutorialStepOverride(tutorialID, stepID string, body []byte) (Override, error) {
	return s.putOverride("tutorial-step", tutorialID, stepID, body)
}

func (s *Store) PutTemplateOverride(templateID string, body []byte) (Override, error) {
	return s.putOverride("template", templateID, "", body)
}

func (s *Store) putOverride(kind, assetID, stepID string, body []byte) (Override, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !safeOverrideID.MatchString(assetID) || (kind == "tutorial-step" && !safeOverrideID.MatchString(stepID)) || len(body) == 0 {
		return Override{}, errors.New("override IDs and body must be valid")
	}
	override := Override{Kind: kind, AssetID: assetID, StepID: stepID, SHA256: digestBytes(body), UpdatedAt: time.Now().UTC()}
	directory := filepath.Join(s.root, "overrides", kind, assetID)
	name := "override.content"
	if stepID != "" {
		name = stepID + ".content"
	}
	record := overrideRecord{Override: override, ContentBase64: base64.StdEncoding.EncodeToString(body)}
	metadata, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return Override{}, err
	}
	metadata = append(metadata, '\n')
	if err := atomicWrite(filepath.Join(directory, name+".json"), metadata, 0o600); err != nil {
		return Override{}, err
	}
	return override, nil
}

func (s *Store) ReadOverride(kind, assetID, stepID string) (Override, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if (kind != "tutorial-step" && kind != "template") || !safeOverrideID.MatchString(assetID) || (kind == "tutorial-step" && !safeOverrideID.MatchString(stepID)) || (kind == "template" && stepID != "") {
		return Override{}, nil, errors.New("invalid override identity")
	}
	name := "override.content"
	if stepID != "" {
		name = stepID + ".content"
	}
	path := filepath.Join(s.root, "overrides", kind, assetID, name+".json")
	body, err := os.ReadFile(path)
	if err != nil {
		return Override{}, nil, err
	}
	var record overrideRecord
	if err := json.Unmarshal(body, &record); err != nil {
		return Override{}, nil, err
	}
	content, err := base64.StdEncoding.DecodeString(record.ContentBase64)
	if err != nil || digestBytes(content) != record.SHA256 {
		return Override{}, nil, errors.New("site override record failed integrity validation")
	}
	return record.Override, content, nil
}

func (s *Store) ListOverrides() ([]Override, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listOverridesUnlocked()
}

func (s *Store) listOverridesUnlocked() ([]Override, error) {
	root := filepath.Join(s.root, "overrides")
	var overrides []Override
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".content.json") {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var override Override
		if err := json.Unmarshal(body, &override); err != nil {
			return err
		}
		overrides = append(overrides, override)
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	sort.Slice(overrides, func(i, j int) bool {
		return overrides[i].Kind+overrides[i].AssetID+overrides[i].StepID < overrides[j].Kind+overrides[j].AssetID+overrides[j].StepID
	})
	return overrides, err
}

func (s *Store) previewAssetDetails(current, candidate Manifest, overrides []Override) ([]TutorialDiff, []Conflict, error) {
	currentByID := assetMap(current)
	candidateByID := assetMap(candidate)
	templateIDs, err := s.templateIDs(candidate)
	if err != nil {
		return nil, nil, err
	}
	var tutorials []TutorialDiff
	var conflicts []Conflict
	conflictKeys := map[string]bool{}
	for id, next := range candidateByID {
		previous, existed := currentByID[id]
		if next.Type == "tutorial" && (!existed || previous.SHA256 != next.SHA256) {
			var oldTutorial, newTutorial Tutorial
			if existed {
				if err := s.readAssetJSON("adopted", current.Version, previous.ReleaseName, &oldTutorial); err != nil {
					return nil, nil, err
				}
			}
			if err := s.readAssetJSON("candidates", candidate.Version, next.ReleaseName, &newTutorial); err != nil {
				return nil, nil, err
			}
			diff := compareTutorial(oldTutorial, newTutorial)
			diff.TutorialID = id
			tutorials = append(tutorials, diff)
			for _, override := range overrides {
				if override.Kind == "tutorial-step" && override.AssetID == id && contains(append(diff.Modified, diff.Deleted...), override.StepID) {
					conflicts = append(conflicts, Conflict{Kind: "tutorial-step", AssetID: id, StepID: override.StepID, OverrideID: override.SHA256})
				}
			}
		}
		if (next.Type == "template" || next.Type == "template-metadata") && existed && previous.SHA256 != next.SHA256 {
			stableID := templateIDs[next.Path]
			if stableID == "" && next.Type == "template-metadata" {
				var metadata TemplateMetadata
				if err := s.readAssetJSON("candidates", candidate.Version, next.ReleaseName, &metadata); err != nil {
					return nil, nil, err
				}
				stableID = metadata.ID
			}
			for _, override := range overrides {
				key := "template:" + stableID
				if stableID != "" && override.Kind == "template" && override.AssetID == stableID && !conflictKeys[key] {
					conflicts = append(conflicts, Conflict{Kind: "template", AssetID: stableID, OverrideID: override.SHA256})
					conflictKeys[key] = true
				}
			}
		}
	}
	sort.Slice(tutorials, func(i, j int) bool { return tutorials[i].TutorialID < tutorials[j].TutorialID })
	sort.Slice(conflicts, func(i, j int) bool {
		return conflicts[i].Kind+conflicts[i].AssetID+conflicts[i].StepID < conflicts[j].Kind+conflicts[j].AssetID+conflicts[j].StepID
	})
	return tutorials, conflicts, nil
}

func (s *Store) templateIDs(candidate Manifest) (map[string]string, error) {
	values := map[string]string{}
	for _, asset := range candidate.Assets {
		if asset.Type != "template-metadata" {
			continue
		}
		var metadata TemplateMetadata
		if err := s.readAssetJSON("candidates", candidate.Version, asset.ReleaseName, &metadata); err != nil {
			return nil, err
		}
		values[metadata.TemplatePath] = metadata.ID
	}
	return values, nil
}

func (s *Store) readAssetJSON(kind, version, releaseName string, value any) error {
	body, err := os.ReadFile(filepath.Join(s.snapshotDir(kind, version), "assets", releaseName))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, value)
}

func (s *Store) updateCandidateState(version string) error {
	state, err := s.loadState()
	if err != nil {
		return err
	}
	state.CandidateVersion = version
	return s.writeState(state)
}

func (s *Store) loadState() (storeState, error) {
	body, err := os.ReadFile(filepath.Join(s.root, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return storeState{SchemaVersion: 1}, nil
	}
	if err != nil {
		return storeState{}, err
	}
	var state storeState
	if err := json.Unmarshal(body, &state); err != nil {
		return storeState{}, err
	}
	if state.SchemaVersion != 1 {
		return storeState{}, errors.New("unsupported managed-content store schema")
	}
	return state, nil
}

func (s *Store) writeState(state storeState) error {
	state.SchemaVersion = 1
	body, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(s.root, "state.json"), append(body, '\n'), 0o600)
}

func (s *Store) loadManifest(kind, version string) (Manifest, error) {
	body, err := os.ReadFile(filepath.Join(s.snapshotDir(kind, version), "manifest.json"))
	if err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return Manifest{}, err
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func (s *Store) snapshotDir(kind, version string) string {
	return filepath.Join(s.root, kind, version)
}

func compareManifests(current, candidate Manifest) Diff {
	currentByID := assetMap(current)
	candidateByID := assetMap(candidate)
	var result Diff
	for id, next := range candidateByID {
		previous, ok := currentByID[id]
		if !ok {
			result.Added = append(result.Added, Change{ID: id, Type: next.Type})
		} else if previous.SHA256 != next.SHA256 || previous.Version != next.Version || previous.ReleaseName != next.ReleaseName {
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

func compareTutorial(current, candidate Tutorial) TutorialDiff {
	currentSteps := map[string]TutorialStep{}
	candidateSteps := map[string]TutorialStep{}
	for _, step := range current.Steps {
		currentSteps[step.ID] = step
	}
	for _, step := range candidate.Steps {
		candidateSteps[step.ID] = step
	}
	var result TutorialDiff
	for id, next := range candidateSteps {
		previous, ok := currentSteps[id]
		if !ok {
			result.Added = append(result.Added, id)
		} else if digestJSON(previous) != digestJSON(next) {
			result.Modified = append(result.Modified, id)
		}
	}
	for id := range currentSteps {
		if _, ok := candidateSteps[id]; !ok {
			result.Deleted = append(result.Deleted, id)
		}
	}
	sort.Strings(result.Added)
	sort.Strings(result.Modified)
	sort.Strings(result.Deleted)
	return result
}

func assetMap(manifest Manifest) map[string]Asset {
	values := make(map[string]Asset, len(manifest.Assets))
	for _, asset := range manifest.Assets {
		values[asset.ID] = asset
	}
	return values
}

func copyTree(source, destination string) error {
	temporary := destination + fmt.Sprintf(".tmp-%d", time.Now().UnixNano())
	if err := filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil || strings.HasPrefix(relative, "..") {
			return errors.New("snapshot path escaped source")
		}
		target := filepath.Join(temporary, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, body, 0o600)
	}); err != nil {
		_ = os.RemoveAll(temporary)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		_ = os.RemoveAll(temporary)
		return err
	}
	if err := os.Rename(temporary, destination); err != nil {
		_ = os.RemoveAll(temporary)
		return err
	}
	return nil
}

func atomicWrite(path string, body []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temporary := path + fmt.Sprintf(".tmp-%d", time.Now().UnixNano())
	if err := os.WriteFile(temporary, body, mode); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		_ = os.Remove(path)
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func digestBytes(body []byte) string {
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}

func digestJSON(value any) string {
	body, _ := json.Marshal(value)
	return digestBytes(body)
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func contains(values []string, value string) bool {
	for _, existing := range values {
		if existing == value {
			return true
		}
	}
	return false
}

func sortChanges(values []Change) {
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
}
