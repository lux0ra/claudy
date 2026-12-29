package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type PasskeyRecord struct {
	ID            string     `json:"id"`
	UserID        string     `json:"user_id"`
	CredentialID  string     `json:"credential_id"`
	PublicKeySPKI []byte     `json:"-"`
	Alg           int        `json:"alg"`
	SignCount     uint32     `json:"sign_count"`
	Name          string     `json:"name"`
	Transports    string     `json:"transports,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
}

func (d *DB) CreatePasskey(ctx context.Context, rec PasskeyRecord) error {
	now := rec.CreatedAt.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	_, err := d.sql.ExecContext(ctx,
		`INSERT INTO passkeys (id, user_id, credential_id, public_key_spki, alg, sign_count, name, transports, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.UserID, rec.CredentialID, rec.PublicKeySPKI, rec.Alg, rec.SignCount, rec.Name, rec.Transports, now.Format(time.RFC3339),
	)
	return err
}

func (d *DB) ListPasskeys(ctx context.Context, userID string) ([]PasskeyRecord, error) {
	rows, err := d.readSQL.QueryContext(ctx,
		`SELECT id, user_id, credential_id, public_key_spki, alg, sign_count, name, transports, created_at, last_used_at
		 FROM passkeys WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PasskeyRecord, 0)
	for rows.Next() {
		rec, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (d *DB) GetPasskeyByCredentialID(ctx context.Context, credID string) (PasskeyRecord, error) {
	row := d.readSQL.QueryRowContext(ctx,
		`SELECT id, user_id, credential_id, public_key_spki, alg, sign_count, name, transports, created_at, last_used_at
		 FROM passkeys WHERE credential_id = ?`, credID)
	rec, err := scanPasskey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return PasskeyRecord{}, ErrNotFound
	}
	return rec, err
}

func (d *DB) HasAnyPasskeys(ctx context.Context) (bool, error) {
	var exists int
	if err := d.readSQL.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM passkeys p JOIN users u ON u.id = p.user_id WHERE u.disabled = 0 LIMIT 1)`).Scan(&exists); err != nil {
		return false, err
	}
	return exists == 1, nil
}

func (d *DB) TouchPasskeyUsage(ctx context.Context, id string, signCount uint32) error {
	_, err := d.sql.ExecContext(ctx,
		`UPDATE passkeys SET sign_count = ?, last_used_at = ? WHERE id = ?`,
		signCount, time.Now().UTC().Format(time.RFC3339), id,
	)
	return err
}

func (d *DB) DeletePasskey(ctx context.Context, id, userID string) (bool, error) {
	res, err := d.sql.ExecContext(ctx, `DELETE FROM passkeys WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func scanPasskey(s interface{ Scan(dest ...any) error }) (PasskeyRecord, error) {
	var rec PasskeyRecord
	var createdStr string
	var lastUsed sql.NullString
	var signCount int64
	if err := s.Scan(
		&rec.ID, &rec.UserID, &rec.CredentialID, &rec.PublicKeySPKI,
		&rec.Alg, &signCount, &rec.Name, &rec.Transports, &createdStr, &lastUsed,
	); err != nil {
		return PasskeyRecord{}, err
	}
	if signCount >= 0 {
		rec.SignCount = uint32(signCount)
	}
	rec.CreatedAt = parseFlexibleTS(createdStr)
	if lastUsed.Valid && lastUsed.String != "" {
		t := parseFlexibleTS(lastUsed.String)
		rec.LastUsedAt = &t
	}
	return rec, nil
}
