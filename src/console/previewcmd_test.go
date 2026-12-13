package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The shipped list parses whole: every line a known model, a plain name and nine fields.
func TestPreviewCatalogShipped(t *testing.T) {
	if os.Getenv("HALOS_TEST_NO_REPO") == "1" {
		t.Skip("no repository here (the image build)")
	}
	r := &osRun{}
	r.feat.previewCatalog = "../../files/usr/share/halogen/preview-catalog"
	got := r.previewCatalog()
	if len(got) != 7 {
		t.Fatalf("read %d previews, want 7: %+v", len(got), got)
	}
	if e, ok := r.previewEntry("flint-int4"); !ok || e.Model != "flint" || len(e.Rev) != 40 {
		t.Fatalf("flint-int4: %+v %v", e, ok)
	}
	if _, ok := r.previewEntry("../x"); ok {
		t.Fatal("a path read as a listed preview")
	}
}

// Odd lines are skipped: a path as a name, an unknown model, the wrong field count.
func TestPreviewCatalogOdd(t *testing.T) {
	p := filepath.Join(t.TempDir(), "catalog")
	os.WriteFile(p, []byte("# c\n../x\tinkling\ta\tb/c\td\te\tf\t1\tz\nok\tother\ta\tb/c\td\te\tf\t1\tz\nshort\tflint\nfine\tflint\ta\tb/c\td\te\tf\t1\tz\n"), 0o644)
	r := &osRun{}
	r.feat.previewCatalog = p
	got := r.previewCatalog()
	if len(got) != 1 || got[0].Name != "fine" {
		t.Fatalf("got %+v, want only fine", got)
	}
}

// Only a pinned image of Halogen's repository by digest is used.
func TestPreviewImage(t *testing.T) {
	for img, ok := range map[string]bool{
		"ghcr.io/peonist-ai/halogen-flash-server@sha256:89fea1e250f06aea605850f8dec2d8673c15e89fb5dc1c2000a70487246c2ea1": true,
		"ghcr.io/peonist-ai/halogen-flash-server:0.20.7-inkling-preview":                                                  false,
		"ghcr.io/other/halogen-flash-server@sha256:89fe":                                                                  false,
		"ghcr.io/peonist-ai/halogen-flash-server@sha256:89 x":                                                             false,
	} {
		rel := filepath.Join(t.TempDir(), "release.env")
		os.WriteFile(rel, []byte("HALOGEN_INKLING_IMAGE="+img+"\n"), 0o644)
		r := &osRun{}
		r.release = rel
		if got := r.previewImage("inkling"); (got == img) != ok {
			t.Errorf("%q: got %q", img, got)
		}
	}
}
