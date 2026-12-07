package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeJoinRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	bad := []string{"../etc/passwd", "images/../../etc/passwd", "/etc/passwd", "images/public/../../../etc/passwd", "images/public/\x00x"}
	for _, rel := range bad {
		if _, err := safeJoin(root, rel); err == nil {
			t.Fatalf("aceitou %q", rel)
		}
	}
	got, err := safeJoin(root, "images/public/abcdefghjkmnpqrs.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, root+string(os.PathSeparator)) {
		t.Fatal(got)
	}
}

func TestInspectSVG(t *testing.T) {
	ok := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="12" height="8"><rect width="12" height="8" fill="#000"/></svg>`)
	w, h, err := inspectSVG(ok)
	if err != nil || w != 12 || h != 8 {
		t.Fatalf("svg limpo: %d %d %v", w, h, err)
	}
	bad := []string{
		`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg"><a href="https://example.com">x</a></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg"><foreignObject></foreignObject></svg>`,
		`<!DOCTYPE svg [<!ENTITY x "y">]><svg xmlns="http://www.w3.org/2000/svg"></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg"><rect style="background:url(https://example.com)"/></svg>`,
	}
	for _, body := range bad {
		if _, _, err := inspectSVG([]byte(body)); err == nil {
			t.Fatalf("aceitou %s", body)
		}
	}
}

func TestRasterMagicRejectsText(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.bin")
	if err := os.WriteFile(path, []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectFile(path, 12); err == nil {
		t.Fatal("aceitou texto")
	}
}
