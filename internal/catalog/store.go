package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"kyuc/internal/catalog/db"
	"kyuc/internal/contracts"
	"kyuc/internal/platform/db"
	"kyuc/internal/platform/ids"
	"kyuc/internal/platform/storage"
)

var (
	ErrNotFound      = errors.New("catalog: not found")
	ErrAssetNotFound = errors.New("catalog: asset not found")
	ErrAssetNotReady = errors.New("catalog: asset not ready")
	ErrMimeConflict  = errors.New("catalog: sha256 already registered with a different mime type")
)

type Store struct {
	pool     *pgxpool.Pool
	q        *catalogdb.Queries
	router   *storage.Router
	metrics  *Metrics
	health   *db.Health
	log      *slog.Logger
	onOutbox func()
}

func NewStore(pool *pgxpool.Pool, router *storage.Router, metrics *Metrics, health *db.Health, log *slog.Logger) *Store {
	return &Store{
		pool:    pool,
		q:       catalogdb.New(pool),
		router:  router,
		metrics: metrics,
		health:  health,
		log:     log,
	}
}

func (s *Store) SetOutboxNotifier(fn func()) { s.onOutbox = fn }

func (s *Store) Observe(err error) {
	if s.health != nil {
		s.health.Observe(err)
	}
}

func (s *Store) RefreshStorageUsage(ctx context.Context) {
	rows, err := s.q.StorageUsageByProvider(ctx)
	if err != nil {
		s.Observe(err)
		s.log.Warn("refresh storage usage failed", "error", err.Error())
		return
	}
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.Provider] = true
		s.metrics.StorageUsed.WithLabelValues(row.Provider).Set(float64(row.UsedBytes))
	}
	for _, spec := range s.router.Specs() {
		if !seen[spec.Name] {
			s.metrics.StorageUsed.WithLabelValues(spec.Name).Set(0)
		}
	}
}

// ClaimAsset đăng ký asset theo sha256 (dedupe) và chọn provider theo Storage Router.
func (s *Store) ClaimAsset(ctx context.Context, in contracts.ClaimAssetRequest, ext string) (contracts.ClaimAssetResponse, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		resp, err := s.claimAssetOnce(ctx, in, ext)
		if err == nil {
			return resp, nil
		}
		if isUniqueViolation(err) {
			lastErr = err
			continue
		}
		s.Observe(err)
		return contracts.ClaimAssetResponse{}, err
	}
	return contracts.ClaimAssetResponse{}, fmt.Errorf("claim asset contention: %w", lastErr)
}

func (s *Store) claimAssetOnce(ctx context.Context, in contracts.ClaimAssetRequest, ext string) (contracts.ClaimAssetResponse, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return contracts.ClaimAssetResponse{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)

	asset, err := q.GetAssetBySHA256(ctx, in.SHA256)
	switch {
	case err == nil:
		if asset.Mime != in.Mime {
			return contracts.ClaimAssetResponse{}, ErrMimeConflict
		}
		locs, err := q.GetAssetLocations(ctx, asset.ID)
		if err != nil {
			return contracts.ClaimAssetResponse{}, err
		}
		orig := findVariant(locs, "original")
		if orig == nil {
			return contracts.ClaimAssetResponse{}, fmt.Errorf("asset %s has no original location", asset.ID)
		}
		uploadRequired := true
		switch asset.Status {
		case "ready", "verified":
			uploadRequired = false
		case "failed":
			asset, err = q.ResetAssetPending(ctx, catalogdb.ResetAssetPendingParams{
				ID: asset.ID, SizeBytes: in.SizeBytes, OriginalFilename: in.OriginalFilename,
			})
			if err != nil {
				return contracts.ClaimAssetResponse{}, err
			}
			if err := q.UpdateLocationSize(ctx, catalogdb.UpdateLocationSizeParams{
				AssetID: asset.ID, Variant: "original", SizeBytes: in.SizeBytes,
			}); err != nil {
				return contracts.ClaimAssetResponse{}, err
			}
			orig.SizeBytes = in.SizeBytes
		}
		if err := tx.Commit(ctx); err != nil {
			return contracts.ClaimAssetResponse{}, err
		}
		return contracts.ClaimAssetResponse{
			Asset:          toContractAsset(asset, locs, false),
			Location:       toContractLocation(*orig),
			UploadRequired: uploadRequired,
		}, nil

	case errors.Is(err, pgx.ErrNoRows):
		usageRows, err := q.StorageUsageByProvider(ctx)
		if err != nil {
			return contracts.ClaimAssetResponse{}, err
		}
		usage := make(map[string]int64, len(usageRows))
		for _, row := range usageRows {
			usage[row.Provider] = row.UsedBytes
		}
		spec, err := s.router.Choose(usage, in.SizeBytes)
		if err != nil {
			return contracts.ClaimAssetResponse{}, err
		}
		key := storage.OriginalKey(in.SHA256, ext)
		asset, err = q.InsertAsset(ctx, catalogdb.InsertAssetParams{
			ID:               ids.New("ast"),
			Sha256:           in.SHA256,
			Mime:             in.Mime,
			Ext:              ext,
			SizeBytes:        in.SizeBytes,
			OriginalFilename: in.OriginalFilename,
		})
		if err != nil {
			return contracts.ClaimAssetResponse{}, err
		}
		loc, err := q.UpsertAssetLocation(ctx, catalogdb.UpsertAssetLocationParams{
			AssetID: asset.ID, Provider: spec.Name, Bucket: spec.Bucket, ObjectKey: key, Variant: "original", SizeBytes: in.SizeBytes,
		})
		if err != nil {
			return contracts.ClaimAssetResponse{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return contracts.ClaimAssetResponse{}, err
		}
		s.RefreshStorageUsage(ctx)
		return contracts.ClaimAssetResponse{
			Asset:          toContractAsset(asset, []catalogdb.AssetLocation{loc}, false),
			Location:       toContractLocation(loc),
			UploadRequired: true,
		}, nil

	default:
		return contracts.ClaimAssetResponse{}, err
	}
}

func (s *Store) GetAsset(ctx context.Context, id string) (contracts.AssetResponse, error) {
	asset, err := s.q.GetAssetByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return contracts.AssetResponse{}, ErrNotFound
	}
	if err != nil {
		return contracts.AssetResponse{}, err
	}
	locs, err := s.q.GetAssetLocations(ctx, id)
	if err != nil {
		return contracts.AssetResponse{}, err
	}
	return contracts.AssetResponse{Asset: toContractAsset(asset, locs, true)}, nil
}

// CompleteAsset xác nhận object đã có trên storage, phát outbox event asset.uploaded trong cùng tx.
func (s *Store) CompleteAsset(ctx context.Context, id string, actualSize int64) (contracts.AssetResponse, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return contracts.AssetResponse{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)

	asset, err := q.GetAssetForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return contracts.AssetResponse{}, ErrNotFound
	}
	if err != nil {
		return contracts.AssetResponse{}, err
	}
	locs, err := q.GetAssetLocations(ctx, id)
	if err != nil {
		return contracts.AssetResponse{}, err
	}
	orig := findVariant(locs, "original")
	if orig == nil {
		return contracts.AssetResponse{}, fmt.Errorf("asset %s has no original location", id)
	}
	already := asset.Status == "ready" || asset.Status == "verified"
	emit := false
	if !already {
		asset, err = q.MarkAssetReady(ctx, catalogdb.MarkAssetReadyParams{ID: id, SizeBytes: actualSize})
		if err != nil {
			return contracts.AssetResponse{}, err
		}
		if err := q.UpdateLocationSize(ctx, catalogdb.UpdateLocationSizeParams{AssetID: id, Variant: "original", SizeBytes: actualSize}); err != nil {
			return contracts.AssetResponse{}, err
		}
		orig.SizeBytes = actualSize
		payload, err := json.Marshal(contracts.AssetUploadedEvent{
			AssetID: asset.ID, SHA256: asset.Sha256, Mime: asset.Mime, SizeBytes: actualSize,
			Provider: orig.Provider, Bucket: orig.Bucket, ObjectKey: orig.ObjectKey,
		})
		if err != nil {
			return contracts.AssetResponse{}, err
		}
		if err := q.InsertOutboxEvent(ctx, catalogdb.InsertOutboxEventParams{
			ID: ids.New("evt"), Topic: contracts.TopicAssetUploaded, AggregateID: asset.ID, Payload: payload,
		}); err != nil {
			return contracts.AssetResponse{}, err
		}
		emit = true
	}
	if err := tx.Commit(ctx); err != nil {
		return contracts.AssetResponse{}, err
	}
	if emit {
		s.metrics.AssetCompletions.Inc()
		s.RefreshStorageUsage(ctx)
		if s.onOutbox != nil {
			s.onOutbox()
		}
	}
	return contracts.AssetResponse{Asset: toContractAsset(asset, locs, true)}, nil
}

func (s *Store) SetAssetVerification(ctx context.Context, id string, in contracts.VerificationRequest) (contracts.AssetResponse, error) {
	var (
		asset catalogdb.Asset
		err   error
	)
	if !in.SHA256OK {
		msg := in.Error
		if msg == "" {
			msg = "sha256 mismatch"
		}
		asset, err = s.q.SetAssetFailed(ctx, catalogdb.SetAssetFailedParams{
			ID: id, VerificationError: pgtype.Text{String: truncate(msg, 500), Valid: true},
		})
	} else {
		var takenAt pgtype.Timestamptz
		if in.TakenAt != nil {
			takenAt = pgtype.Timestamptz{Time: *in.TakenAt, Valid: true}
		}
		asset, err = s.q.SetAssetVerified(ctx, catalogdb.SetAssetVerifiedParams{
			ID: id, Column2: takenAt, Column3: in.Camera, Column4: int32(in.Width), Column5: int32(in.Height),
		})
		if err == nil && in.GPSLat != nil && in.GPSLon != nil {
			if gpsErr := s.q.SetAssetGPS(ctx, catalogdb.SetAssetGPSParams{
				ID: id, GpsLat: pgtype.Float8{Float64: *in.GPSLat, Valid: true}, GpsLon: pgtype.Float8{Float64: *in.GPSLon, Valid: true},
			}); gpsErr != nil {
				return contracts.AssetResponse{}, gpsErr
			}
			asset, err = s.q.GetAssetByID(ctx, id)
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return contracts.AssetResponse{}, ErrNotFound
	}
	if err != nil {
		return contracts.AssetResponse{}, err
	}
	locs, err := s.q.GetAssetLocations(ctx, id)
	if err != nil {
		return contracts.AssetResponse{}, err
	}
	return contracts.AssetResponse{Asset: toContractAsset(asset, locs, true)}, nil
}

type CreateMemoryInput struct {
	ID       string
	Date     time.Time
	Note     string
	Place    string
	People   []string
	Tags     []string
	AssetIDs []string
}

func (s *Store) CreateMemory(ctx context.Context, in CreateMemoryInput) (contracts.Memory, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return contracts.Memory{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)

	seen := map[string]bool{}
	assetIDs := make([]string, 0, len(in.AssetIDs))
	for _, aid := range in.AssetIDs {
		if aid == "" || seen[aid] {
			continue
		}
		seen[aid] = true
		asset, err := q.GetAssetByID(ctx, aid)
		if errors.Is(err, pgx.ErrNoRows) {
			return contracts.Memory{}, ErrAssetNotFound
		}
		if err != nil {
			return contracts.Memory{}, err
		}
		if asset.Status != "ready" && asset.Status != "verified" {
			return contracts.Memory{}, ErrAssetNotReady
		}
		assetIDs = append(assetIDs, aid)
	}

	var placeID pgtype.Text
	if name := strings.TrimSpace(in.Place); name != "" {
		p, err := q.UpsertPlace(ctx, catalogdb.UpsertPlaceParams{ID: ids.New("plc"), Name: truncate(name, 160)})
		if err != nil {
			return contracts.Memory{}, err
		}
		placeID = pgtype.Text{String: p.ID, Valid: true}
	}

	mem, err := q.InsertMemory(ctx, catalogdb.InsertMemoryParams{
		ID: in.ID, Date: pgtype.Date{Time: in.Date, Valid: true}, Note: in.Note, PlaceID: placeID,
	})
	if err != nil {
		return contracts.Memory{}, err
	}
	for i, aid := range assetIDs {
		if err := q.InsertMemoryAsset(ctx, catalogdb.InsertMemoryAssetParams{
			MemoryID: mem.ID, AssetID: aid, Position: int32(i),
		}); err != nil {
			return contracts.Memory{}, err
		}
	}
	for _, name := range cleanNames(in.People) {
		p, err := q.UpsertPerson(ctx, catalogdb.UpsertPersonParams{ID: ids.New("per"), Name: truncate(name, 120)})
		if err != nil {
			return contracts.Memory{}, err
		}
		if err := q.InsertMemoryPerson(ctx, catalogdb.InsertMemoryPersonParams{MemoryID: mem.ID, PersonID: p.ID}); err != nil {
			return contracts.Memory{}, err
		}
	}
	for _, name := range cleanNames(in.Tags) {
		t, err := q.UpsertTag(ctx, catalogdb.UpsertTagParams{ID: ids.New("tag"), Name: truncate(name, 60)})
		if err != nil {
			return contracts.Memory{}, err
		}
		if err := q.InsertMemoryTag(ctx, catalogdb.InsertMemoryTagParams{MemoryID: mem.ID, TagID: t.ID}); err != nil {
			return contracts.Memory{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return contracts.Memory{}, err
	}
	return s.GetMemory(ctx, mem.ID)
}

func (s *Store) GetMemory(ctx context.Context, id string) (contracts.Memory, error) {
	mem, err := s.q.GetMemoryByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return contracts.Memory{}, ErrNotFound
	}
	if err != nil {
		return contracts.Memory{}, err
	}
	out := contracts.Memory{
		ID:        mem.ID,
		Date:      mem.Date.Time.Format("2006-01-02"),
		Note:      mem.Note,
		People:    []contracts.Person{},
		Tags:      []contracts.Tag{},
		Assets:    []contracts.Asset{},
		CreatedAt: mem.CreatedAt.Time.UTC(),
		UpdatedAt: mem.UpdatedAt.Time.UTC(),
	}
	if mem.PlaceID.Valid {
		p, err := s.q.GetPlaceByID(ctx, mem.PlaceID.String)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return contracts.Memory{}, err
		}
		if err == nil {
			out.Place = &contracts.Place{ID: p.ID, Name: p.Name}
		}
	}
	if err := s.fillMemoryChildren(ctx, &out); err != nil {
		return contracts.Memory{}, err
	}
	return out, nil
}

func (s *Store) ListDay(ctx context.Context, date time.Time) (contracts.DayResponse, error) {
	rows, err := s.q.ListMemoriesByDate(ctx, pgtype.Date{Time: date, Valid: true})
	if err != nil {
		return contracts.DayResponse{}, err
	}
	out := contracts.DayResponse{Date: date.Format("2006-01-02"), Memories: make([]contracts.Memory, 0, len(rows))}
	for _, row := range rows {
		mem := contracts.Memory{
			ID:        row.ID,
			Date:      row.Date.Time.Format("2006-01-02"),
			Note:      row.Note,
			People:    []contracts.Person{},
			Tags:      []contracts.Tag{},
			Assets:    []contracts.Asset{},
			CreatedAt: row.CreatedAt.Time.UTC(),
			UpdatedAt: row.UpdatedAt.Time.UTC(),
		}
		if row.PlaceID.Valid {
			mem.Place = &contracts.Place{ID: row.PlaceID.String, Name: row.PlaceName.String}
		}
		if err := s.fillMemoryChildren(ctx, &mem); err != nil {
			return contracts.DayResponse{}, err
		}
		out.Memories = append(out.Memories, mem)
	}
	return out, nil
}

func (s *Store) fillMemoryChildren(ctx context.Context, mem *contracts.Memory) error {
	assetRows, err := s.q.ListMemoryAssetRows(ctx, mem.ID)
	if err != nil {
		return err
	}
	mem.Assets = groupAssetRows(assetRows)
	peopleRows, err := s.q.ListMemoryPeople(ctx, mem.ID)
	if err != nil {
		return err
	}
	for _, p := range peopleRows {
		mem.People = append(mem.People, contracts.Person{ID: p.ID, Name: p.Name})
	}
	tagRows, err := s.q.ListMemoryTags(ctx, mem.ID)
	if err != nil {
		return err
	}
	for _, t := range tagRows {
		mem.Tags = append(mem.Tags, contracts.Tag{ID: t.ID, Name: t.Name})
	}
	return nil
}

// ProcessOutboxBatch claim một batch event trong transaction, gọi deliver cho từng event,
// đánh dấu published/failed. Trả về số pending, thời điểm thử lại kế tiếp (nếu còn) và số event xử lý.
func (s *Store) ProcessOutboxBatch(ctx context.Context, limit int, deliver func(context.Context, contracts.OutboxEvent) error) (int64, *time.Time, int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, nil, 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)

	rows, err := q.ClaimOutboxBatch(ctx, int32(limit))
	if err != nil {
		return 0, nil, 0, err
	}
	now := time.Now()
	for _, ev := range rows {
		ce := contracts.OutboxEvent{
			ID: ev.ID, Topic: ev.Topic, AggregateID: ev.AggregateID, Payload: ev.Payload, CreatedAt: ev.CreatedAt.Time.UTC(),
		}
		if derr := deliver(ctx, ce); derr != nil {
			attempts := ev.Attempts + 1
			next := now.Add(outboxBackoff(int(attempts)))
			if err := q.MarkOutboxFailed(ctx, catalogdb.MarkOutboxFailedParams{
				ID:            ev.ID,
				NextAttemptAt: pgtype.Timestamptz{Time: next, Valid: true},
				LastError:     pgtype.Text{String: truncate(derr.Error(), 500), Valid: true},
			}); err != nil {
				return 0, nil, 0, err
			}
			s.metrics.OutboxDeliveries.WithLabelValues("error").Inc()
		} else {
			if err := q.MarkOutboxPublished(ctx, ev.ID); err != nil {
				return 0, nil, 0, err
			}
			s.metrics.OutboxDeliveries.WithLabelValues("ok").Inc()
		}
	}
	pending, err := q.CountPendingOutbox(ctx)
	if err != nil {
		return 0, nil, 0, err
	}
	nextRow, err := q.NextOutboxAttemptAt(ctx)
	if err != nil {
		return 0, nil, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, nil, 0, err
	}
	s.metrics.OutboxPending.Set(float64(pending))
	var next *time.Time
	if nextRow.Valid {
		t := nextRow.Time
		next = &t
	}
	return pending, next, len(rows), nil
}

func outboxBackoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := 5 * time.Second
	for i := 1; i < attempts; i++ {
		d *= 2
		if d >= 5*time.Minute {
			return 5 * time.Minute
		}
	}
	return d
}

func findVariant(locs []catalogdb.AssetLocation, variant string) *catalogdb.AssetLocation {
	for i := range locs {
		if locs[i].Variant == variant {
			return &locs[i]
		}
	}
	return nil
}

func cleanNames(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
	}
	return out
}

func toContractLocation(l catalogdb.AssetLocation) contracts.Location {
	return contracts.Location{
		Provider: l.Provider, Bucket: l.Bucket, ObjectKey: l.ObjectKey, Variant: l.Variant, SizeBytes: l.SizeBytes,
	}
}

func toContractAsset(a catalogdb.Asset, locs []catalogdb.AssetLocation, includeLocations bool) contracts.Asset {
	out := contracts.Asset{
		ID:               a.ID,
		SHA256:           strings.TrimSpace(a.Sha256),
		Mime:             a.Mime,
		Ext:              a.Ext,
		SizeBytes:        a.SizeBytes,
		OriginalFilename: a.OriginalFilename,
		Status:           a.Status,
		CreatedAt:        a.CreatedAt.Time.UTC(),
		UpdatedAt:        a.UpdatedAt.Time.UTC(),
	}
	if a.TakenAt.Valid {
		t := a.TakenAt.Time
		out.TakenAt = &t
	}
	if a.Camera.Valid {
		v := a.Camera.String
		out.Camera = &v
	}
	if a.GpsLat.Valid {
		v := a.GpsLat.Float64
		out.GPSLat = &v
	}
	if a.GpsLon.Valid {
		v := a.GpsLon.Float64
		out.GPSLon = &v
	}
	if a.Width.Valid {
		v := int(a.Width.Int32)
		out.Width = &v
	}
	if a.Height.Valid {
		v := int(a.Height.Int32)
		out.Height = &v
	}
	if a.VerificationError.Valid {
		v := a.VerificationError.String
		out.VerificationError = &v
	}
	if a.VerifiedAt.Valid {
		t := a.VerifiedAt.Time
		out.VerifiedAt = &t
	}
	if includeLocations {
		out.Locations = make([]contracts.Location, 0, len(locs))
		for _, l := range locs {
			out.Locations = append(out.Locations, toContractLocation(l))
		}
	}
	return out
}

func groupAssetRows(rows []catalogdb.ListMemoryAssetRowsRow) []contracts.Asset {
	out := make([]contracts.Asset, 0)
	index := map[string]int{}
	for _, row := range rows {
		idx, ok := index[row.AssetID]
		if !ok {
			a := contracts.Asset{
				ID:        row.AssetID,
				SHA256:    strings.TrimSpace(row.Sha256),
				Mime:      row.Mime,
				SizeBytes: row.SizeBytes,
				Status:    row.Status,
				CreatedAt: row.CreatedAt.Time.UTC(),
				UpdatedAt: row.UpdatedAt.Time.UTC(),
				Locations: []contracts.Location{},
			}
			if row.TakenAt.Valid {
				t := row.TakenAt.Time
				a.TakenAt = &t
			}
			if row.Camera.Valid {
				v := row.Camera.String
				a.Camera = &v
			}
			if row.GpsLat.Valid {
				v := row.GpsLat.Float64
				a.GPSLat = &v
			}
			if row.GpsLon.Valid {
				v := row.GpsLon.Float64
				a.GPSLon = &v
			}
			if row.Width.Valid {
				v := int(row.Width.Int32)
				a.Width = &v
			}
			if row.Height.Valid {
				v := int(row.Height.Int32)
				a.Height = &v
			}
			idx = len(out)
			index[row.AssetID] = idx
			out = append(out, a)
		}
		out[idx].Locations = append(out[idx].Locations, contracts.Location{
			Provider: row.Provider, Bucket: row.Bucket, ObjectKey: row.ObjectKey, Variant: row.Variant, SizeBytes: row.VariantSizeBytes,
		})
	}
	return out
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
