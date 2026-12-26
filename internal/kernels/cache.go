package kernels

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/shusfun/weir/internal/lockfile"
)

// Kernel 名称固定为这三个；sing-box 用本项目 CI 加 with_v2ray_api 编译的版本。
var Names = []string{"xray", "sing-box", "mihomo"}

var safeVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]{0,63}$`)
var safeArch = regexp.MustCompile(`^(amd64|arm64)$`)

// validVersion 要求版本既能安全用作目录名与发布标签，又是可比较的数字版本；
// "latest" 这类名字若进入缓存，会在排序与选驱动时无从比较。
func validVersion(v string) bool {
	if !safeVersion.MatchString(v) {
		return false
	}
	_, err := ParseVersion(v)
	return err == nil
}

func known(name string) bool {
	for _, n := range Names {
		if n == name {
			return true
		}
	}
	return false
}

// Cache 把已校验的内核程序存在 <dir>/<内核>/<版本>/<架构>/，并记录 SHA-256。
type Cache struct{ Dir string }

type cacheDigestEntry struct {
	binFP  fileFingerprint
	shaFP  fileFingerprint
	digest string
}

var cacheDigests = struct {
	sync.RWMutex
	values map[string]cacheDigestEntry
}{values: make(map[string]cacheDigestEntry)}

func cacheDigestKey(bin, sha string) string { return bin + "\x00" + sha }

func clearCacheDigest(key string) {
	cacheDigests.Lock()
	delete(cacheDigests.values, key)
	cacheDigests.Unlock()
}

func clearCacheDigestPrefix(prefix string) {
	prefix += string(filepath.Separator)
	cacheDigests.Lock()
	for key := range cacheDigests.values {
		if strings.HasPrefix(key, prefix) {
			delete(cacheDigests.values, key)
		}
	}
	cacheDigests.Unlock()
}

func storeCacheDigest(key string, entry cacheDigestEntry) {
	cacheDigests.Lock()
	if len(cacheDigests.values) >= 512 {
		cacheDigests.values = make(map[string]cacheDigestEntry)
	}
	cacheDigests.values[key] = entry
	cacheDigests.Unlock()
}

func (c Cache) path(kernel, version, arch string) (string, error) {
	if !known(kernel) || !validVersion(version) || !safeArch.MatchString(arch) {
		return "", fmt.Errorf("invalid kernel reference %s %s %s", kernel, version, arch)
	}
	return filepath.Join(c.Dir, kernel, version, arch), nil
}

var cachePublishMutexes [64]sync.Mutex

type cachePublicationLock struct {
	slot int
	path string
}

func cachePublicationLockFor(dir string) cachePublicationLock {
	versionDir := filepath.Dir(dir)
	path := filepath.Join(filepath.Dir(versionDir), ".locks", filepath.Base(versionDir)+"-"+filepath.Base(dir))
	return cachePublicationLock{slot: int(crc32.ChecksumIEEE([]byte(strings.ToLower(filepath.Base(path)))) % uint32(len(cachePublishMutexes))), path: path}
}

func (c Cache) lockCachePublications(dirs ...string) (func(), error) {
	locks := make([]cachePublicationLock, 0, len(dirs))
	for _, dir := range dirs {
		locks = append(locks, cachePublicationLockFor(dir))
	}
	sort.Slice(locks, func(i, j int) bool {
		if locks[i].slot != locks[j].slot {
			return locks[i].slot < locks[j].slot
		}
		return locks[i].path < locks[j].path
	})
	owner, err := cacheOwnerFor(c.Dir)
	if err != nil {
		return nil, err
	}
	unlocks := make([]func(), 0, 2*len(locks))
	unlock := func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}
	prevSlot, prevPath := -1, ""
	for _, item := range locks {
		if item.path == prevPath {
			continue
		}
		if item.slot != prevSlot {
			mu := &cachePublishMutexes[item.slot]
			mu.Lock()
			unlocks = append(unlocks, mu.Unlock)
		}
		if err := owner.prepareLock(item.path); err != nil {
			unlock()
			return nil, err
		}
		unlockFile, err := lockfile.Acquire(item.path)
		if err != nil {
			unlock()
			return nil, err
		}
		unlocks = append(unlocks, unlockFile)
		prevSlot, prevPath = item.slot, item.path
	}
	return unlock, nil
}

// Put 保存程序并返回其 SHA-256；已存在同版本时覆盖。
func (c Cache) Put(kernel, version, arch string, binary []byte) (string, error) {
	dir, err := c.path(kernel, version, arch)
	if err != nil {
		return "", err
	}
	if len(binary) == 0 {
		return "", errors.New("empty kernel binary")
	}
	unlock, err := c.lockCachePublications(dir)
	if err != nil {
		return "", err
	}
	defer unlock()
	owner, err := cacheOwnerFor(c.Dir)
	if err != nil {
		return "", err
	}
	if err = owner.mkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	sum := sha256.Sum256(binary)
	digest := hex.EncodeToString(sum[:])
	bin := filepath.Join(dir, kernel)
	shaPath := filepath.Join(dir, "sha256")
	binTmp, err := writeCacheTemp(dir, kernel+"-*.new", binary, 0755, owner)
	if err != nil {
		return "", err
	}
	defer os.Remove(binTmp)
	shaTmp, err := writeCacheTemp(dir, "sha256-*.new", []byte(digest), 0644, owner)
	if err != nil {
		return "", err
	}
	defer os.Remove(shaTmp)
	clearCacheDigest(cacheDigestKey(bin, shaPath))
	if err = replaceCacheFile(binTmp, bin); err != nil {
		return "", err
	}
	if err = replaceCacheFile(shaTmp, shaPath); err != nil {
		return "", err
	}
	f, verified, err := c.openVerified(dir, kernel, version, arch)
	if err != nil {
		return "", err
	}
	return verified, f.Close()
}

func writeCacheTemp(dir, pattern string, data []byte, mode os.FileMode, owner cacheOwner) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	name := f.Name()
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = owner.apply(f)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

// Get 返回程序路径与摘要；文件内容与记录的摘要不一致时报错，不返回被篡改的程序。
func (c Cache) Get(kernel, version, arch string) (string, string, error) {
	dir, err := c.path(kernel, version, arch)
	if err != nil {
		return "", "", err
	}
	unlock, err := c.lockCachePublications(dir)
	if err != nil {
		return "", "", err
	}
	defer unlock()
	bin := filepath.Join(dir, kernel)
	shaPath := filepath.Join(dir, "sha256")
	binInfo, err := os.Lstat(bin)
	if err == nil && isRegularFile(binInfo) && binInfo.Size() > 0 {
		shaInfo, err := os.Lstat(shaPath)
		if err == nil && isRegularFile(shaInfo) {
			cacheDigests.RLock()
			entry, ok := cacheDigests.values[cacheDigestKey(bin, shaPath)]
			cacheDigests.RUnlock()
			if ok && entry.binFP == makeFileFingerprint(binInfo) && entry.shaFP == makeFileFingerprint(shaInfo) {
				if unchangedCacheFile(bin, binInfo) && unchangedCacheFile(shaPath, shaInfo) {
					return bin, entry.digest, nil
				}
			}
		}
	}
	f, digest, err := c.openVerified(dir, kernel, version, arch)
	if err != nil {
		return "", "", err
	}
	return f.Name(), digest, f.Close()
}

// Verify 绕过指纹缓存重新计算摘要，供分发与执行前的强校验边界使用。
func (c Cache) Verify(kernel, version, arch string) (string, string, error) {
	f, digest, err := c.OpenVerified(kernel, version, arch)
	if err != nil {
		return "", "", err
	}
	return f.Name(), digest, f.Close()
}

// OpenVerified returns the verified object at offset zero. The caller owns it.
func (c Cache) OpenVerified(kernel, version, arch string) (*os.File, string, error) {
	dir, err := c.path(kernel, version, arch)
	if err != nil {
		return nil, "", err
	}
	unlock, err := c.lockCachePublications(dir)
	if err != nil {
		return nil, "", err
	}
	defer unlock()
	return c.openVerified(dir, kernel, version, arch)
}

func (c Cache) openVerified(dir, kernel, version, arch string) (_ *os.File, _ string, err error) {
	bin := filepath.Join(dir, kernel)
	shaPath := filepath.Join(dir, "sha256")
	key := cacheDigestKey(bin, shaPath)
	defer func() {
		if err != nil {
			clearCacheDigest(key)
		}
	}()
	binInfo, err := os.Lstat(bin)
	if err != nil {
		return nil, "", fmt.Errorf("%s %s (%s) 尚未下载: %w", kernel, version, arch, err)
	}
	if !isRegularFile(binInfo) || binInfo.Size() == 0 {
		return nil, "", fmt.Errorf("%s %s (%s) 尚未下载", kernel, version, arch)
	}
	invalid := fmt.Errorf("%s %s 缓存校验失败", kernel, version)
	sha, shaInfo, err := openCacheFile(shaPath)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", invalid, err)
	}
	defer sha.Close()
	want, err := io.ReadAll(io.LimitReader(sha, 256))
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", invalid, err)
	}
	f, opened, err := openCacheFile(bin)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", invalid, err)
	}
	defer func() {
		if err != nil {
			_ = f.Close()
		}
	}()
	if !os.SameFile(opened, binInfo) || makeFileFingerprint(opened) != makeFileFingerprint(binInfo) {
		return nil, "", invalid
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return nil, "", err
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if shaInfo.Size() >= 256 || digest != strings.TrimSpace(string(want)) || !unchangedCacheFile(bin, opened) || !unchangedCacheFile(shaPath, shaInfo) {
		return nil, "", invalid
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, "", err
	}
	storeCacheDigest(key, cacheDigestEntry{binFP: makeFileFingerprint(opened), shaFP: makeFileFingerprint(shaInfo), digest: digest})
	return f, digest, nil
}

func unchangedCacheFile(path string, info os.FileInfo) bool {
	current, err := os.Lstat(path)
	return err == nil && isRegularFile(current) && os.SameFile(current, info) && makeFileFingerprint(current) == makeFileFingerprint(info)
}

// Remove 删除某版本全部架构的缓存。
func (c Cache) Remove(kernel, version string) error {
	amd64Dir, err := c.path(kernel, version, "amd64")
	if err != nil {
		return err
	}
	arm64Dir, _ := c.path(kernel, version, "arm64")
	unlockBoth, err := c.lockCachePublications(amd64Dir, arm64Dir)
	if err != nil {
		return err
	}
	defer unlockBoth()
	prefix := filepath.Join(c.Dir, kernel, version)
	err = os.RemoveAll(prefix)
	clearCacheDigestPrefix(prefix)
	return err
}

// RemoveArch 只移除未通过检查的程序，保留同版本其他架构的缓存。
func (c Cache) RemoveArch(kernel, version, arch string) error {
	dir, err := c.path(kernel, version, arch)
	if err != nil {
		return err
	}
	unlock, err := c.lockCachePublications(dir)
	if err != nil {
		return err
	}
	defer unlock()
	err = os.RemoveAll(dir)
	clearCacheDigestPrefix(dir)
	return err
}

// Versions 列出已缓存的版本（新到旧）。
func (c Cache) Versions(kernel, arch string) []string {
	entries, _ := os.ReadDir(filepath.Join(c.Dir, kernel))
	var out []string
	for _, e := range entries {
		if _, _, err := c.Get(kernel, e.Name(), arch); err == nil {
			out = append(out, e.Name())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		_, errI := ParseVersion(out[i])
		_, errJ := ParseVersion(out[j])
		if errI != nil || errJ != nil {
			if errI != nil && errJ != nil {
				return out[i] < out[j]
			}
			return errI == nil
		}
		if cmp, err := CompareVersionsStrict(out[i], out[j]); err == nil && cmp != 0 {
			return cmp > 0
		}
		return out[i] < out[j]
	})
	return out
}
