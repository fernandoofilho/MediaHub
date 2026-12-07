package database

import (
	"context"
	"database/sql"
	"errors"
)

func (d *DB) UserByID(ctx context.Context, id int64) (User, string, error) {
	var u User
	var hash string
	err := d.sql.QueryRowContext(ctx, `SELECT id, username, password_hash FROM users WHERE id = ?`, id).Scan(&u.ID, &u.Username, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, "", ErrNotFound
	}
	return u, hash, err
}

func (d *DB) SetUsername(ctx context.Context, userID int64, username string) error {
	res, err := d.sql.ExecContext(ctx, `UPDATE users SET username = ? WHERE id = ?`, username, userID)
	if err != nil {
		if isUnique(err) {
			return ErrDuplicate
		}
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

func (d *DB) SetPassword(ctx context.Context, userID int64, passwordHash string) error {
	res, err := d.sql.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, passwordHash, userID)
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
	_, err = d.sql.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}
