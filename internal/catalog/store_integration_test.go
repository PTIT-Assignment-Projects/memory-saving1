package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"kyuc/internal/contracts"
	"kyuc/internal/platform/db"
	"kyuc/internal/platform/ids"
	"kyuc/internal/platform/migrate"
	"kyuc/internal/platform/storage"
)

func testSchema(t *testing.T, prefix string) (string, string) {
	t.Helper()
	base := os.Getenv("KYUC_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("KYUC_TEST_DATABASE_URL is not set; skipping integration test")
	}
	schema := prefix + "_" + strings.ToLower(ids.New("")[:8])
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := migrate.Up(ctx, base, schema, "catalog-test", Migrations(), nil); err != nil {
		t.Fatalf("migrate test schema: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		conn, err := pgxpool.New(cleanupCtx, base)
		if err == nil {
			_, _ = conn.Exec(cleanupCtx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
			conn.Close()
		}
	})
	return base, schema
}

func newTestStore(t *testing.T, base, schema string, providers []storage.ProviderSpec, softCap float64) (*Store, *pgxpool.Pool, *Metrics) {
	t.Helper()
	ctx := context.Background()
	pool, err := db.Open(ctx, base, schema, 3)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	router, err := storage.NewRouter(providers, softCap)
	if err != nil {
		t.Fatalf("router: %v", err)
	}
	reg := newTestRegistry(t)
	metrics := NewMetrics(reg, providers)
	health := db.NewHealth("catalog-test", pool, db.NewMetrics(reg), testLogger())
	store := NewStore(pool, router, metrics, health, testLogger())
	return store, pool, metrics
}

func TestClaimCompleteVerifyAndDayFlow(t *testing.T) {
	base, schema := testSchema(t, "test_catalog")
	providers := []storage.ProviderSpec{
		{Name: "b2", Bucket: "kyuc-originals", QuotaBytes: 10 << 30},
		{Name: "r2", Bucket: "kyuc-originals", QuotaBytes: 10 << 30},
	}
	store, _, _ := newTestStore(t, base, schema, providers, 0.9)
	ctx := context.Background()

	sha := strings.Repeat("ab", 32)
	claim, err := store.ClaimAsset(ctx, contracts.ClaimAssetRequest{
		SHA256: sha, Mime: "image/jpeg", SizeBytes: 21000, OriginalFilename: "a.jpg",
	}, "jpg")
	if err != nil {
		t.Fatalf("ClaimAsset: %v", err)
	}
	if !claim.UploadRequired || claim.Location.Provider != "b2" {
		t.Fatalf("unexpected claim: %+v", claim)
	}
	if !strings.HasPrefix(claim.Location.ObjectKey, "originals/sha256/ab/ab/") {
		t.Fatalf("unexpected key: %s", claim.Location.ObjectKey)
	}

	// Claim lại cùng sha → cùng asset, vẫn cần upload vì còn pending.
	again, err := store.ClaimAsset(ctx, contracts.ClaimAssetRequest{
		SHA256: sha, Mime: "image/jpeg", SizeBytes: 21000,
	}, "jpg")
	if err != nil {
		t.Fatalf("ClaimAsset again: %v", err)
	}
	if again.Asset.ID != claim.Asset.ID || !again.UploadRequired {
		t.Fatalf("dedupe failed: %+v", again)
	}

	// Chưa complete thì không được tạo memory với asset.
	if _, err := store.CreateMemory(ctx, CreateMemoryInput{
		ID: ids.New("mem"), Date: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), Note: "x", AssetIDs: []string{claim.Asset.ID},
	}); !errors.Is(err, ErrAssetNotReady) {
		t.Fatalf("CreateMemory with pending asset: err = %v, want ErrAssetNotReady", err)
	}

	completed, err := store.CompleteAsset(ctx, claim.Asset.ID, 21000)
	if err != nil {
		t.Fatalf("CompleteAsset: %v", err)
	}
	if completed.Asset.Status != "ready" {
		t.Fatalf("status = %q, want ready", completed.Asset.Status)
	}
	// Idempotent: complete lần nữa không tạo thêm outbox event.
	if _, err := store.CompleteAsset(ctx, claim.Asset.ID, 21000); err != nil {
		t.Fatalf("CompleteAsset second: %v", err)
	}

	var delivered []contracts.OutboxEvent
	pending, next, processed, err := store.ProcessOutboxBatch(ctx, 10, func(ctx context.Context, ev contracts.OutboxEvent) error {
		delivered = append(delivered, ev)
		return nil
	})
	if err != nil {
		t.Fatalf("ProcessOutboxBatch: %v", err)
	}
	if processed != 1 || pending != 0 || next != nil {
		t.Fatalf("outbox processed=%d pending=%d next=%v", processed, pending, next)
	}
	if len(delivered) != 1 || delivered[0].Topic != contracts.TopicAssetUploaded {
		t.Fatalf("unexpected outbox events: %+v", delivered)
	}
	var payload contracts.AssetUploadedEvent
	if err := json.Unmarshal(delivered[0].Payload, &payload); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if payload.AssetID != claim.Asset.ID || payload.Provider != "b2" || payload.ObjectKey != claim.Location.ObjectKey {
		t.Fatalf("unexpected payload: %+v", payload)
	}

	// Claim lại sau khi ready → không cần upload.
	existing, err := store.ClaimAsset(ctx, contracts.ClaimAssetRequest{SHA256: sha, Mime: "image/jpeg", SizeBytes: 21000}, "jpg")
	if err != nil || existing.UploadRequired {
		t.Fatalf("claim ready asset: %+v, %v", existing, err)
	}

	takenAt := time.Date(2026, 12, 30, 18, 45, 0, 0, time.FixedZone("ICT", 7*3600))
	lat, lon := 21.02777777777778, 105.83416666666666
	verified, err := store.SetAssetVerification(ctx, claim.Asset.ID, contracts.VerificationRequest{
		SHA256OK: true, TakenAt: &takenAt, Camera: "KyucCam", GPSLat: &lat, GPSLon: &lon, Width: 1200, Height: 800,
	})
	if err != nil {
		t.Fatalf("SetAssetVerification: %v", err)
	}
	if verified.Asset.Status != "verified" || verified.Asset.TakenAt == nil || !verified.Asset.TakenAt.Equal(takenAt) {
		t.Fatalf("unexpected verified asset: %+v", verified.Asset)
	}
	if verified.Asset.GPSLat == nil || verified.Asset.Width == nil || *verified.Asset.Width != 1200 {
		t.Fatalf("missing EXIF fields: %+v", verified.Asset)
	}

	memID := ids.New("mem")
	mem, err := store.CreateMemory(ctx, CreateMemoryInput{
		ID: memID, Date: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), Note: "Chiều cuối năm",
		Place: "Hà Nội", People: []string{"An", "an", "Bình"}, Tags: []string{"Gia đình", "gia đình"}, AssetIDs: []string{claim.Asset.ID},
	})
	if err != nil {
		t.Fatalf("CreateMemory: %v", err)
	}
	if mem.Place == nil || mem.Place.Name != "Hà Nội" {
		t.Fatalf("place = %+v", mem.Place)
	}
	if len(mem.People) != 2 || len(mem.Tags) != 1 {
		t.Fatalf("people=%d tags=%d, want 2 and 1", len(mem.People), len(mem.Tags))
	}
	if len(mem.Assets) != 1 || mem.Assets[0].Status != "verified" || mem.Assets[0].CreatedAt.IsZero() {
		t.Fatalf("assets = %+v", mem.Assets)
	}
	// Retry cùng memory ID phải idempotent.
	if _, err := store.CreateMemory(ctx, CreateMemoryInput{
		ID: memID, Date: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), Note: "Chiều cuối năm",
		Place: "Hà Nội", People: []string{"An", "Bình"}, Tags: []string{"Gia đình"}, AssetIDs: []string{claim.Asset.ID},
	}); err != nil {
		t.Fatalf("CreateMemory retry: %v", err)
	}

	day, err := store.ListDay(ctx, time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("ListDay: %v", err)
	}
	if len(day.Memories) != 1 || day.Memories[0].ID != memID || len(day.Memories[0].Assets) != 1 {
		t.Fatalf("unexpected day: %+v", day)
	}
	if day.Memories[0].Assets[0].Locations[0].Variant != "original" {
		t.Fatalf("missing original location: %+v", day.Memories[0].Assets[0])
	}
}

func TestStorageRouterSpillsToSecondProvider(t *testing.T) {
	base, schema := testSchema(t, "test_catalog")
	providers := []storage.ProviderSpec{
		{Name: "b2", Bucket: "b1", QuotaBytes: 100},
		{Name: "r2", Bucket: "b2", QuotaBytes: 100},
	}
	store, _, _ := newTestStore(t, base, schema, providers, 0.9)
	ctx := context.Background()

	first, err := store.ClaimAsset(ctx, contracts.ClaimAssetRequest{SHA256: strings.Repeat("11", 32), Mime: "image/jpeg", SizeBytes: 95}, "jpg")
	if err != nil || first.Location.Provider != "b2" {
		t.Fatalf("first provider = %q, err=%v; want b2", first.Location.Provider, err)
	}
	second, err := store.ClaimAsset(ctx, contracts.ClaimAssetRequest{SHA256: strings.Repeat("22", 32), Mime: "image/png", SizeBytes: 10}, "png")
	if err != nil || second.Location.Provider != "r2" {
		t.Fatalf("second provider = %q, err=%v; want r2 (b2 at 95%% > 90%% soft cap)", second.Location.Provider, err)
	}
}

func TestSetAssetVerificationFailure(t *testing.T) {
	base, schema := testSchema(t, "test_catalog")
	store, _, _ := newTestStore(t, base, schema, []storage.ProviderSpec{{Name: "b2", Bucket: "b", QuotaBytes: 10 << 30}}, 0.9)
	ctx := context.Background()
	claim, err := store.ClaimAsset(ctx, contracts.ClaimAssetRequest{SHA256: strings.Repeat("cd", 32), Mime: "image/jpeg", SizeBytes: 100}, "jpg")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if _, err := store.CompleteAsset(ctx, claim.Asset.ID, 100); err != nil {
		t.Fatalf("complete: %v", err)
	}
	failed, err := store.SetAssetVerification(ctx, claim.Asset.ID, contracts.VerificationRequest{SHA256OK: false, Error: "sha256 mismatch"})
	if err != nil {
		t.Fatalf("verify failure: %v", err)
	}
	if failed.Asset.Status != "failed" || failed.Asset.VerificationError == nil {
		t.Fatalf("unexpected asset: %+v", failed.Asset)
	}
	// Claim lại asset failed → reset pending để upload lại.
	reclaim, err := store.ClaimAsset(ctx, contracts.ClaimAssetRequest{SHA256: strings.Repeat("cd", 32), Mime: "image/jpeg", SizeBytes: 100}, "jpg")
	if err != nil || !reclaim.UploadRequired || reclaim.Asset.Status != "pending" {
		t.Fatalf("reclaim failed asset: %+v, %v", reclaim, err)
	}
}
