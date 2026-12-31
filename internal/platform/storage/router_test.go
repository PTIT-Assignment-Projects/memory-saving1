package storage

import (
	"errors"
	"testing"
)

func TestRouterSpillsToSecondProviderAtSoftCap(t *testing.T) {
	r, err := NewRouter([]ProviderSpec{
		{Name: "b2", Bucket: "b1", QuotaBytes: 1000},
		{Name: "r2", Bucket: "b2", QuotaBytes: 1000},
	}, 0.9)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	used := map[string]int64{"b2": 0, "r2": 0}

	spec, err := r.Choose(used, 500)
	if err != nil || spec.Name != "b2" {
		t.Fatalf("first choose = %q, %v; want b2", spec.Name, err)
	}
	used["b2"] += 500

	// 500 + 500 = 1000 > 900 soft cap -> spill to r2 even though b2 has room.
	spec, err = r.Choose(used, 500)
	if err != nil || spec.Name != "r2" {
		t.Fatalf("spill choose = %q, %v; want r2", spec.Name, err)
	}
	used["r2"] += 500

	// Both at 50%: back to b2? b2 would become 1000 > 900, r2 would become 1000 > 900,
	// so soft-cap pass fails; hard-quota pass picks b2 (1000 <= 1000).
	spec, err = r.Choose(used, 500)
	if err != nil || spec.Name != "b2" {
		t.Fatalf("hard quota choose = %q, %v; want b2", spec.Name, err)
	}
	used["b2"] += 500
	// b2 full, r2 can still take 500 exactly.
	spec, err = r.Choose(used, 500)
	if err != nil || spec.Name != "r2" {
		t.Fatalf("second hard quota choose = %q, %v; want r2", spec.Name, err)
	}
	used["r2"] += 500
	if _, err := r.Choose(used, 1); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("expected ErrNoSpace, got %v", err)
	}
}

func TestOriginalKey(t *testing.T) {
	sha := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	got := OriginalKey(sha, "jpg")
	want := "originals/sha256/ab/cd/abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789.jpg"
	if got != want {
		t.Fatalf("OriginalKey = %q, want %q", got, want)
	}
}
