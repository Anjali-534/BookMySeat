package brand

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The embedded copy must match packages/brand/brand.json. Skipped when the
// API is built outside the monorepo (e.g. on Railway with only services/api).
func TestBrandInSync(t *testing.T) {
	src := filepath.Join("..", "..", "..", "..", "packages", "brand", "brand.json")
	want, err := os.ReadFile(src)
	if os.IsNotExist(err) {
		t.Skip("packages/brand not present (standalone build)")
	}
	if err != nil {
		t.Fatal(err)
	}
	norm := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }
	if !bytes.Equal(norm(want), norm(raw)) {
		t.Fatal("internal/brand/brand.json is out of date: run scripts/gen.ps1")
	}
}

func TestPrefixDefault(t *testing.T) {
	if Get().BookingCodePrefix != "BKS" {
		t.Fatalf("expected default prefix BKS, got %q", Get().BookingCodePrefix)
	}
}
