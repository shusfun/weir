package publiclayers

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ContentETag returns the strong SHA-256 ETag matching center file distribution conventions.
func ContentETag(b []byte) (shaHex, etag string) {
	sum := sha256.Sum256(b)
	shaHex = hex.EncodeToString(sum[:])
	return shaHex, `"sha256:` + shaHex + `"`
}

// MatchETag checks an HTTP If-None-Match header against a strong ETag.
func MatchETag(header, etag string) bool {
	if header == "" || etag == "" {
		return false
	}
	cleanTarget := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for _, part := range strings.Split(header, ",") {
		cand := strings.TrimSpace(part)
		if cand == "*" {
			return true
		}
		if strings.TrimPrefix(cand, "W/") == cleanTarget {
			return true
		}
	}
	return false
}

// DataPath returns <dir>/<layer>.json after checking layer membership.
func DataPath(dir, layer string) (string, error) {
	spec, ok := Lookup(layer)
	if !ok {
		return "", ErrUnknownLayer
	}
	if spec.Builtin {
		return "", ErrBuiltinLayer
	}
	return filepath.Join(dir, spec.ID+".json"), nil
}

// MetaPath returns <dir>/<layer>.meta.json after checking layer membership.
func MetaPath(dir, layer string) (string, error) {
	spec, ok := Lookup(layer)
	if !ok {
		return "", ErrUnknownLayer
	}
	if spec.Builtin {
		return "", ErrBuiltinLayer
	}
	return filepath.Join(dir, spec.ID+".meta.json"), nil
}

// WriteAtomic writes data to <path>.part, syncs it, and renames it over path.
// On any failure it cleans up the temporary file without returning cleanup errors
// over the original failure.
func WriteAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp := path + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err = f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// WriteSnapshot atomically writes both <layer>.json and <layer>.meta.json.
func WriteSnapshot(dir, layer string, body []byte, meta Meta) error {
	if len(body) > MaxSnapshotBytes {
		return ErrSnapshotTooLarge
	}
	dataPath, err := DataPath(dir, layer)
	if err != nil {
		return err
	}
	metaPath, err := MetaPath(dir, layer)
	if err != nil {
		return err
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("marshal meta: %w", err)
	}
	if err := WriteAtomic(dataPath, body); err != nil {
		return err
	}
	return WriteAtomic(metaPath, metaBytes)
}

// ReadSnapshot loads a persisted snapshot and its metadata sidecar.
func ReadSnapshot(dir, layer string) ([]byte, Meta, error) {
	dataPath, err := DataPath(dir, layer)
	if err != nil {
		return nil, Meta{}, err
	}
	metaPath, err := MetaPath(dir, layer)
	if err != nil {
		return nil, Meta{}, err
	}
	body, err := os.ReadFile(dataPath)
	if err != nil {
		return nil, Meta{}, err
	}
	if len(body) > MaxSnapshotBytes {
		return nil, Meta{}, ErrSnapshotTooLarge
	}
	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, Meta{}, err
	}
	var meta Meta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return nil, Meta{}, errors.Join(ErrInvalidResponse, err)
	}
	if meta.SHA256 == "" || meta.ETag == "" {
		meta.SHA256, meta.ETag = ContentETag(body)
	}
	if meta.Size == 0 {
		meta.Size = len(body)
	}
	return body, meta, nil
}
