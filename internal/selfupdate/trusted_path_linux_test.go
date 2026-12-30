//go:build linux

package selfupdate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTrustedPathRejectsRelativeAndUncleanPaths(t *testing.T) {
	for _, p := range []string{"", "relative/dir", "/tmp/../tmp"} {
		if err := TrustedDirectory(p); err == nil {
			t.Fatalf("TrustedDirectory(%q) accepted invalid path", p)
		}
		if err := TrustedFile(filepath.Join(p, "file")); err == nil {
			t.Fatalf("TrustedFile(%q) accepted invalid path", filepath.Join(p, "file"))
		}
	}
}

func TestTrustedDirectoryAndFileRequireRootOwnedUnwritableEntries(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root-owned path checks require a root test process")
	}
	parent := t.TempDir()
	if err := os.Chmod(parent, 0755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, "approved")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "runtime.json")
	if err := os.WriteFile(file, []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := TrustedDirectory(dir); err != nil {
		t.Fatalf("trusted directory rejected: %v", err)
	}
	if err := TrustedFile(file); err != nil {
		t.Fatalf("trusted file rejected: %v", err)
	}

	for _, tc := range []struct {
		name            string
		check           func() error
		mutate, restore func() error
	}{
		{
			name:    "file_foreign_owner",
			check:   func() error { return TrustedFile(file) },
			mutate:  func() error { return os.Chown(file, 1000, 1000) },
			restore: func() error { return os.Chown(file, 0, 0) },
		},
		{
			name:    "file_group_writable",
			check:   func() error { return TrustedFile(file) },
			mutate:  func() error { return os.Chmod(file, 0664) },
			restore: func() error { return os.Chmod(file, 0644) },
		},
		{
			name:    "file_world_writable",
			check:   func() error { return TrustedFile(file) },
			mutate:  func() error { return os.Chmod(file, 0646) },
			restore: func() error { return os.Chmod(file, 0644) },
		},
		{
			name:    "dir_foreign_owner",
			check:   func() error { return TrustedDirectory(dir) },
			mutate:  func() error { return os.Chown(dir, 1000, 1000) },
			restore: func() error { return os.Chown(dir, 0, 0) },
		},
		{
			name:    "dir_group_writable",
			check:   func() error { return TrustedDirectory(dir) },
			mutate:  func() error { return os.Chmod(dir, 0775) },
			restore: func() error { return os.Chmod(dir, 0755) },
		},
		{
			name:    "dir_world_writable",
			check:   func() error { return TrustedDirectory(dir) },
			mutate:  func() error { return os.Chmod(dir, 0757) },
			restore: func() error { return os.Chmod(dir, 0755) },
		},
		{
			name:    "parent_non_sticky_writable",
			check:   func() error { return TrustedDirectory(dir) },
			mutate:  func() error { return os.Chmod(parent, 0777) },
			restore: func() error { return os.Chmod(parent, 0755) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.mutate(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := tc.restore(); err != nil {
					t.Fatal(err)
				}
			}()
			if err := tc.check(); err == nil {
				t.Fatalf("%s unexpectedly accepted", tc.name)
			}
		})
	}

	if err := os.Chmod(parent, 0777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := TrustedDirectory(dir); err != nil {
		t.Fatalf("root-owned dir under sticky ancestor rejected: %v", err)
	}
	if err := os.Chmod(parent, 0755); err != nil {
		t.Fatal(err)
	}

	backup := file + ".bak"
	if err := os.Rename(file, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(backup, file); err != nil {
		t.Fatal(err)
	}
	if err := TrustedFile(file); err == nil {
		t.Fatal("symlink file accepted")
	}

	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := TrustedDirectory(link); err == nil {
		t.Fatal("symlink directory accepted")
	}
}
