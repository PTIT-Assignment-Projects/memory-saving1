package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	_ "golang.org/x/image/webp"

	"kyuc/internal/contracts"
	"kyuc/internal/media/db"
	"kyuc/internal/platform/exif"
	"kyuc/internal/platform/httpx"
	"kyuc/internal/platform/storage"
)

const (
	headBufferBytes = 512 << 10
	maxObjectBytes  = 100 << 20
)

type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

func permanent(format string, args ...any) error {
	return &permanentError{err: fmt.Errorf(format, args...)}
}

func isPermanent(err error) bool {
	var pe *permanentError
	return errors.As(err, &pe)
}

// Processor xử lý job verify_asset: tải ảnh gốc từ storage (không qua API pod),
// kiểm tra SHA-256, đọc EXIF/kích thước rồi cập nhật catalog.
type Processor struct {
	providers map[string]storage.Provider
	catalog   *httpx.Client
	loc       *time.Location
	log       *slog.Logger
}

func NewProcessor(providers map[string]storage.Provider, catalog *httpx.Client, loc *time.Location, log *slog.Logger) *Processor {
	return &Processor{providers: providers, catalog: catalog, loc: loc, log: log}
}

func (p *Processor) Process(ctx context.Context, job mediadb.Job) error {
	switch job.Kind {
	case JobKindVerifyAsset:
		return p.verifyAsset(ctx, job.Payload)
	default:
		return permanent("unknown job kind %q", job.Kind)
	}
}

func (p *Processor) verifyAsset(ctx context.Context, rawPayload []byte) error {
	var ev contracts.AssetUploadedEvent
	if err := json.Unmarshal(rawPayload, &ev); err != nil {
		return permanent("decode payload: %v", err)
	}
	provider, ok := p.providers[ev.Provider]
	if !ok {
		return permanent("storage provider %q is not configured in worker", ev.Provider)
	}
	obj, err := provider.Get(ctx, ev.ObjectKey)
	if err != nil {
		return fmt.Errorf("get object from %s: %w", ev.Provider, err)
	}
	defer func() { _ = obj.Close() }()

	head, sum, total, err := readHeadAndHash(obj, headBufferBytes)
	if err != nil {
		return fmt.Errorf("read object: %w", err)
	}
	if total == 0 {
		return permanent("object is empty")
	}
	computed := hex.EncodeToString(sum[:])
	if !strings.EqualFold(computed, ev.SHA256) {
		msg := fmt.Sprintf("sha256 mismatch: expected %s, got %s", ev.SHA256, computed)
		if err := p.patchCatalog(ctx, ev.AssetID, contracts.VerificationRequest{SHA256OK: false, Error: msg}); err != nil {
			return fmt.Errorf("report verification failure: %w", err)
		}
		return permanent("%s", msg)
	}

	md := exif.ParseJPEG(head, p.loc)
	width, height := imageDimensions(head)
	if width == 0 || height == 0 {
		width, height = md.Width, md.Height
	}
	req := contracts.VerificationRequest{
		SHA256OK: true,
		TakenAt:  md.TakenAt,
		Camera:   md.Camera,
		GPSLat:   md.Lat,
		GPSLon:   md.Lon,
		Width:    width,
		Height:   height,
	}
	if err := p.patchCatalog(ctx, ev.AssetID, req); err != nil {
		return fmt.Errorf("update catalog: %w", err)
	}
	p.log.InfoContext(ctx, "asset verified",
		"asset_id", ev.AssetID, "size_bytes", total, "width", width, "height", height,
		"has_taken_at", md.TakenAt != nil, "has_gps", md.Lat != nil && md.Lon != nil,
	)
	return nil
}

func (p *Processor) patchCatalog(ctx context.Context, assetID string, req contracts.VerificationRequest) error {
	return p.catalog.DoJSON(ctx, http.MethodPatch, "/internal/assets/"+url.PathEscape(assetID)+"/verification", req, nil)
}

// readHeadAndHash đọc toàn bộ object một lần: giữ tối đa headLimit byte đầu để đọc EXIF,
// đồng thời băm SHA-256 toàn bộ luồng. RAM tối đa ~headLimit + buffer 32 KiB.
func readHeadAndHash(r io.Reader, headLimit int) (head []byte, sum [sha256.Size]byte, total int64, err error) {
	h := sha256.New()
	head = make([]byte, 0, headLimit)
	buf := make([]byte, 32<<10)
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > maxObjectBytes {
				return nil, sum, 0, permanent("object exceeds %d bytes", maxObjectBytes)
			}
			_, _ = h.Write(buf[:n])
			if len(head) < headLimit {
				take := headLimit - len(head)
				if take > n {
					take = n
				}
				head = append(head, buf[:take]...)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, sum, 0, rerr
		}
	}
	copy(sum[:], h.Sum(nil))
	return head, sum, total, nil
}

func imageDimensions(data []byte) (int, int) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0
	}
	if cfg.Width < 0 || cfg.Height < 0 || cfg.Width > 100000 || cfg.Height > 100000 {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}
