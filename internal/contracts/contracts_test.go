package contracts

import (
	"encoding/json"
	"testing"
	"time"
)

func TestAssetUploadedEventContract(t *testing.T) {
	ev := AssetUploadedEvent{
		AssetID:   "ast_1",
		SHA256:    "abc",
		Mime:      "image/jpeg",
		SizeBytes: 42,
		Provider:  "b2",
		Bucket:    "kyuc",
		ObjectKey: "originals/sha256/ab/cd/abc.jpg",
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}
	for _, key := range []string{"asset_id", "sha256", "mime", "size_bytes", "provider", "bucket", "object_key"} {
		if _, ok := m[key]; !ok {
			t.Fatalf("missing JSON key %q in %s", key, raw)
		}
	}
	var back AssetUploadedEvent
	if err := json.Unmarshal(raw, &back); err != nil || back != ev {
		t.Fatalf("round trip mismatch: %+v, %v", back, err)
	}
}

func TestMemoryContractRoundTrip(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	mem := Memory{
		ID: "mem_1", Date: "2026-12-31", Note: "hello", Place: &Place{ID: "plc_1", Name: "Hà Nội"},
		People:    []Person{{ID: "per_1", Name: "An"}},
		Tags:      []Tag{{ID: "tag_1", Name: "gia đình"}},
		Assets:    []Asset{{ID: "ast_1", SHA256: "x", Mime: "image/jpeg", SizeBytes: 1, Status: "ready", CreatedAt: now, UpdatedAt: now}},
		CreatedAt: now, UpdatedAt: now,
	}
	raw, err := json.Marshal(MemoryResponse{Memory: mem})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back MemoryResponse
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Memory.ID != mem.ID || back.Memory.Place.Name != "Hà Nội" || len(back.Memory.Assets) != 1 {
		t.Fatalf("unexpected round trip: %+v", back)
	}
}
