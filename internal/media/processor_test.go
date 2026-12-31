package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"kyuc/internal/contracts"
	"kyuc/internal/media/db"
	"kyuc/internal/platform/httpx"
	"kyuc/internal/platform/storage"
)

type fakeProvider struct {
	name    string
	bucket  string
	objects map[string][]byte
}

func (p *fakeProvider) Name() string   { return p.name }
func (p *fakeProvider) Bucket() string { return p.bucket }
func (p *fakeProvider) Origin() string { return "https://storage.test" }
func (p *fakeProvider) PresignPut(context.Context, string, string, time.Duration) (string, error) {
	return "", nil
}
func (p *fakeProvider) PresignGet(context.Context, string, time.Duration) (string, error) {
	return "", nil
}
func (p *fakeProvider) Head(_ context.Context, key string) (storage.ObjectInfo, error) {
	b, ok := p.objects[key]
	if !ok {
		return storage.ObjectInfo{}, errors.New("not found")
	}
	return storage.ObjectInfo{Size: int64(len(b))}, nil
}
func (p *fakeProvider) Get(_ context.Context, key string) (io.ReadCloser, error) {
	b, ok := p.objects[key]
	if !ok {
		return nil, errors.New("not found")
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
func (p *fakeProvider) Put(context.Context, string, io.Reader, int64, string) error { return nil }
func (p *fakeProvider) Delete(context.Context, string) error                        { return nil }

func makeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 30), uint8(y * 40), 120, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func TestProcessorVerifyAssetSuccess(t *testing.T) {
	data := makeJPEG(t, 8, 6)
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])

	var (
		mu       sync.Mutex
		gotPath  string
		gotToken string
		gotReq   contracts.VerificationRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		gotPath = r.URL.Path
		gotToken = r.Header.Get("X-Internal-Token")
		if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
			t.Errorf("decode verification request: %v", err)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
	defer srv.Close()

	provider := &fakeProvider{name: "b2", bucket: "b", objects: map[string][]byte{"originals/x.jpg": data}}
	client := httpx.NewClient("catalog", srv.URL, "secret-token", 2*time.Second, 0, nil)
	proc := NewProcessor(map[string]storage.Provider{"b2": provider}, client, time.UTC, slog.New(slog.NewTextHandler(io.Discard, nil)))

	payload, _ := json.Marshal(contracts.AssetUploadedEvent{
		AssetID: "ast_1234567890abcdef", SHA256: sha, Mime: "image/jpeg", SizeBytes: int64(len(data)),
		Provider: "b2", Bucket: "b", ObjectKey: "originals/x.jpg",
	})
	if err := proc.Process(context.Background(), mediadb.Job{Kind: JobKindVerifyAsset, Payload: payload}); err != nil {
		t.Fatalf("Process: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/internal/assets/ast_1234567890abcdef/verification" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotToken != "secret-token" {
		t.Fatalf("internal token = %q", gotToken)
	}
	if !gotReq.SHA256OK || gotReq.Width != 8 || gotReq.Height != 6 {
		t.Fatalf("unexpected verification: %+v", gotReq)
	}
}

func TestProcessorDetectsChecksumMismatch(t *testing.T) {
	data := makeJPEG(t, 4, 4)
	var got contracts.VerificationRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode: %v", err)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
	defer srv.Close()

	provider := &fakeProvider{name: "b2", bucket: "b", objects: map[string][]byte{"k": data}}
	client := httpx.NewClient("catalog", srv.URL, "tok", 2*time.Second, 0, nil)
	proc := NewProcessor(map[string]storage.Provider{"b2": provider}, client, time.UTC, slog.New(slog.NewTextHandler(io.Discard, nil)))

	payload, _ := json.Marshal(contracts.AssetUploadedEvent{
		AssetID: "ast_1234567890abcdef", SHA256: strings.Repeat("0", 64), Mime: "image/jpeg",
		SizeBytes: int64(len(data)), Provider: "b2", Bucket: "b", ObjectKey: "k",
	})
	err := proc.Process(context.Background(), mediadb.Job{Kind: JobKindVerifyAsset, Payload: payload})
	if err == nil || !isPermanent(err) {
		t.Fatalf("err = %v, want permanent error", err)
	}
	if got.SHA256OK || !strings.Contains(got.Error, "sha256 mismatch") {
		t.Fatalf("expected failure report to catalog, got %+v", got)
	}
}

func TestProcessorPermanentErrors(t *testing.T) {
	proc := NewProcessor(map[string]storage.Provider{}, httpx.NewClient("catalog", "http://127.0.0.1:1", "t", time.Second, 0, nil), time.UTC, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := proc.Process(context.Background(), mediadb.Job{Kind: "nope"}); !isPermanent(err) {
		t.Fatalf("unknown kind: err = %v, want permanent", err)
	}
	payload, _ := json.Marshal(contracts.AssetUploadedEvent{AssetID: "a", SHA256: "x", Provider: "r2", ObjectKey: "k"})
	if err := proc.Process(context.Background(), mediadb.Job{Kind: JobKindVerifyAsset, Payload: payload}); !isPermanent(err) {
		t.Fatalf("missing provider: err = %v, want permanent", err)
	}
	if err := proc.Process(context.Background(), mediadb.Job{Kind: JobKindVerifyAsset, Payload: []byte("{")}); !isPermanent(err) {
		t.Fatalf("bad payload: err = %v, want permanent", err)
	}
}

func TestReadHeadAndHash(t *testing.T) {
	data := bytes.Repeat([]byte("kyuc-memory-"), 100)
	want := sha256.Sum256(data)
	head, sum, total, err := readHeadAndHash(bytes.NewReader(data), 64)
	if err != nil {
		t.Fatalf("readHeadAndHash: %v", err)
	}
	if total != int64(len(data)) || sum != want {
		t.Fatalf("total=%d hash match=%v", total, sum == want)
	}
	if len(head) != 64 || !bytes.Equal(head, data[:64]) {
		t.Fatalf("head len=%d", len(head))
	}
	if _, _, _, err := readHeadAndHash(bytes.NewReader(data), 1<<20); err != nil {
		t.Fatalf("small input: %v", err)
	}
}

func TestJobBackoff(t *testing.T) {
	want := []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second, 160 * time.Second, 320 * time.Second, 600 * time.Second, 600 * time.Second}
	for i, w := range want {
		if got := jobBackoff(i + 1); got != w {
			t.Errorf("jobBackoff(%d) = %v, want %v", i+1, got, w)
		}
	}
}
