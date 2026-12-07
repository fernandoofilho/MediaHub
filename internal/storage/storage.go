package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"mediahub/internal/database"
)

var hashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var extPattern = regexp.MustCompile(`^\.(jpg|png|gif|webp|svg)$`)
var publicName = regexp.MustCompile(`^[0-9a-hjkmnp-tvwxyz]{16}\.(jpg|png|gif|webp|svg)$`)

type Store struct {
	db   *database.DB
	root string
	max  int64
	mu   sync.Mutex
}

func New(db *database.DB, dataDir string, max int64) (*Store, error) {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	public := filepath.Join(abs, "images", "public")
	objects := filepath.Join(abs, "images", "objects")
	if err := os.MkdirAll(public, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(objects, 0o700); err != nil {
		return nil, err
	}
	if max <= 0 {
		max = 20 << 20
	}
	return &Store{db: db, root: abs, max: max}, nil
}

func (s *Store) Root() string {
	return s.root
}

func (s *Store) Put(ctx context.Context, slug, original string, r io.Reader) (database.Image, bool, error) {
	if !database.ValidSlug(slug) {
		return database.Image{}, false, ErrFolder
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	folder, err := s.db.FolderBySlug(ctx, slug)
	if errors.Is(err, database.ErrNotFound) || (err == nil && !folder.Public) {
		return database.Image{}, false, ErrFolder
	}
	if err != nil {
		return database.Image{}, false, err
	}
	objects := filepath.Join(s.root, "images", "objects")
	tmp, err := os.CreateTemp(objects, ".up-*")
	if err != nil {
		return database.Image{}, false, err
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			os.Remove(tmpName)
		}
	}()
	sum := sha256.New()
	n, err := io.Copy(tmp, io.TeeReader(io.LimitReader(r, s.max+1), sum))
	if err != nil {
		tmp.Close()
		return database.Image{}, false, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return database.Image{}, false, err
	}
	if err := tmp.Close(); err != nil {
		return database.Image{}, false, err
	}
	if n > s.max {
		return database.Image{}, false, ErrTooLarge
	}
	kind, err := inspectFile(tmpName, n)
	if err != nil {
		return database.Image{}, false, err
	}
	hash := hex.EncodeToString(sum.Sum(nil))
	existing, err := s.db.ImageByHash(ctx, hash)
	if err == nil {
		if !existing.Public {
			return database.Image{}, false, ErrFolder
		}
		if err := s.db.IncrementReuse(ctx, existing.ID); err != nil {
			return database.Image{}, false, err
		}
		existing.ReuseCount++
		return existing, true, nil
	}
	if !errors.Is(err, database.ErrNotFound) {
		return database.Image{}, false, err
	}
	blobRel := filepath.ToSlash(filepath.Join("images", "objects", hash[:2], hash[2:4], hash+kind.Ext))
	blobAbs, err := safeJoin(s.root, blobRel)
	if err != nil {
		return database.Image{}, false, err
	}
	if err := os.MkdirAll(filepath.Dir(blobAbs), 0o700); err != nil {
		return database.Image{}, false, err
	}
	if _, statErr := os.Stat(blobAbs); statErr == nil {
		os.Remove(tmpName)
	} else if errors.Is(statErr, os.ErrNotExist) {
		if err := os.Rename(tmpName, blobAbs); err != nil {
			return database.Image{}, false, err
		}
		renamed = true
	} else {
		return database.Image{}, false, statErr
	}
	if err := os.Chmod(blobAbs, 0o644); err != nil {
		return database.Image{}, false, err
	}
	id, err := uniqueImageID(ctx, s.db)
	if err != nil {
		return database.Image{}, false, err
	}
	pubRel := filepath.ToSlash(filepath.Join("images", "public", id+kind.Ext))
	pubAbs, err := safeJoin(s.root, pubRel)
	if err != nil {
		return database.Image{}, false, err
	}
	if err := linkOrCopy(blobAbs, pubAbs); err != nil {
		return database.Image{}, false, err
	}
	img := database.Image{
		ID:           id,
		FolderID:     folder.ID,
		FolderSlug:   folder.Slug,
		FolderName:   folder.Name,
		OriginalName: cleanName(original, kind.Ext),
		Hash:         hash,
		MIME:         kind.MIME,
		Ext:          kind.Ext,
		Size:         n,
		Width:        kind.Width,
		Height:       kind.Height,
		UploadedAt:   time.Now().UTC(),
		RelPath:      pubRel,
		Public:       true,
	}
	if err := s.db.InsertImage(ctx, img); err != nil {
		os.Remove(pubAbs)
		if errors.Is(err, database.ErrDuplicate) {
			got, gerr := s.db.ImageByHash(ctx, hash)
			if gerr != nil {
				return database.Image{}, false, gerr
			}
			if !got.Public {
				return database.Image{}, false, ErrFolder
			}
			if uerr := s.db.IncrementReuse(ctx, got.ID); uerr != nil {
				return database.Image{}, false, uerr
			}
			got.ReuseCount++
			return got, true, nil
		}
		return database.Image{}, false, err
	}
	return img, false, nil
}

func (s *Store) Delete(ctx context.Context, id string) error {
	if !database.ValidID(id) {
		return database.ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	img, err := s.db.ImageByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.db.DeleteImage(ctx, id); err != nil {
		return err
	}
	s.removeStored(img)
	return nil
}

func (s *Store) SetFolderPublic(ctx context.Context, id string, public bool) error {
	if !database.ValidID(id) {
		return database.ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.FolderByID(ctx, id); err != nil {
		return err
	}
	images, err := s.db.ImagesByFolder(ctx, id)
	if err != nil {
		return err
	}
	if public {
		for _, img := range images {
			blob, err := s.blobPath(img)
			if err != nil {
				return err
			}
			pub, err := s.publicPath(img)
			if err != nil {
				return err
			}
			if _, err := os.Stat(pub); errors.Is(err, os.ErrNotExist) {
				if err := linkOrCopy(blob, pub); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
		}
		return s.db.SetFolderPublic(ctx, id, true)
	}
	if err := s.db.SetFolderPublic(ctx, id, false); err != nil {
		return err
	}
	for _, img := range images {
		pub, err := s.publicPath(img)
		if err != nil {
			return err
		}
		if err := os.Remove(pub); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("retirar publicação %s: %v", img.ID, err)
		}
	}
	return nil
}

func (s *Store) PublicPath(name string) (string, error) {
	if !publicName.MatchString(name) || strings.Contains(name, "\x00") {
		return "", ErrPath
	}
	full, err := safeJoin(s.root, "images/public/"+name)
	if err != nil {
		return "", err
	}
	fi, err := os.Lstat(full)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", ErrPath
	}
	return full, nil
}

func (s *Store) removeStored(img database.Image) {
	if pub, err := s.publicPath(img); err == nil {
		if err := os.Remove(pub); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("remover público %s: %v", img.ID, err)
		}
	}
	if blob, err := s.blobPath(img); err == nil {
		if err := os.Remove(blob); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("remover blob %s: %v", img.ID, err)
		}
	}
}

func (s *Store) blobPath(img database.Image) (string, error) {
	if !hashPattern.MatchString(img.Hash) || !extPattern.MatchString(img.Ext) {
		return "", ErrPath
	}
	rel := filepath.ToSlash(filepath.Join("images", "objects", img.Hash[:2], img.Hash[2:4], img.Hash+img.Ext))
	return safeJoin(s.root, rel)
}

func (s *Store) publicPath(img database.Image) (string, error) {
	if !database.ValidID(img.ID) || !extPattern.MatchString(img.Ext) {
		return "", ErrPath
	}
	return safeJoin(s.root, filepath.ToSlash(filepath.Join("images", "public", img.ID+img.Ext)))
}

func uniqueImageID(ctx context.Context, db *database.DB) (string, error) {
	for i := 0; i < 5; i++ {
		id, err := database.RandomID()
		if err != nil {
			return "", err
		}
		_, err = db.ImageByID(ctx, id)
		if errors.Is(err, database.ErrNotFound) {
			return id, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("falha ao gerar identificador")
}

func linkOrCopy(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		os.Remove(dst)
		return closeErr
	}
	return os.Chmod(dst, 0o644)
}

func cleanName(name, ext string) string {
	name = strings.ReplaceAll(name, "\x00", "")
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == "/" {
		return "imagem" + ext
	}
	r := []rune(name)
	if len(r) > 120 {
		name = string(r[:120])
	}
	return name
}

func safeJoin(root, rel string) (string, error) {
	if strings.Contains(rel, "\x00") {
		return "", ErrPath
	}
	root = filepath.Clean(root)
	clean := filepath.Clean(rel)
	if clean == "." || clean == "" || filepath.IsAbs(clean) {
		return "", ErrPath
	}
	full := filepath.Join(root, clean)
	back, err := filepath.Rel(root, full)
	if err != nil || back == ".." || strings.HasPrefix(back, ".."+string(os.PathSeparator)) {
		return "", ErrPath
	}
	return full, nil
}
