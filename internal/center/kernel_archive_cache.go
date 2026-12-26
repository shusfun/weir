package center

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/internal/releasefiles"
)

const (
	kernelArchiveCacheBytes int64 = 512 << 20
	kernelArchiveCacheTTL         = 24 * time.Hour
	kernelArchiveCacheLock        = "center-kernel-archive-cache"
)

func (s *Server) acquireKernelArchiveUse(sha string) func() {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if !validTraceHex(sha, 64) {
		return func() {}
	}
	s.kernelArchiveMu.Lock()
	if s.activeKernelArchives == nil {
		s.activeKernelArchives = make(map[string]int)
	}
	s.activeKernelArchives[sha]++
	s.kernelArchiveMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.kernelArchiveMu.Lock()
			if cur := s.activeKernelArchives[sha]; cur <= 1 {
				delete(s.activeKernelArchives, sha)
			} else {
				s.activeKernelArchives[sha] = cur - 1
			}
			s.kernelArchiveMu.Unlock()
		})
	}
}

func (s *Server) activeKernelArchiveSet() map[string]bool {
	out := map[string]bool{}
	s.kernelArchiveMu.Lock()
	for sha, n := range s.activeKernelArchives {
		if n > 0 && validTraceHex(sha, 64) {
			out[sha] = true
		}
	}
	s.kernelArchiveMu.Unlock()
	s.prepareMu.Lock()
	for sha, active := range s.preparing {
		if active && validTraceHex(sha, 64) {
			out[sha] = true
		}
	}
	s.prepareMu.Unlock()
	return out
}

// 调用方应持有 kernelArchiveCacheLock；active 中的摘要（正在下载或正在分发）不会被 TTL 或 LRU 驱逐。
func (s *Server) pruneKernelArchives(ctx context.Context, reserve int64, digest string, now time.Time) error {
	return pruneKernelArchiveDirWithActive(ctx, filepath.Join(s.dataDir(), "kernel-archives"), reserve, digest, s.activeKernelArchiveSet(), now)
}

func pruneKernelArchiveDir(ctx context.Context, dir string, reserve int64, digest string, now time.Time) error {
	return pruneKernelArchiveDirWithActive(ctx, dir, reserve, digest, nil, now)
}

func pruneKernelArchiveDirWithActive(ctx context.Context, dir string, reserve int64, digest string, active map[string]bool, now time.Time) error {
	if reserve < 0 || reserve > kernelArchiveCacheBytes || digest != "" && !validTraceHex(digest, 64) {
		return errors.New("kernel_archive_cache_reservation_invalid")
	}
	root, err := releasefiles.Ensure(dir, 0700)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	type cached struct {
		name string
		size int64
		at   time.Time
	}
	var files []cached
	var used int64
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		sha := strings.TrimSuffix(name, ".part")
		if !validTraceHex(sha, 64) {
			continue
		}
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("kernel_archive_cache_file_unsafe")
		}
		if sha == digest {
			if info.Size() > reserve {
				return errors.New("kernel_archive_cache_partial_oversize")
			}
			continue
		}
		if active[sha] {
			used += info.Size()
			continue
		}
		if now.Sub(info.ModTime()) >= kernelArchiveCacheTTL {
			if err := root.Remove(name); err != nil {
				return err
			}
			continue
		}
		used += info.Size()
		files = append(files, cached{name, info.Size(), info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].at.Equal(files[j].at) {
			return files[i].name < files[j].name
		}
		return files[i].at.Before(files[j].at)
	})
	// Reserve both a complete target and its resumable partial during replacement.
	for _, file := range files {
		if used+2*reserve <= kernelArchiveCacheBytes {
			break
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := root.Remove(file.name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		used -= file.size
	}
	if used+2*reserve > kernelArchiveCacheBytes {
		return errors.New("kernel_archive_cache_full")
	}
	return nil
}
