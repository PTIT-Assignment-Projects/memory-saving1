package migrate

import (
	"testing"
	"testing/fstest"
)

func TestLoadValid(t *testing.T) {
	fsys := fstest.MapFS{
		"00001_init.sql": {Data: []byte("-- +goose Up\nCREATE TABLE a (id int);\n-- +goose Down\nDROP TABLE a;\n")},
		"00002_more.sql": {Data: []byte("-- +goose Up\nCREATE TABLE b (id int);\n-- +goose Down\nDROP TABLE b;\n")},
		"README.md":      {Data: []byte("ignored")},
	}
	migs, err := Load(fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(migs) != 2 || migs[0].Version != 1 || migs[1].Version != 2 {
		t.Fatalf("unexpected migrations: %+v", migs)
	}
	if len(migs[0].Checksum) != 64 {
		t.Fatalf("checksum should be sha256 hex, got %q", migs[0].Checksum)
	}
	if migs[0].Checksum == migs[1].Checksum {
		t.Fatal("different files must have different checksums")
	}
}

func TestLoadRejectsBadInputs(t *testing.T) {
	cases := map[string]fstest.MapFS{
		"bad name": {"1_init.sql": {Data: []byte("-- +goose Up\n-- +goose Down\n")}},
		"gap": {
			"00001_init.sql": {Data: []byte("-- +goose Up\n-- +goose Down\n")},
			"00003_gap.sql":  {Data: []byte("-- +goose Up\n-- +goose Down\n")},
		},
		"missing down": {"00001_init.sql": {Data: []byte("-- +goose Up\nSELECT 1;\n")}},
		"missing up":   {"00001_init.sql": {Data: []byte("-- +goose Down\nSELECT 1;\n")}},
		"empty":        {},
	}
	for name, fsys := range cases {
		if _, err := Load(fsys); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
