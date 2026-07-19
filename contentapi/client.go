package contentapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type ReleaseClient struct {
	HTTP    *http.Client
	BaseURL string
}

type Snapshot struct {
	Tag            string
	Manifest       Manifest
	ManifestBytes  []byte
	SignatureBytes []byte
	Assets         map[string][]byte
}

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type publishedRelease struct {
	TagName    string         `json:"tag_name"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Assets     []releaseAsset `json:"assets"`
}

func NewReleaseClient() ReleaseClient {
	return ReleaseClient{
		HTTP:    &http.Client{Timeout: 45 * time.Second},
		BaseURL: "https://api.github.com/repos/hamster-switch/managed-content",
	}
}

func (c ReleaseClient) Fetch(ctx context.Context, tag string) (Snapshot, error) {
	if tag != "" {
		body, err := c.get(ctx, c.BaseURL+"/releases/tags/"+url.PathEscape(tag), 4<<20)
		if err != nil {
			return Snapshot{}, err
		}
		var published publishedRelease
		if err := json.Unmarshal(body, &published); err != nil {
			return Snapshot{}, fmt.Errorf("decode managed-content Release: %w", err)
		}
		return c.fetchPublished(ctx, published)
	}
	body, err := c.get(ctx, c.BaseURL+"/releases?per_page=100", 4<<20)
	if err != nil {
		return Snapshot{}, err
	}
	var releases []publishedRelease
	if err := json.Unmarshal(body, &releases); err != nil {
		return Snapshot{}, fmt.Errorf("decode managed-content Releases: %w", err)
	}
	for _, published := range releases {
		if published.Draft || published.Prerelease || !strings.HasPrefix(published.TagName, "content-v") {
			continue
		}
		snapshot, err := c.fetchPublished(ctx, published)
		if err != nil {
			return Snapshot{}, fmt.Errorf("refuse invalid formal managed-content Release %s: %w", published.TagName, err)
		}
		return snapshot, nil
	}
	return Snapshot{}, errors.New("no formal managed-content Release is available")
}

func (c ReleaseClient) fetchPublished(ctx context.Context, published publishedRelease) (Snapshot, error) {
	if published.Draft || published.Prerelease || !strings.HasPrefix(published.TagName, "content-v") {
		return Snapshot{}, errors.New("only formal content-v Releases are accepted")
	}
	assets := make(map[string]releaseAsset, len(published.Assets))
	for _, asset := range published.Assets {
		assets[asset.Name] = asset
	}
	manifestAsset, ok := assets["manifest.json"]
	if !ok {
		return Snapshot{}, errors.New("managed-content Release is missing manifest.json")
	}
	signatureAsset, ok := assets["manifest.json.sig"]
	if !ok {
		return Snapshot{}, errors.New("managed-content Release is missing manifest.json.sig")
	}
	manifestBytes, err := c.get(ctx, manifestAsset.BrowserDownloadURL, 4<<20)
	if err != nil {
		return Snapshot{}, fmt.Errorf("download managed-content manifest: %w", err)
	}
	signatureBytes, err := c.get(ctx, signatureAsset.BrowserDownloadURL, 4096)
	if err != nil {
		return Snapshot{}, fmt.Errorf("download managed-content signature: %w", err)
	}
	manifest, err := VerifyManifest(manifestBytes, signatureBytes)
	if err != nil {
		return Snapshot{}, err
	}
	if published.TagName != "content-v"+manifest.Version {
		return Snapshot{}, errors.New("managed-content Release tag does not match signed manifest version")
	}
	downloaded := make(map[string][]byte, len(manifest.Assets))
	var total int64
	for _, declared := range manifest.Assets {
		asset, ok := assets[declared.ReleaseName]
		if !ok {
			return Snapshot{}, fmt.Errorf("managed-content Release is missing declared asset %q", declared.ReleaseName)
		}
		body, err := c.get(ctx, asset.BrowserDownloadURL, 32<<20)
		if err != nil {
			return Snapshot{}, fmt.Errorf("download managed-content asset %q: %w", declared.ReleaseName, err)
		}
		total += int64(len(body))
		if total > 256<<20 {
			return Snapshot{}, errors.New("managed-content snapshot exceeds 256 MiB")
		}
		downloaded[declared.ReleaseName] = body
	}
	if err := ValidateSnapshotAssets(manifest, downloaded); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Tag: published.TagName, Manifest: manifest, ManifestBytes: manifestBytes, SignatureBytes: signatureBytes, Assets: downloaded}, nil
}

func (c ReleaseClient) get(ctx context.Context, endpoint string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "hamster-managed-content")
	response, err := c.HTTP.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request managed-content Release: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return nil, fmt.Errorf("managed-content Release endpoint returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, errors.New("managed-content Release response exceeded its size limit")
	}
	return body, nil
}
