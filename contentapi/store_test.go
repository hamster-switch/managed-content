package contentapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestStoreStagesPreviewsAdoptsAndRollsBackWithoutOverwritingOverrides(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manifestV1, manifestBodyV1, assetsV1 := tutorialSnapshot(t, "1.0.0", "original body")
	if err := store.stageVerifiedCandidate(manifestV1, manifestBodyV1, nil, assetsV1); err != nil {
		t.Fatal(err)
	}
	if err := store.AdoptCandidate("wrong"); err == nil {
		t.Fatal("expected exact-version confirmation")
	}
	if err := store.AdoptCandidate("1.0.0"); err != nil {
		t.Fatal(err)
	}
	override, err := store.PutTutorialStepOverride("configuration-guide", "install", []byte("site-specific body"))
	if err != nil {
		t.Fatal(err)
	}
	manifestV2, manifestBodyV2, assetsV2 := tutorialSnapshot(t, "2.0.0", "remote changed body")
	if err := store.stageVerifiedCandidate(manifestV2, manifestBodyV2, nil, assetsV2); err != nil {
		t.Fatal(err)
	}
	preview, err := store.PreviewCandidate()
	if err != nil {
		t.Fatal(err)
	}
	if preview.AdoptedVersion != "1.0.0" || len(preview.TutorialSteps) != 1 || len(preview.TutorialSteps[0].Modified) != 1 {
		t.Fatalf("unexpected preview: %#v", preview)
	}
	if len(preview.Conflicts) != 1 || preview.Conflicts[0].OverrideID != override.SHA256 {
		t.Fatalf("expected site override conflict: %#v", preview.Conflicts)
	}
	if err := store.AdoptCandidate("2.0.0"); err != nil {
		t.Fatal(err)
	}
	candidateAsset, err := store.ReadCandidateAsset("configuration-guide")
	if err != nil || candidateAsset.Version != "2.0.0" || !strings.Contains(string(candidateAsset.Body), "remote changed body") {
		t.Fatalf("candidate asset read failed: %#v %v", candidateAsset, err)
	}
	if err := store.Rollback("1.0.0"); err != nil {
		t.Fatal(err)
	}
	preview, err = store.PreviewCandidate()
	if err != nil {
		t.Fatal(err)
	}
	if preview.AdoptedVersion != "1.0.0" {
		t.Fatalf("rollback did not switch adopted snapshot: %#v", preview)
	}
	adoptedAsset, err := store.ReadAdoptedAsset("configuration-guide")
	if err != nil || adoptedAsset.Version != "1.0.0" || !strings.Contains(string(adoptedAsset.Body), "original body") {
		t.Fatalf("adopted asset read failed: %#v %v", adoptedAsset, err)
	}
	versions, err := store.AdoptedVersions()
	if err != nil || len(versions) != 2 || versions[0] != "1.0.0" || versions[1] != "2.0.0" {
		t.Fatalf("unexpected adopted history: %#v %v", versions, err)
	}
	overrides, err := store.ListOverrides()
	if err != nil || len(overrides) != 1 || overrides[0].SHA256 != override.SHA256 {
		t.Fatalf("rollback changed site overrides: %#v, %v", overrides, err)
	}
	stored, content, err := store.ReadOverride("tutorial-step", "configuration-guide", "install")
	if err != nil || stored.SHA256 != override.SHA256 || string(content) != "site-specific body" {
		t.Fatalf("override content did not round-trip: %#v %q %v", stored, content, err)
	}
}

func TestStoreRejectLeavesAdoptedSnapshotUntouched(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manifest, manifestBody, assets := tutorialSnapshot(t, "1.0.0", "body")
	if err := store.stageVerifiedCandidate(manifest, manifestBody, nil, assets); err != nil {
		t.Fatal(err)
	}
	if err := store.AdoptCandidate("1.0.0"); err != nil {
		t.Fatal(err)
	}
	manifest, manifestBody, assets = tutorialSnapshot(t, "2.0.0", "new body")
	if err := store.stageVerifiedCandidate(manifest, manifestBody, nil, assets); err != nil {
		t.Fatal(err)
	}
	if err := store.RejectCandidate("wrong"); err == nil {
		t.Fatal("expected exact-version rejection confirmation")
	}
	if err := store.RejectCandidate("2.0.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewCandidate(); err == nil || !strings.Contains(err.Error(), "no verified candidate") {
		t.Fatalf("expected candidate pointer to be cleared, got %v", err)
	}
	if err := store.Rollback("1.0.0"); err == nil || !strings.Contains(err.Error(), "different") {
		t.Fatalf("adopted version changed after rejection: %v", err)
	}
}

func TestTemplateConflictUsesStableTemplateID(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manifest, manifestBody, assets := templateSnapshot(t, "1.0.0", "name: {{subscription.name}}\n")
	if err := store.stageVerifiedCandidate(manifest, manifestBody, nil, assets); err != nil {
		t.Fatal(err)
	}
	if err := store.AdoptCandidate("1.0.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PutTemplateOverride("generic-template", []byte("site template")); err != nil {
		t.Fatal(err)
	}
	manifest, manifestBody, assets = templateSnapshot(t, "2.0.0", "name: {{subscription.name}}\nversion: 2\n")
	if err := store.stageVerifiedCandidate(manifest, manifestBody, nil, assets); err != nil {
		t.Fatal(err)
	}
	preview, err := store.PreviewCandidate()
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Conflicts) != 1 || preview.Conflicts[0].AssetID != "generic-template" {
		t.Fatalf("expected stable template conflict, got %#v", preview.Conflicts)
	}
}

func tutorialSnapshot(t *testing.T, version, stepBody string) (Manifest, []byte, map[string][]byte) {
	t.Helper()
	tutorial := Tutorial{
		SchemaVersion: 1, ID: "configuration-guide", Version: version,
		Locale: "zh-CN", Title: "配置订阅教程",
		Steps: []TutorialStep{{ID: "install", Title: "安装", BodyMD: stepBody}},
	}
	assetBody, err := json.Marshal(tutorial)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(assetBody)
	manifest := Manifest{
		SchemaVersion: 1, ReleaseID: "official-content-" + strings.ReplaceAll(version, ".", "-"),
		Version: version, PublishedAt: time.Now().UTC(), DSLVersion: "hamster-template/v1",
		Assets: []Asset{{
			ID: "configuration-guide", Path: "tutorials/configuration-guide.json",
			ReleaseName: "configuration-guide.json", Type: "tutorial", Version: version,
			SHA256: hex.EncodeToString(digest[:]), MediaType: "application/json",
		}},
	}
	manifestBody, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifestBody = append(manifestBody, '\n')
	return manifest, manifestBody, map[string][]byte{"configuration-guide.json": assetBody}
}

func templateSnapshot(t *testing.T, version, templateBody string) (Manifest, []byte, map[string][]byte) {
	t.Helper()
	metadata := TemplateMetadata{
		SchemaVersion: 1, ID: "generic-template", Version: version, Name: "Generic",
		DSLVersion: "hamster-template/v1", TemplatePath: "templates/generic.yaml.tmpl",
		AllowedVariables: []string{"subscription.name"},
	}
	metadataBody, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	metadataDigest := sha256.Sum256(metadataBody)
	templateDigest := sha256.Sum256([]byte(templateBody))
	manifest := Manifest{
		SchemaVersion: 1, ReleaseID: "official-template-" + strings.ReplaceAll(version, ".", "-"),
		Version: version, PublishedAt: time.Now().UTC(), DSLVersion: "hamster-template/v1",
		Assets: []Asset{
			{ID: "generic-template-metadata", Path: "templates/generic.template.json", ReleaseName: "generic.template.json", Type: "template-metadata", Version: version, SHA256: hex.EncodeToString(metadataDigest[:]), MediaType: "application/json"},
			{ID: "generic-template-body", Path: "templates/generic.yaml.tmpl", ReleaseName: "generic.yaml.tmpl", Type: "template", Version: version, SHA256: hex.EncodeToString(templateDigest[:]), MediaType: "application/x-yaml"},
		},
	}
	manifestBody, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifestBody = append(manifestBody, '\n')
	return manifest, manifestBody, map[string][]byte{
		"generic.template.json": metadataBody,
		"generic.yaml.tmpl":     []byte(templateBody),
	}
}
