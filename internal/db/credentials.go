package db

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

var credentialKeys = [...]string{"s3_access_key_id", "s3_secret_access_key", "s3_session_token"}

func isCredential(key string) bool {
	for _, k := range credentialKeys {
		if key == k {
			return true
		}
	}
	return false
}

func (d *DB) credentialsDir() (string, error) {
	path := d.Path()
	if path == "" || path == ":memory:" || strings.HasPrefix(path, "file:") {
		return "", errors.New("S3 credentials need a persistent database")
	}
	return filepath.Dir(path), nil
}

// Publish a new immutable file before committing its name. Previous versions
// may still be referenced by SQLite snapshots. Never overwrite them.
func (d *DB) externalize(values map[string]string) (map[string]string, string, error) {
	out := maps.Clone(values)
	secrets := make(map[string]string)
	for _, k := range credentialKeys {
		if values[k] != "" {
			secrets[k] = values[k]
		}
		delete(out, k)
	}
	out["s3_credentials_file"] = ""
	if len(secrets) == 0 {
		return out, "", nil
	}
	dir, err := d.credentialsDir()
	if err != nil {
		return nil, "", err
	}
	f, err := os.CreateTemp(dir, ".claudy-s3-*.json")
	if err != nil {
		return nil, "", err
	}
	defer func() {
		if out["s3_credentials_file"] == "" {
			os.Remove(f.Name())
		}
	}()
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return nil, "", err
	}
	err = json.NewEncoder(f).Encode(secrets)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return nil, "", err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return nil, "", err
	}
	defer parent.Close()
	if err = parent.Sync(); err != nil {
		return nil, "", err
	}
	out["s3_credentials_file"] = filepath.Base(f.Name())
	return out, f.Name(), nil
}

func (d *DB) LoadCredentials(settings map[string]string) error {
	name := settings["s3_credentials_file"]
	if filepath.Base(name) != name || !strings.HasPrefix(name, ".claudy-s3-") || !strings.HasSuffix(name, ".json") {
		return errors.New("invalid S3 credentials filename")
	}
	dir, err := d.credentialsDir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 256<<10 {
		return errors.New("restore the matching S3 credentials file with mode 0600")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return errors.New("S3 credentials file changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, 256<<10))
	if err != nil {
		return err
	}
	var values map[string]string
	if json.Unmarshal(data, &values) != nil || len(values) == 0 {
		return errors.New("invalid S3 credentials file")
	}
	for _, key := range credentialKeys {
		settings[key] = values[key]
	}
	return nil
}

func (d *DB) migrateSecrets() error {
	ctx := context.Background()
	values, err := d.GetAllSettings(ctx)
	if err != nil {
		return err
	}
	migrate := false
	bundle := map[string]string{"s3_scrub_pending": "1"}
	for _, key := range credentialKeys {
		if _, ok := values[key]; ok {
			migrate = true
		}
		bundle[key] = values[key]
	}
	if migrate {
		if err = d.SaveSettings(ctx, bundle, nil); err != nil {
			return err
		}
	} else if values["s3_scrub_pending"] != "1" {
		return nil
	}
	// Rebuild pages that could contain credentials from older updates. Retry
	// on next open if a reader prevents truncation or a crash interrupts us.
	if _, err = d.sql.Exec("VACUUM"); err != nil {
		return err
	}
	var busy, frames, checkpointed int
	if err = d.sql.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &checkpointed); err != nil {
		return err
	}
	if busy != 0 {
		return errors.New("S3 migration requires exclusive WAL checkpoint")
	}
	return d.DeleteSetting(ctx, "s3_scrub_pending")
}
