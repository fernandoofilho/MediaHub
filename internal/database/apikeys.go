package database

import (
	"context"
	"errors"
	"time"
)

var ErrLastAPIKey = errors.New("é necessário manter ao menos uma api key")

type APIKey struct {
	ID        int64
	Prefix    string
	CreatedAt time.Time
}

func (d *DB) InsertAPIKey(ctx context.Context, prefix, keyHash string) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := d.sql.ExecContext(ctx, `INSERT INTO api_keys(prefix, key_hash, created_at) VALUES(?, ?, ?)`, prefix, keyHash, now)
	if err != nil {
		if isUnique(err) {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := d.sql.QueryContext(ctx, `SELECT id, prefix, created_at FROM api_keys ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIKey
	for rows.Next() {
		var k APIKey
		var created string
		if err := rows.Scan(&k.ID, &k.Prefix, &created); err != nil {
			return nil, err
		}
		k.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (d *DB) DeleteAPIKey(ctx context.Context, id int64) error {
	var n int
	if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys`).Scan(&n); err != nil {
		return err
	}
	if n <= 1 {
		return ErrLastAPIKey
	}
	res, err := d.sql.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ?`, id)
	if err != nil {
		return err
	}
	aff, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if aff == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) APIKeyExists(ctx context.Context, id int64) (bool, error) {
	var n int
	err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys WHERE id = ?`, id).Scan(&n)
	return n == 1, err
}
