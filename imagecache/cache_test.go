package imagecache

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

type fakeResolver struct {
	responses [][]net.IPAddr
	calls     int
}

func (r *fakeResolver) LookupIPAddr(_ context.Context, _ string) ([]net.IPAddr, error) {
	index := r.calls
	if index >= len(r.responses) {
		index = len(r.responses) - 1
	}
	r.calls++
	return r.responses[index], nil
}

func TestValidateRemoteURLBlocksPrivateMetadataAndReservedNetworks(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "192.0.2.1", "2001:db8::1"} {
		resolver := &fakeResolver{responses: [][]net.IPAddr{{{IP: net.ParseIP(address)}}}}
		cache, err := New(t.TempDir(), Options{Resolver: resolver})
		if err != nil {
			t.Fatal(err)
		}
		if err := cache.ValidateRemoteURL(context.Background(), "https://images.example/item.png"); err == nil {
			t.Fatalf("expected %s to be blocked", address)
		}
	}
}

func TestSafeDialRejectsDNSRebindingBeforeConnection(t *testing.T) {
	resolver := &fakeResolver{responses: [][]net.IPAddr{
		{{IP: net.ParseIP("8.8.8.8")}},
		{{IP: net.ParseIP("127.0.0.1")}},
	}}
	cache, err := New(t.TempDir(), Options{Resolver: resolver, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.ValidateRemoteURL(context.Background(), "https://images.example/item.png"); err != nil {
		t.Fatal(err)
	}
	_, err = cache.safeDialContext(context.Background(), "tcp", "images.example:443")
	if err == nil || !strings.Contains(err.Error(), "DNS changed") {
		t.Fatalf("expected DNS rebinding rejection, got %v", err)
	}
}

func TestRedirectToPrivateAddressIsRejected(t *testing.T) {
	resolver := &fakeResolver{responses: [][]net.IPAddr{{{IP: net.ParseIP("10.0.0.2")}}}}
	cache, err := New(t.TempDir(), Options{Resolver: resolver})
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodGet, "https://internal.example/image.png", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.checkRedirect(request, []*http.Request{{}}); err == nil {
		t.Fatal("expected redirect to private address to be rejected")
	}
}

func TestUploadValidationRefreshFallbackAndGarbageCollection(t *testing.T) {
	cache, err := New(t.TempDir(), Options{MaxBytes: 1024, MaxPixels: 4})
	if err != nil {
		t.Fatal(err)
	}
	body := pngBody(t, 1, 1)
	entry, err := cache.StoreUpload(bytes.NewReader(body), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	result, err := cache.Refresh(context.Background(), "http://unsafe.example/image.png", &entry)
	if err != nil || result.Refreshed || result.Entry.ID != entry.ID || result.Warning == "" {
		t.Fatalf("expected previous cache fallback, got %#v, %v", result, err)
	}
	removed, err := cache.CollectGarbage(map[string]bool{})
	if err != nil || len(removed) != 1 || removed[0] != entry.ID {
		t.Fatalf("unexpected garbage collection: %#v, %v", removed, err)
	}
	if _, err := cache.StoreUpload(bytes.NewReader(body), "image/jpeg"); err == nil {
		t.Fatal("expected declared MIME mismatch")
	}
	if _, err := cache.StoreUpload(bytes.NewReader(pngBody(t, 3, 2)), "image/png"); err == nil {
		t.Fatal("expected pixel limit rejection")
	}
	if _, err := cache.StoreUpload(bytes.NewReader(make([]byte, 1025)), "application/octet-stream"); err == nil {
		t.Fatal("expected byte limit rejection")
	}
}

func pngBody(t *testing.T, width, height int) []byte {
	t.Helper()
	value := image.NewRGBA(image.Rect(0, 0, width, height))
	value.Set(0, 0, color.RGBA{R: 255, A: 255})
	var output bytes.Buffer
	if err := png.Encode(&output, value); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}
