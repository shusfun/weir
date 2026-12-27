package store

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSQLiteLowMemPragmas(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "lowmem.sqlite")
	s, err := Open(context.Background(), Config{Driver: DriverSQLite, SQLitePath: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if got := s.DB.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("MaxOpenConnections=%d, want 1", got)
	}

	var (
		cacheSize        int
		mmapSize         int64
		journalMode      string
		walAutoCkpt      int
		journalSizeLimit int64
		tempStore        int
	)
	ctx := context.Background()
	if err := s.DB.QueryRowContext(ctx, `PRAGMA cache_size`).Scan(&cacheSize); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRowContext(ctx, `PRAGMA mmap_size`).Scan(&mmapSize); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRowContext(ctx, `PRAGMA wal_autocheckpoint`).Scan(&walAutoCkpt); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRowContext(ctx, `PRAGMA journal_size_limit`).Scan(&journalSizeLimit); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRowContext(ctx, `PRAGMA temp_store`).Scan(&tempStore); err != nil {
		t.Fatal(err)
	}

	t.Logf("PRAGMA readback: cache_size=%d mmap_size=%d journal_mode=%s wal_autocheckpoint=%d journal_size_limit=%d temp_store=%d max_open_conns=%d",
		cacheSize, mmapSize, journalMode, walAutoCkpt, journalSizeLimit, tempStore, s.DB.Stats().MaxOpenConnections)

	if cacheSize >= 0 || cacheSize < -16384 {
		t.Errorf("cache_size=%d, want bounded negative KiB value in [-16384, -1]", cacheSize)
	}
	if mmapSize < 0 || mmapSize > 16*1024*1024 {
		t.Errorf("mmap_size=%d, want in [0, 16MiB]", mmapSize)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Errorf("journal_mode=%q, want wal", journalMode)
	}
	if walAutoCkpt <= 0 || walAutoCkpt > 2000 {
		t.Errorf("wal_autocheckpoint=%d, want in (0, 2000]", walAutoCkpt)
	}
	if journalSizeLimit <= 0 || journalSizeLimit > 64*1024*1024 {
		t.Errorf("journal_size_limit=%d, want in (0, 64MiB]", journalSizeLimit)
	}
	if tempStore != 1 {
		t.Errorf("temp_store=%d, want 1 (FILE)", tempStore)
	}

	// Negative / stress check: write 20 MiB payload, checkpoint, verify WAL is bounded by journal_size_limit.
	if _, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS _wal_probe (id INTEGER PRIMARY KEY, payload BLOB NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte("w"), 1024*1024) // 1 MiB
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO _wal_probe(payload) VALUES(?)`)
	if err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if _, err := stmt.ExecContext(ctx, chunk); err != nil {
			stmt.Close()
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	if _, err := s.DB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	walPath := dbPath + "-wal"
	info, err := os.Stat(walPath)
	if err != nil {
		if os.IsNotExist(err) {
			t.Logf("WAL file absent after TRUNCATE checkpoint (0 bytes)")
			return
		}
		t.Fatal(err)
	}
	t.Logf("WAL size after 20 MiB write + checkpoint(TRUNCATE): %d bytes (limit=%d)", info.Size(), journalSizeLimit)
	if journalSizeLimit <= 0 || info.Size() > journalSizeLimit {
		t.Errorf("WAL size=%d exceeds journal_size_limit=%d", info.Size(), journalSizeLimit)
	}
}
