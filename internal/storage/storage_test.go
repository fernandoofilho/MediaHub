package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediahub/internal/database"
)

func TestPutDedupAndNames(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := database.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store, err := New(db, dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	id, err := database.RandomID()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CreateFolder(ctx, id, "Campanha", "campanha"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetFolderPublic(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	png := samplePNG(t)
	first, dedup, err := store.Put(ctx, "campanha", "../../etc/passwd.png", bytes.NewReader(png))
	if err != nil || dedup {
		t.Fatal(err, dedup)
	}
	if first.OriginalName != "passwd.png" || strings.Contains(first.RelPath, "..") {
		t.Fatalf("nome=%s path=%s", first.OriginalName, first.RelPath)
	}
	if first.Width != 1 || first.Height != 1 || first.MIME != "image/png" || len(first.Hash) != 64 {
		t.Fatalf("%+v", first)
	}
	pub := filepath.Join(dir, "images", "public", first.ID+".png")
	fi, err := os.Lstat(pub)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o444 == 0 {
		t.Fatalf("público: %v %v", fi, err)
	}
	second, dedup, err := store.Put(ctx, "campanha", "outra.png", bytes.NewReader(png))
	if err != nil || !dedup || second.ID != first.ID {
		t.Fatal(err, dedup, second.ID)
	}
	if files := countRegular(t, filepath.Join(dir, "images", "objects")); files != 1 {
		t.Fatalf("blobs=%d", files)
	}
	if err := store.SetFolderPublic(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(pub); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, _, err := store.Put(ctx, "campanha", "outra.png", bytes.NewReader(png)); err == nil {
		t.Fatal("pasta interna aceitou envio")
	}
	if err := store.SetFolderPublic(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(pub); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(pub); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if files := countRegular(t, filepath.Join(dir, "images", "objects")); files != 0 {
		t.Fatalf("blobs após exclusão=%d", files)
	}
}

func countRegular(t *testing.T, root string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && !strings.HasPrefix(d.Name(), ".up-") {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func samplePNG(t *testing.T) []byte {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
