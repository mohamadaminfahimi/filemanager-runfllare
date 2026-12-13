package fbhttp

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/B3llo/the-filebrowser/files"
	"github.com/spf13/afero"
)

const usageCacheTTL = 30 * time.Second

type usageCacheEntry struct {
	size      int64
	expiresAt time.Time
}

type usageFlight struct {
	done chan struct{}
	size int64
	err  error
}

type usageSizeCache struct {
	mu      sync.Mutex
	entries map[string]usageCacheEntry
	flights map[string]*usageFlight
}

var scopeUsageCache = &usageSizeCache{
	entries: make(map[string]usageCacheEntry),
	flights: make(map[string]*usageFlight),
}

func (c *usageSizeCache) getOrCompute(key string, fn func() (int64, error)) (int64, error) {
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && time.Now().Before(e.expiresAt) {
		c.mu.Unlock()
		return e.size, nil
	}
	if fl, ok := c.flights[key]; ok {
		c.mu.Unlock()
		<-fl.done
		return fl.size, fl.err
	}
	fl := &usageFlight{done: make(chan struct{})}
	c.flights[key] = fl
	c.mu.Unlock()

	size, err := fn()

	c.mu.Lock()
	delete(c.flights, key)
	if err == nil {
		c.entries[key] = usageCacheEntry{
			size:      size,
			expiresAt: time.Now().Add(usageCacheTTL),
		}
	}
	fl.size = size
	fl.err = err
	close(fl.done)
	c.mu.Unlock()

	return size, err
}

// invalidate removes cached sizes whose real root overlaps with targetRoot
// (same directory, parent, or child) so mutations reflect immediately.
func (c *usageSizeCache) invalidate(targetRoot string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if targetRoot == "" {
		clear(c.entries)
		return
	}
	cleanTarget := filepath.Clean(targetRoot)
	for key := range c.entries {
		cachedRoot, _, _ := strings.Cut(key, "\x00")
		if cachedRoot == "" ||
			cachedRoot == cleanTarget ||
			strings.HasPrefix(cachedRoot, cleanTarget+string(filepath.Separator)) ||
			strings.HasPrefix(cleanTarget, cachedRoot+string(filepath.Separator)) {
			delete(c.entries, key)
		}
	}
}

func usageCacheKey(d *data, realRoot, rootPath string) string {
	var userID, ownerID uint
	var hideDot bool
	if d.user != nil {
		userID = d.user.ID
		hideDot = d.user.HideDotfiles
	}
	if d.grantOwner != nil {
		ownerID = d.grantOwner.ID
	}
	return fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%t", filepath.Clean(realRoot), rootPath, userID, ownerID, hideDot)
}

func invalidateUsageCache(d *data) {
	if d == nil || d.user == nil || d.user.Fs == nil {
		return
	}
	if sfs, ok := files.UnwrapOwnership(d.user.Fs).(*files.ScopedFs); ok {
		if realRoot, err := sfs.RealPath("/"); err == nil {
			scopeUsageCache.invalidate(realRoot)
			return
		}
	}
	scopeUsageCache.invalidate("")
}

// computeScopeUsedSize returns the recursive size of rootPath within d.user.Fs,
// using an in-memory TTL + singleflight cache and fast filepath.WalkDir when
// backed by a local ScopedFs.
func computeScopeUsedSize(ctx context.Context, d *data, rootPath string) (int64, error) {
	if sfs, ok := files.UnwrapOwnership(d.user.Fs).(*files.ScopedFs); ok {
		realRoot, err := sfs.RealPath(rootPath)
		if err == nil {
			key := usageCacheKey(d, realRoot, rootPath)
			return scopeUsageCache.getOrCompute(key, func() (int64, error) {
				return walkRealDirSize(ctx, realRoot, rootPath, d.Check)
			})
		}
	}

	key := usageCacheKey(d, fmt.Sprintf("fs:%p", d.user.Fs), rootPath)
	return scopeUsageCache.getOrCompute(key, func() (int64, error) {
		size, _, err := walkDirSizeUncapped(ctx, d.user.Fs, rootPath, d.Check)
		return size, err
	})
}

// walkRealDirSize uses filepath.WalkDir (os.ReadDir) so directories aren't
// unnecessarily stat'd and symlinks are skipped safely. On walk timeout it
// returns the accumulated partial size instead of failing with an error.
func walkRealDirSize(ctx context.Context, realRoot, scopedRoot string, check func(string) bool) (int64, error) {
	walkCtx, cancel := context.WithTimeout(ctx, dirSizeWalkTimeout)
	defer cancel()

	var totalSize int64
	skipTrash := hideTrash(scopedRoot)
	normRoot := path.Clean("/" + strings.TrimPrefix(scopedRoot, "/"))

	err := filepath.WalkDir(realRoot, func(osPath string, entry fs.DirEntry, walkErr error) error {
		select {
		case <-walkCtx.Done():
			return walkCtx.Err()
		default:
		}
		if walkErr != nil {
			return nil
		}

		// Never follow symbolic links.
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}

		rel, rErr := filepath.Rel(realRoot, osPath)
		if rErr != nil {
			return nil
		}
		var scopedPath string
		if rel == "." {
			scopedPath = normRoot
		} else {
			scopedPath = path.Join(normRoot, filepath.ToSlash(rel))
		}

		if skipTrash && isTrashPath(scopedPath) && scopedPath != normRoot {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if check != nil && !check(scopedPath) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if !entry.IsDir() {
			info, infoErr := entry.Info()
			if infoErr == nil {
				totalSize += info.Size()
			}
		}
		return nil
	})
	if err != nil {
		if ctx.Err() == context.Canceled {
			return 0, ctx.Err()
		}
		if walkCtx.Err() == context.DeadlineExceeded {
			log.Printf("[WARN] scope size walk timed out for %q, returning partial size %d", realRoot, totalSize)
			return totalSize, nil
		}
		return totalSize, err
	}
	return totalSize, nil
}

// walkDirSizeUncapped falls back to afero.Walk for non-local filesystems (e.g.
// MemMapFs in tests or FollowExternalSymlinks).
func walkDirSizeUncapped(ctx context.Context, afs afero.Fs, rootPath string, check func(string) bool) (int64, int, error) {
	walkCtx, cancel := context.WithTimeout(ctx, dirSizeWalkTimeout)
	defer cancel()

	var totalSize int64
	skipTrash := hideTrash(rootPath)
	err := afero.Walk(afs, rootPath, func(fPath string, info os.FileInfo, err error) error {
		select {
		case <-walkCtx.Done():
			return walkCtx.Err()
		default:
		}
		if err != nil {
			return nil
		}
		if skipTrash && isTrashPath(fPath) && fPath != rootPath {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if check != nil && !check(fPath) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.IsDir() {
			totalSize += info.Size()
		}
		return nil
	})
	if err != nil {
		if ctx.Err() == context.Canceled {
			return 0, 0, ctx.Err()
		}
		if walkCtx.Err() == context.DeadlineExceeded {
			return totalSize, 0, nil
		}
		return 0, 500, err
	}
	return totalSize, 200, nil
}
