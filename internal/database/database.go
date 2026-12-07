package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound    = errors.New("não encontrado")
	ErrDuplicate   = errors.New("duplicado")
	ErrProvisioned = errors.New("já provisionado")
)

type DB struct {
	sql  *sql.DB
	path string
}

type User struct {
	ID       int64
	Username string
}

type Folder struct {
	ID        string
	Name      string
	Slug      string
	Public    bool
	CreatedAt time.Time
	Images    int64
}

type Image struct {
	ID           string
	FolderID     string
	FolderSlug   string
	FolderName   string
	OriginalName string
	Hash         string
	MIME         string
	Ext          string
	Size         int64
	Width        int
	Height       int
	UploadedAt   time.Time
	RelPath      string
	ReuseCount   int64
	Public       bool
}

type Stats struct {
	Count         int64
	Bytes         int64
	Reuse         int64
	PublicFolders int64
}

func Open(dataDir string) (*DB, error) {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(abs, "mediahub.db")
	legacy := filepath.Join(abs, "staticbox.db")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(legacy); err == nil {
			_ = os.Rename(legacy, path)
			for _, suffix := range []string{"-wal", "-shm"} {
				_ = os.Rename(legacy+suffix, path+suffix)
			}
		}
	}
	dsn := sqliteDSN(path)
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	sqlDB.SetConnMaxLifetime(0)
	db := &DB{sql: sqlDB, path: path}
	if err := db.migrate(); err != nil {
		sqlDB.Close()
		return nil, err
	}
	_ = os.Chmod(path, 0o600)
	return db, nil
}

func sqliteDSN(path string) string {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	u.RawQuery = "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	return u.String()
}

func (d *DB) Close() error {
	return d.sql.Close()
}

func (d *DB) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS users (
    id INTEGER PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS api_keys (
    id INTEGER PRIMARY KEY,
    prefix TEXT NOT NULL,
    key_hash TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
    token_hash TEXT PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    csrf_token TEXT NOT NULL,
    expires_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS folders (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    slug TEXT NOT NULL UNIQUE,
    public INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS images (
    id TEXT PRIMARY KEY,
    folder_id TEXT NOT NULL REFERENCES folders(id),
    original_name TEXT NOT NULL,
    hash TEXT NOT NULL UNIQUE,
    mime TEXT NOT NULL,
    ext TEXT NOT NULL,
    size INTEGER NOT NULL,
    width INTEGER NOT NULL,
    height INTEGER NOT NULL,
    uploaded_at TEXT NOT NULL,
    rel_path TEXT NOT NULL,
    reuse_count INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_images_uploaded ON images(uploaded_at);
CREATE INDEX IF NOT EXISTS idx_images_folder ON images(folder_id);
`
	if _, err := d.sql.Exec(schema); err != nil {
		return err
	}
	return nil
}

func (d *DB) Provision(ctx context.Context, username, passwordHash, prefix, keyHash, publicBase string) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrProvisioned
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `INSERT INTO users(username, password_hash, created_at) VALUES(?, ?, ?)`, username, passwordHash, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO api_keys(prefix, key_hash, created_at) VALUES(?, ?, ?)`, prefix, keyHash, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES('provisioned', '1')`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES('public_base', ?)`, publicBase); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) Provisioned(ctx context.Context) (bool, error) {
	v, err := d.Meta(ctx, "provisioned")
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return v == "1", nil
}

func (d *DB) Meta(ctx context.Context, key string) (string, error) {
	var v string
	err := d.sql.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return v, err
}

func (d *DB) UserByUsername(ctx context.Context, username string) (User, string, error) {
	var u User
	var hash string
	err := d.sql.QueryRowContext(ctx, `SELECT id, username, password_hash FROM users WHERE username = ?`, username).Scan(&u.ID, &u.Username, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, "", ErrNotFound
	}
	return u, hash, err
}

func (d *DB) UpdatePassword(ctx context.Context, username, passwordHash string) error {
	res, err := d.sql.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE username = ?`, passwordHash, username)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	_, err = d.sql.ExecContext(ctx, `DELETE FROM sessions`)
	return err
}

func (d *DB) RotateKey(ctx context.Context, prefix, keyHash string) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM api_keys`); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `INSERT INTO api_keys(prefix, key_hash, created_at) VALUES(?, ?, ?)`, prefix, keyHash, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) APIKeyPrefix(ctx context.Context) (string, error) {
	var prefix string
	err := d.sql.QueryRowContext(ctx, `SELECT prefix FROM api_keys ORDER BY id DESC LIMIT 1`).Scan(&prefix)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return prefix, err
}

func (d *DB) ValidAPIKey(ctx context.Context, keyHash string) (bool, error) {
	var n int
	err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys WHERE key_hash = ?`, keyHash).Scan(&n)
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

func (d *DB) CreateSession(ctx context.Context, tokenHash string, userID int64, csrf string, expires time.Time) error {
	_, err := d.sql.ExecContext(ctx, `INSERT INTO sessions(token_hash, user_id, csrf_token, expires_at) VALUES(?, ?, ?, ?)`, tokenHash, userID, csrf, expires.UTC().Format(time.RFC3339Nano))
	return err
}

func (d *DB) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := d.sql.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (d *DB) Session(ctx context.Context, tokenHash string) (User, string, error) {
	var u User
	var csrf, exp string
	err := d.sql.QueryRowContext(ctx, `
		SELECT u.id, u.username, s.csrf_token, s.expires_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?`, tokenHash).Scan(&u.ID, &u.Username, &csrf, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, "", ErrNotFound
	}
	if err != nil {
		return User{}, "", err
	}
	t, err := time.Parse(time.RFC3339Nano, exp)
	if err != nil || time.Now().After(t) {
		_, _ = d.sql.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
		return User{}, "", ErrNotFound
	}
	return u, csrf, nil
}

func (d *DB) CreateFolder(ctx context.Context, id, name, slug string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := d.sql.ExecContext(ctx, `INSERT INTO folders(id, name, slug, public, created_at) VALUES(?, ?, ?, 0, ?)`, id, name, slug, now)
	if err != nil {
		if isUnique(err) {
			return ErrDuplicate
		}
		return err
	}
	return nil
}

func (d *DB) ListFolders(ctx context.Context) ([]Folder, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT f.id, f.name, f.slug, f.public, f.created_at, COUNT(i.id)
		FROM folders f
		LEFT JOIN images i ON i.folder_id = f.id
		GROUP BY f.id
		ORDER BY f.name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Folder
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (d *DB) FolderBySlug(ctx context.Context, slug string) (Folder, error) {
	row := d.sql.QueryRowContext(ctx, `
		SELECT f.id, f.name, f.slug, f.public, f.created_at, COUNT(i.id)
		FROM folders f
		LEFT JOIN images i ON i.folder_id = f.id
		WHERE f.slug = ?
		GROUP BY f.id`, slug)
	f, err := scanFolder(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Folder{}, ErrNotFound
	}
	return f, err
}

func (d *DB) FolderByID(ctx context.Context, id string) (Folder, error) {
	row := d.sql.QueryRowContext(ctx, `
		SELECT f.id, f.name, f.slug, f.public, f.created_at, COUNT(i.id)
		FROM folders f
		LEFT JOIN images i ON i.folder_id = f.id
		WHERE f.id = ?
		GROUP BY f.id`, id)
	f, err := scanFolder(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Folder{}, ErrNotFound
	}
	return f, err
}

func (d *DB) SetFolderPublic(ctx context.Context, id string, public bool) error {
	flag := 0
	if public {
		flag = 1
	}
	res, err := d.sql.ExecContext(ctx, `UPDATE folders SET public = ? WHERE id = ?`, flag, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeleteFolder(ctx context.Context, id string) error {
	res, err := d.sql.ExecContext(ctx, `DELETE FROM folders WHERE id = ? AND NOT EXISTS (SELECT 1 FROM images WHERE folder_id = ?)`, id, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) CountPublicFolders(ctx context.Context) (int64, error) {
	var n int64
	err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM folders WHERE public = 1`).Scan(&n)
	return n, err
}

func (d *DB) InsertImage(ctx context.Context, img Image) error {
	_, err := d.sql.ExecContext(ctx, `
		INSERT INTO images(id, folder_id, original_name, hash, mime, ext, size, width, height, uploaded_at, rel_path, reuse_count)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		img.ID, img.FolderID, img.OriginalName, img.Hash, img.MIME, img.Ext, img.Size, img.Width, img.Height,
		img.UploadedAt.UTC().Format(time.RFC3339Nano), img.RelPath, img.ReuseCount)
	if err != nil {
		if isUnique(err) {
			return ErrDuplicate
		}
		return err
	}
	return nil
}

func (d *DB) ImageByHash(ctx context.Context, hash string) (Image, error) {
	return d.oneImage(ctx, `i.hash = ?`, hash)
}

func (d *DB) ImageByID(ctx context.Context, id string) (Image, error) {
	return d.oneImage(ctx, `i.id = ?`, id)
}

func (d *DB) oneImage(ctx context.Context, where, arg string) (Image, error) {
	q := fmt.Sprintf(`
		SELECT i.id, i.folder_id, f.slug, f.name, f.public, i.original_name, i.hash, i.mime, i.ext,
		       i.size, i.width, i.height, i.uploaded_at, i.rel_path, i.reuse_count
		FROM images i
		JOIN folders f ON f.id = i.folder_id
		WHERE %s`, where)
	row := d.sql.QueryRowContext(ctx, q, arg)
	img, err := scanImage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Image{}, ErrNotFound
	}
	return img, err
}

func (d *DB) ListImages(ctx context.Context, folderSlug string, limit, offset int) ([]Image, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT i.id, i.folder_id, f.slug, f.name, f.public, i.original_name, i.hash, i.mime, i.ext,
		       i.size, i.width, i.height, i.uploaded_at, i.rel_path, i.reuse_count
		FROM images i
		JOIN folders f ON f.id = i.folder_id
		WHERE (? = '' OR f.slug = ?)
		ORDER BY i.uploaded_at DESC
		LIMIT ? OFFSET ?`, folderSlug, folderSlug, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Image
	for rows.Next() {
		img, err := scanImage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, rows.Err()
}

func (d *DB) ImagesByFolder(ctx context.Context, folderID string) ([]Image, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT i.id, i.folder_id, f.slug, f.name, f.public, i.original_name, i.hash, i.mime, i.ext,
		       i.size, i.width, i.height, i.uploaded_at, i.rel_path, i.reuse_count
		FROM images i
		JOIN folders f ON f.id = i.folder_id
		WHERE i.folder_id = ?`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Image
	for rows.Next() {
		img, err := scanImage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, rows.Err()
}

func (d *DB) IncrementReuse(ctx context.Context, id string) error {
	_, err := d.sql.ExecContext(ctx, `UPDATE images SET reuse_count = reuse_count + 1 WHERE id = ?`, id)
	return err
}

func (d *DB) DeleteImage(ctx context.Context, id string) error {
	res, err := d.sql.ExecContext(ctx, `DELETE FROM images WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) Stats(ctx context.Context) (Stats, error) {
	var s Stats
	err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(size), 0), COALESCE(SUM(reuse_count), 0) FROM images`).Scan(&s.Count, &s.Bytes, &s.Reuse)
	if err != nil {
		return Stats{}, err
	}
	err = d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM folders WHERE public = 1`).Scan(&s.PublicFolders)
	return s, err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanFolder(row scanner) (Folder, error) {
	var f Folder
	var publicFlag int
	var created string
	err := row.Scan(&f.ID, &f.Name, &f.Slug, &publicFlag, &created, &f.Images)
	if err != nil {
		return Folder{}, err
	}
	f.Public = publicFlag == 1
	f.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return Folder{}, err
	}
	return f, nil
}

func scanImage(row scanner) (Image, error) {
	var img Image
	var publicFlag int
	var uploaded string
	err := row.Scan(&img.ID, &img.FolderID, &img.FolderSlug, &img.FolderName, &publicFlag, &img.OriginalName, &img.Hash, &img.MIME, &img.Ext, &img.Size, &img.Width, &img.Height, &uploaded, &img.RelPath, &img.ReuseCount)
	if err != nil {
		return Image{}, err
	}
	img.Public = publicFlag == 1
	img.UploadedAt, err = time.Parse(time.RFC3339Nano, uploaded)
	if err != nil {
		return Image{}, err
	}
	return img, nil
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
