package imagecache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

type Cache struct {
	root      string
	resolver  Resolver
	maxBytes  int64
	maxPixels int64
	timeout   time.Duration
}

type Options struct {
	Resolver  Resolver
	MaxBytes  int64
	MaxPixels int64
	Timeout   time.Duration
}

type Entry struct {
	ID        string    `json:"id"`
	LocalName string    `json:"local_name"`
	MediaType string    `json:"media_type"`
	Size      int64     `json:"size"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	CachedAt  time.Time `json:"cached_at"`
}

type RefreshResult struct {
	Entry     Entry  `json:"entry"`
	Refreshed bool   `json:"refreshed"`
	Warning   string `json:"warning,omitempty"`
}

func New(root string, options Options) (*Cache, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absolute, 0o700); err != nil {
		return nil, err
	}
	if options.Resolver == nil {
		options.Resolver = net.DefaultResolver
	}
	if options.MaxBytes <= 0 {
		options.MaxBytes = 8 << 20
	}
	if options.MaxPixels <= 0 {
		options.MaxPixels = 20_000_000
	}
	if options.Timeout <= 0 || options.Timeout > 60*time.Second {
		options.Timeout = 15 * time.Second
	}
	return &Cache{root: filepath.Clean(absolute), resolver: options.Resolver, maxBytes: options.MaxBytes, maxPixels: options.MaxPixels, timeout: options.Timeout}, nil
}

func (c *Cache) ValidateRemoteURL(ctx context.Context, rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
		return errors.New("external image URL must be absolute HTTPS without userinfo")
	}
	if parsed.Fragment != "" {
		return errors.New("external image URL fragments are not accepted")
	}
	addresses, err := c.resolver.LookupIPAddr(ctx, parsed.Hostname())
	if err != nil || len(addresses) == 0 {
		return errors.New("external image host could not be resolved")
	}
	for _, address := range addresses {
		if !isPublicIP(address.IP) {
			return fmt.Errorf("external image host resolved to a blocked address")
		}
	}
	return nil
}

func (c *Cache) Refresh(ctx context.Context, rawURL string, previous *Entry) (RefreshResult, error) {
	entry, err := c.fetch(ctx, rawURL)
	if err == nil {
		return RefreshResult{Entry: entry, Refreshed: true}, nil
	}
	if previous != nil && c.entryExists(*previous) {
		return RefreshResult{Entry: *previous, Refreshed: false, Warning: err.Error()}, nil
	}
	return RefreshResult{}, err
}

func (c *Cache) StoreUpload(reader io.Reader, declaredMediaType string) (Entry, error) {
	body, err := readLimited(reader, c.maxBytes)
	if err != nil {
		return Entry{}, err
	}
	return c.storeValidated(body, declaredMediaType)
}

func (c *Cache) CollectGarbage(referencedIDs map[string]bool) ([]string, error) {
	entries, err := os.ReadDir(c.root)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, item := range entries {
		if item.IsDir() {
			continue
		}
		id := strings.TrimSuffix(item.Name(), filepath.Ext(item.Name()))
		if !isDigest(id) || referencedIDs[id] {
			continue
		}
		path := filepath.Join(c.root, item.Name())
		if err := os.Remove(path); err != nil {
			return removed, err
		}
		removed = append(removed, id)
	}
	return removed, nil
}

func (c *Cache) fetch(parent context.Context, rawURL string) (Entry, error) {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()
	if err := c.ValidateRemoteURL(ctx, rawURL); err != nil {
		return Entry{}, err
	}
	transport := &http.Transport{
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: c.timeout,
		DialContext:           c.safeDialContext,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport:     transport,
		Timeout:       c.timeout,
		CheckRedirect: c.checkRedirect,
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Entry{}, err
	}
	request.Header.Set("Accept", "image/png,image/jpeg,image/gif")
	request.Header.Set("User-Agent", "hamster-managed-content-image-cache")
	response, err := client.Do(request)
	if err != nil {
		return Entry{}, fmt.Errorf("fetch external image: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return Entry{}, fmt.Errorf("external image returned HTTP %d", response.StatusCode)
	}
	body, err := readLimited(response.Body, c.maxBytes)
	if err != nil {
		return Entry{}, err
	}
	return c.storeValidated(body, response.Header.Get("Content-Type"))
}

func (c *Cache) checkRedirect(request *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("external image exceeded redirect limit")
	}
	return c.ValidateRemoteURL(request.Context(), request.URL.String())
}

func (c *Cache) safeDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addresses, err := c.resolver.LookupIPAddr(ctx, host)
	if err != nil || len(addresses) == 0 {
		return nil, errors.New("image host DNS lookup failed during connection")
	}
	for _, resolved := range addresses {
		if !isPublicIP(resolved.IP) {
			return nil, errors.New("image host DNS changed to a blocked address")
		}
	}
	dialer := net.Dialer{Timeout: c.timeout, KeepAlive: 15 * time.Second}
	return dialer.DialContext(ctx, network, net.JoinHostPort(addresses[0].IP.String(), port))
}

func (c *Cache) storeValidated(body []byte, declaredMediaType string) (Entry, error) {
	mediaType := http.DetectContentType(body)
	extension := ""
	switch mediaType {
	case "image/png":
		extension = ".png"
	case "image/jpeg":
		extension = ".jpg"
	case "image/gif":
		extension = ".gif"
	default:
		return Entry{}, fmt.Errorf("unsupported image MIME %q", mediaType)
	}
	declared := strings.ToLower(strings.TrimSpace(strings.Split(declaredMediaType, ";")[0]))
	if declared != "" && declared != "application/octet-stream" && declared != mediaType {
		return Entry{}, fmt.Errorf("declared image MIME %q does not match %q", declared, mediaType)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return Entry{}, errors.New("image dimensions could not be decoded")
	}
	if int64(config.Width) > c.maxPixels/int64(config.Height) {
		return Entry{}, fmt.Errorf("image exceeds pixel limit")
	}
	digest := sha256.Sum256(body)
	id := hex.EncodeToString(digest[:])
	name := id + extension
	path := filepath.Join(c.root, name)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		temporary := path + fmt.Sprintf(".tmp-%d", time.Now().UnixNano())
		if err := os.WriteFile(temporary, body, 0o600); err != nil {
			return Entry{}, err
		}
		if err := os.Rename(temporary, path); err != nil {
			_ = os.Remove(temporary)
			return Entry{}, err
		}
	} else if err != nil {
		return Entry{}, err
	}
	return Entry{ID: id, LocalName: name, MediaType: mediaType, Size: int64(len(body)), Width: config.Width, Height: config.Height, CachedAt: time.Now().UTC()}, nil
}

func (c *Cache) entryExists(entry Entry) bool {
	if !isDigest(entry.ID) || filepath.Base(entry.LocalName) != entry.LocalName || !strings.HasPrefix(entry.LocalName, entry.ID+".") {
		return false
	}
	body, err := os.ReadFile(filepath.Join(c.root, entry.LocalName))
	if err != nil || int64(len(body)) > c.maxBytes {
		return false
	}
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:]) == entry.ID
}

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("image exceeds byte limit")
	}
	return body, nil
}

func isPublicIP(ip net.IP) bool {
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return false
	}
	for _, network := range blockedNetworks {
		if network.Contains(ip) {
			return false
		}
	}
	return true
}

var blockedNetworks = mustNetworks(
	"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24",
	"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
	"2001:db8::/32",
)

func mustNetworks(values ...string) []*net.IPNet {
	networks := make([]*net.IPNet, 0, len(values))
	for _, value := range values {
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			panic(err)
		}
		networks = append(networks, network)
	}
	return networks
}

func isDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
