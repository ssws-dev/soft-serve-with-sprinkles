package web

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidAssetSegment(t *testing.T) {
	good := []string{
		"v1.2.3",
		"2026.07",
		"soft-serve_0.11.6_linux_amd64.tar.gz",
		"a",
		"release+build.7",
		"v" + strings.Repeat("1", 254),
	}
	for _, s := range good {
		if !validAssetSegment(s) {
			t.Errorf("validAssetSegment(%q) = false, want true", s)
		}
	}
	bad := []string{
		"",
		"..",
		".",
		".hidden",
		"../etc",
		"a/b",
		`a\b`,
		"a b",
		"-flag",
		"_x",
		"v1/../../etc/passwd", // decoded ..%2f form
		"v" + strings.Repeat("1", 255),
	}
	for _, s := range bad {
		if validAssetSegment(s) {
			t.Errorf("validAssetSegment(%q) = true, want false", s)
		}
	}
}

func TestSaveListAssetsRoundtrip(t *testing.T) {
	dataPath := t.TempDir()
	content := []byte("release binary bytes\x00\x01\x02")

	size, err := saveAsset(dataPath, "owner/repo", "v1.0.0", "app.tar.gz",
		bytes.NewReader(content), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if size != int64(len(content)) {
		t.Errorf("size = %d, want %d", size, len(content))
	}

	// nested repo names map to nested directories
	stored := filepath.Join(dataPath, "releases", "owner", "repo.git", "v1.0.0", "app.tar.gz")
	got, err := os.ReadFile(stored)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Error("stored bytes differ from uploaded bytes")
	}

	assets := listAssets(dataPath, "owner/repo", "v1.0.0")
	if len(assets) != 1 || assets[0].Name != "app.tar.gz" || assets[0].Size != int64(len(content)) {
		t.Errorf("listAssets = %+v", assets)
	}

	// re-upload replaces
	if _, err := saveAsset(dataPath, "owner/repo", "v1.0.0", "app.tar.gz",
		strings.NewReader("v2"), 1<<20); err != nil {
		t.Fatal(err)
	}
	assets = listAssets(dataPath, "owner/repo", "v1.0.0")
	if len(assets) != 1 || assets[0].Size != 2 {
		t.Errorf("after overwrite: %+v", assets)
	}

	// unknown tag and repo are empty, not errors
	if got := listAssets(dataPath, "owner/repo", "v9.9.9"); len(got) != 0 {
		t.Errorf("missing tag: %+v", got)
	}
	if got := listAssets(dataPath, "no/such", "v1.0.0"); len(got) != 0 {
		t.Errorf("missing repo: %+v", got)
	}
}

func TestSaveAssetCap(t *testing.T) {
	dataPath := t.TempDir()
	_, err := saveAsset(dataPath, "r", "v1", "big.bin",
		bytes.NewReader(make([]byte, 100)), 99)
	if !errors.Is(err, errAssetTooLarge) {
		t.Fatalf("err = %v, want errAssetTooLarge", err)
	}
	// nothing left behind — no asset, no temp residue
	entries, err := os.ReadDir(filepath.Join(dataPath, "releases", "r.git", "v1"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("residue after over-cap upload: %v", entries)
	}

	// exactly at cap is fine
	if _, err := saveAsset(dataPath, "r", "v1", "fits.bin",
		bytes.NewReader(make([]byte, 99)), 99); err != nil {
		t.Fatal(err)
	}
}

func TestListAssetsSkipsTempAndOddEntries(t *testing.T) {
	dataPath := t.TempDir()
	dir := filepath.Join(dataPath, "releases", "r.git", "v1")
	if err := os.MkdirAll(filepath.Join(dir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".tmp-12345", "good.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	assets := listAssets(dataPath, "r", "v1")
	if len(assets) != 1 || assets[0].Name != "good.txt" {
		t.Errorf("listAssets = %+v, want only good.txt", assets)
	}
}
