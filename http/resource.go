package fbhttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	fberrors "github.com/B3llo/the-filebrowser/errors"
	"github.com/B3llo/the-filebrowser/files"
	"github.com/B3llo/the-filebrowser/fileutils"
	"github.com/B3llo/the-filebrowser/grants"
	"github.com/B3llo/the-filebrowser/sources"
	"github.com/mholt/archives"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/spf13/afero"
)

// trashDir is the per-source trash directory. It is hidden from normal
// listings, searches, recursive walks, size calculations and archives, but
// stays directly accessible so the trash UI keeps working.
const trashDir = "/.Trash"

// isTrashPath reports whether p is the trash directory itself or lives under it.
func isTrashPath(p string) bool {
	return p == trashDir || strings.HasPrefix(p, trashDir+"/")
}

// hideTrash reports whether trash entries must be filtered out of a view
// rooted at rootPath. Views rooted inside the trash itself (the trash UI)
// keep their contents.
func hideTrash(rootPath string) bool {
	return !isTrashPath(path.Clean("/" + strings.TrimPrefix(rootPath, "/")))
}

// filterTrashItems drops trash entries from an expanded directory listing,
// keeping the dir/file counters consistent. Listings of the trash itself
// are left untouched.
func filterTrashItems(file *files.FileInfo, rootPath string) {
	if file == nil || file.Listing == nil || !file.IsDir || !hideTrash(rootPath) {
		return
	}
	kept := make([]*files.FileInfo, 0, len(file.Items))
	dirs, filesCount := 0, 0
	for _, item := range file.Items {
		if isTrashPath(item.Path) {
			log.Printf("[DEBUG] hiding trash entry from listing: %s", item.Path)
			continue
		}
		kept = append(kept, item)
		if item.IsDir {
			dirs++
		} else {
			filesCount++
		}
	}
	file.Items = kept
	file.NumDirs = dirs
	file.NumFiles = filesCount
}

var resourceGetHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	effPath := r.URL.Path
	if rel, _, ok := tryGrantScope(effPath, d, false); ok {
		effPath = rel
	}

	file, err := files.NewFileInfo(&files.FileOptions{
		Fs:          d.user.Fs,
		Path:        effPath,
		Modify:      d.user.Perm.Modify,
		Expand:      true,
		ReadHeader:  d.server.TypeDetectionByHeader,
		DeferEnrich: true,
		Checker:     d,
		Content:     d.user.Perm.Download,
	})
	if err != nil {
		return errToStatus(err), err
	}

	encoding := r.Header.Get("X-Encoding")
	if file.IsDir {
		q := r.URL.Query()
		sorting := d.user.Sorting
		if sortBy := q.Get("sort"); sortBy == "name" || sortBy == "size" || sortBy == "modified" {
			sorting.By = sortBy
		}
		if order := q.Get("order"); order == "asc" || order == "desc" {
			sorting.Asc = order == "asc"
		}

		offset := 0
		if rawOffset := q.Get("offset"); rawOffset != "" {
			if parsed, convErr := strconv.Atoi(rawOffset); convErr == nil && parsed > 0 {
				offset = parsed
			}
		}
		limit := 0
		if rawLimit := q.Get("limit"); rawLimit != "" {
			if parsed, convErr := strconv.Atoi(rawLimit); convErr == nil && parsed > 0 {
				const maxPageLimit = 2000
				if parsed > maxPageLimit {
					parsed = maxPageLimit
				}
				limit = parsed
			}
		}

		file.Sorting = sorting
		filterTrashItems(file, effPath)
		file.ApplySort()
		if limit > 0 {
			file.SliceListing(offset, limit)
		}
		if err := file.EnrichListing(d.server.TypeDetectionByHeader, false, offset); err != nil {
			return errToStatus(err), err
		}
		return renderJSON(w, r, file)
	} else if encoding == "true" {
		if !d.user.Perm.Download {
			return http.StatusAccepted, nil
		}
		if file.Type != "text" {
			return renderJSON(w, r, file)
		}

		f, err := d.user.Fs.Open(effPath)
		if err != nil {
			return errToStatus(err), err
		}
		defer f.Close()

		const maxInlineTextBytes = 10 << 20
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, err = io.CopyN(w, f, maxInlineTextBytes+1)
		if err != nil && !errors.Is(err, io.EOF) {
			return http.StatusInternalServerError, err
		}
		return 0, nil
	}

	if checksum := r.URL.Query().Get("checksum"); checksum != "" {
		err := file.ChecksumWithContext(r.Context(), checksum)
		if errors.Is(err, context.Canceled) {
			return 0, nil
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return http.StatusGatewayTimeout, err
		}
		if errors.Is(err, fberrors.ErrInvalidOption) {
			return http.StatusBadRequest, nil
		} else if err != nil {
			return http.StatusInternalServerError, err
		}

		// do not waste bandwidth if we just want the checksum
		file.Content = ""
	}

	return renderJSON(w, r, file)
})

func resourceDeleteHandler(fileCache FileCache) handleFunc {
	return withUser(func(_ http.ResponseWriter, r *http.Request, d *data) (int, error) {
		cleaned := cleanUserPath(r.URL.Path)
		if cleaned == "/" || !d.user.Perm.Delete {
			return http.StatusForbidden, nil
		}

		effPath := cleaned
		var g *grants.Grant
		if rel, gg, ok := tryGrantScope(effPath, d, false); ok {
			if status, allow := grantWriteStatus(gg); !allow {
				return status, nil
			}
			g = gg
			effPath = rel
		}

		file, err := files.NewFileInfo(&files.FileOptions{
			Fs:         d.user.Fs,
			Path:       effPath,
			Modify:     d.user.Perm.Modify,
			Expand:     false,
			ReadHeader: d.server.TypeDetectionByHeader,
			Checker:    d,
		})
		if err != nil {
			return errToStatus(err), err
		}

		// Cascades are tracked in owner coordinates: in a grant context the
		// deleted path belongs to the grant owner's scope.
		cascadePath, cascadeUser := file.Path, d.user.ID
		if g != nil {
			cascadePath, cascadeUser = grantOwnerPath(g, effPath), g.OwnerID
		}

		err = d.store.Share.DeleteWithPathPrefix(cascadePath, cascadeUser)
		if err != nil {
			log.Printf("WARNING: Error(s) occurred while deleting associated shares with file: %s", err)
		}
		if err := d.store.Grants.DeleteWithPathPrefix(cascadePath, cascadeUser); err != nil {
			log.Printf("WARNING: Error(s) occurred while deleting associated grants with file: %s", err)
		}

		// delete thumbnails
		err = delThumbs(r.Context(), fileCache, file)
		if err != nil {
			return errToStatus(err), err
		}

		err = d.RunHook(func() error {
			return d.user.Fs.RemoveAll(effPath)
		}, "delete", effPath, "", d.user)

		if err != nil {
			return errToStatus(err), err
		}

		invalidateUsageCache(d)
		return http.StatusNoContent, nil
	})
}

func resourcePostHandler(fileCache FileCache) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		effPath := r.URL.Path
		var activeGrant *grants.Grant
		if rel, gg, ok := tryGrantScope(effPath, d, true); ok {
			if status, allow := grantWriteStatus(gg); !allow {
				return status, nil
			}
			effPath = rel
			activeGrant = gg
		}

		if !d.user.Perm.Create || !d.Check(effPath) {
			return http.StatusForbidden, nil
		}

		// Directories creation on POST.
		if strings.HasSuffix(effPath, "/") {
			err := d.user.Fs.MkdirAll(effPath, d.settings.DirMode)
			if err == nil {
				invalidateUsageCache(d)
			}
			return errToStatus(err), err
		}

		var existingSize int64
		file, err := files.NewFileInfo(&files.FileOptions{
			Fs:         d.user.Fs,
			Path:       effPath,
			Modify:     d.user.Perm.Modify,
			Expand:     false,
			ReadHeader: d.server.TypeDetectionByHeader,
			Checker:    d,
		})
		if err == nil {
			if r.URL.Query().Get("override") != "true" {
				return http.StatusConflict, nil
			}

			// Permission for overwriting the file
			if !d.user.Perm.Modify {
				return http.StatusForbidden, nil
			}
			existingSize = file.Size
		}

		var quotaLimit int64 = -1
		if activeGrant == nil {
			rem, hasQuota, qErr := checkQuotaForUpload(r.Context(), r, d, existingSize, r.ContentLength)
			if qErr != nil {
				return errToStatus(qErr), qErr
			}
			if hasQuota {
				quotaLimit = rem
			}
		}

		if file != nil {
			err = delThumbs(r.Context(), fileCache, file)
			if err != nil {
				return errToStatus(err), err
			}
		}

		err = d.RunHook(func() error {
			info, writeErr := writeFile(d.user.Fs, effPath, r.Body, d.settings.FileMode, d.settings.DirMode, quotaLimit)
			if writeErr != nil {
				return writeErr
			}

			etag := fmt.Sprintf(`"%x%x"`, info.ModTime().UnixNano(), info.Size())
			w.Header().Set("ETag", etag)
			return nil
		}, "upload", effPath, "", d.user)

		if err != nil && existingSize == 0 {
			_ = d.user.Fs.RemoveAll(effPath)
		} else if err == nil {
			invalidateUsageCache(d)
		}

		return errToStatus(err), err
	})
}

var resourcePutHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	effPath := r.URL.Path
	var activeGrant *grants.Grant
	if rel, gg, ok := tryGrantScope(effPath, d, false); ok {
		if status, allow := grantWriteStatus(gg); !allow {
			return status, nil
		}
		effPath = rel
		activeGrant = gg
	}

	if !d.user.Perm.Modify || !d.Check(effPath) {
		return http.StatusForbidden, nil
	}

	// Only allow PUT for files.
	if strings.HasSuffix(effPath, "/") {
		return http.StatusMethodNotAllowed, nil
	}

	info, err := d.user.Fs.Stat(effPath)
	if err != nil {
		if os.IsNotExist(err) {
			return http.StatusNotFound, nil
		}
		return http.StatusInternalServerError, err
	}

	var quotaLimit int64 = -1
	if activeGrant == nil {
		rem, hasQuota, qErr := checkQuotaForUpload(r.Context(), r, d, info.Size(), r.ContentLength)
		if qErr != nil {
			return errToStatus(qErr), qErr
		}
		if hasQuota {
			quotaLimit = rem
		}
	}

	err = d.RunHook(func() error {
		writtenInfo, writeErr := writeFile(d.user.Fs, effPath, r.Body, d.settings.FileMode, d.settings.DirMode, quotaLimit)
		if writeErr != nil {
			return writeErr
		}

		etag := fmt.Sprintf(`"%x%x"`, writtenInfo.ModTime().UnixNano(), writtenInfo.Size())
		w.Header().Set("ETag", etag)
		return nil
	}, "save", effPath, "", d.user)

	if err == nil {
		invalidateUsageCache(d)
	}

	return errToStatus(err), err
})

func resourcePatchHandler(fileCache FileCache) handleFunc {
	return withUser(func(_ http.ResponseWriter, r *http.Request, d *data) (int, error) {
		src := path.Clean("/" + r.URL.Path)
		action := r.URL.Query().Get("action")

		// Grant scoping for the source (exact: these actions target existing paths).
		var srcGrant *grants.Grant
		if rel, gg, ok := tryGrantScope(src, d, false); ok {
			if status, allow := grantWriteStatus(gg); !allow {
				return status, nil
			}
			srcGrant = gg
			src = rel
			r.URL.Path = rel
		}

		// extract has no destination: it unpacks the archive alongside src.
		if action == "extract" {
			if src == "/" || !d.Check(src) {
				return http.StatusForbidden, nil
			}

			var quotaLimit int64 = -1
			if srcGrant == nil {
				rem, hasQuota, qErr := checkQuotaForUpload(r.Context(), r, d, 0, 0)
				if qErr != nil {
					return errToStatus(qErr), qErr
				}
				if hasQuota {
					quotaLimit = rem
				}
			}

			err := d.RunHook(func() error {
				return patchAction(r.Context(), action, src, "", d, fileCache, quotaLimit)
			}, action, src, "", d.user)

			if err == nil {
				invalidateUsageCache(d)
			}

			return errToStatus(err), err
		}

		dst := r.URL.Query().Get("destination")
		dst, err := url.QueryUnescape(dst)
		if err != nil {
			return errToStatus(err), err
		}
		dst = path.Clean("/" + dst)

		if srcGrant != nil {
			// In a grant context the destination must stay inside the same
			// grant (addressed in owner coordinates, like the source was).
			// Cross-scope copies are rejected.
			if dst != srcGrant.Path && !strings.HasPrefix(dst, srcGrant.Path+"/") {
				return http.StatusForbidden, nil
			}
			dst = strings.TrimPrefix(dst, srcGrant.Path)
			if dst == "" {
				dst = "/"
			}
			q := r.URL.Query()
			q.Set("destination", dst)
			r.URL.RawQuery = q.Encode()
		} else if _, statErr := d.user.Fs.Stat(dst); statErr != nil {
			if _, pErr := d.user.Fs.Stat(path.Dir(dst)); pErr != nil {
				// The destination only resolves inside a grant scope:
				// cross-scope copies are rejected.
				if gg, owner := matchGrant(dst, d); gg != nil {
					if _, serr := owner.Fs.Stat(dst); serr == nil {
						return http.StatusForbidden, nil
					}
					if _, serr := owner.Fs.Stat(path.Dir(dst)); serr == nil {
						return http.StatusForbidden, nil
					}
				}
			}
		}
		if !d.Check(src) || !d.Check(dst) {
			return http.StatusForbidden, nil
		}
		if dst == "/" || src == "/" {
			return http.StatusForbidden, nil
		}

		err = checkParent(src, dst)
		if err != nil {
			return http.StatusBadRequest, err
		}

		srcInfo, _ := d.user.Fs.Stat(src)
		dstInfo, _ := d.user.Fs.Stat(dst)
		same := os.SameFile(srcInfo, dstInfo)

		if action != "rename" || !same {
			override := r.URL.Query().Get("override") == "true"
			rename := r.URL.Query().Get("rename") == "true"
			if !override && !rename {
				if _, err = d.user.Fs.Stat(dst); err == nil {
					return http.StatusConflict, nil
				}
			}
			if rename {
				dst = addVersionSuffix(dst, d.user.Fs)
			}

			if override && !d.user.Perm.Modify {
				return http.StatusForbidden, nil
			}
		}

		if action == "copy" && srcGrant == nil {
			var srcSize int64
			if srcInfo != nil {
				if srcInfo.IsDir() {
					s, sErr := computeScopeUsedSize(r.Context(), d, src)
					if sErr != nil {
						return errToStatus(sErr), sErr
					}
					srcSize = s
				} else {
					srcSize = srcInfo.Size()
				}
			}
			var existingDstSize int64
			if dstInfo != nil && !dstInfo.IsDir() {
				existingDstSize = dstInfo.Size()
			}
			if _, _, qErr := checkQuotaForUpload(r.Context(), r, d, existingDstSize, srcSize); qErr != nil {
				return errToStatus(qErr), qErr
			}
		}

		err = d.RunHook(func() error {
			return patchAction(r.Context(), action, src, dst, d, fileCache, -1)
		}, action, src, dst, d.user)

		if err == nil {
			invalidateUsageCache(d)
		}

		return errToStatus(err), err
	})
}

func checkParent(src, dst string) error {
	rel, err := filepath.Rel(src, dst)
	if err != nil {
		return err
	}

	rel = filepath.ToSlash(rel)
	if !strings.HasPrefix(rel, "../") && rel != ".." && rel != "." {
		return fberrors.ErrSourceIsParent
	}

	return nil
}

func addVersionSuffix(source string, afs afero.Fs) string {
	counter := 1
	dir, name := path.Split(source)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)

	for {
		if _, err := afs.Stat(source); err != nil {
			break
		}
		renamed := fmt.Sprintf("%s(%d)%s", base, counter, ext)
		source = path.Join(dir, renamed)
		counter++
	}

	return source
}

func writeFile(afs afero.Fs, dst string, in io.Reader, fileMode, dirMode fs.FileMode, quotaLimit int64) (os.FileInfo, error) {
	dir, _ := path.Split(dst)
	err := afs.MkdirAll(dir, dirMode)
	if err != nil {
		return nil, err
	}

	// Preserve in-scope symlinks by writing directly when dst is a symlink;
	// otherwise stage into a sibling temp file and rename atomically so failed
	// writes, quota overflows, or chown errors never truncate or corrupt dst.
	targetPath := dst
	useTemp := true
	if lstater, ok := afs.(afero.Lstater); ok {
		if linfo, _, lerr := lstater.LstatIfPossible(dst); lerr == nil && files.IsSymlink(linfo.Mode()) {
			useTemp = false
		}
	}

	var file afero.File
	if useTemp {
		cleanDir := path.Clean("/" + dir)
		for attempt := 0; attempt < 4; attempt++ {
			candidate := path.Join(cleanDir, ".fb-tmp-"+randomTempSuffix())
			f, oerr := afs.OpenFile(candidate, os.O_RDWR|os.O_CREATE|os.O_EXCL, fileMode)
			if oerr == nil {
				targetPath = candidate
				file = f
				break
			}
			if !os.IsExist(oerr) {
				return nil, oerr
			}
		}
		if file == nil {
			return nil, fmt.Errorf("could not allocate temporary upload file")
		}
	} else {
		f, oerr := afs.OpenFile(dst, os.O_RDWR|os.O_CREATE|os.O_TRUNC, fileMode)
		if oerr != nil {
			return nil, oerr
		}
		file = f
	}

	cleaned := false
	cleanupTemp := func() {
		if useTemp && !cleaned {
			cleaned = true
			_ = file.Close()
			_ = afs.Remove(targetPath)
		}
	}
	defer cleanupTemp()

	// P1: global upload ceiling (10GB). The HTTP layer cannot use
	// http.MaxBytesReader here (no w/r in scope), so enforce with a
	// LimitReader CopyN cap: read at most max+1 bytes and reject overflow.
	const maxUploadSize int64 = 10 << 30 // 10GB
	limit := maxUploadSize
	quotaBounded := false
	if quotaLimit >= 0 && quotaLimit < limit {
		limit = quotaLimit
		quotaBounded = true
	}

	n, err := io.Copy(file, io.LimitReader(in, limit+1))
	if err != nil {
		return nil, err
	}
	if n > limit {
		if quotaBounded {
			return nil, fberrors.ErrStorageQuotaExceeded
		}
		return nil, fmt.Errorf("upload exceeds maximum size of %d bytes", maxUploadSize)
	}

	// Sync the file to ensure all data is written to storage
	// to prevent file corruption.
	if err := file.Sync(); err != nil {
		return nil, err
	}

	if err := file.Close(); err != nil {
		return nil, err
	}

	if useTemp {
		if err := afs.Rename(targetPath, dst); err != nil {
			return nil, err
		}
		cleaned = true
	}

	info, err := afs.Stat(dst)
	if err != nil {
		return nil, err
	}

	return info, nil
}

func delThumbs(ctx context.Context, fileCache FileCache, file *files.FileInfo) error {
	for _, previewSizeName := range PreviewSizeNames() {
		size, _ := ParsePreviewSize(previewSizeName)
		if err := fileCache.Delete(ctx, previewCacheKey(file, size)); err != nil {
			return err
		}
	}

	return nil
}

func patchAction(ctx context.Context, action, src, dst string, d *data, fileCache FileCache, quotaLimit int64) error {
	switch action {
	case "copy":
		if !d.user.Perm.Create {
			return fberrors.ErrPermissionDenied
		}

		return fileutils.Copy(d.user.Fs, src, dst, d.settings.FileMode, d.settings.DirMode)
	case "extract":
		if !d.user.Perm.Modify && !d.user.Perm.Create {
			return fberrors.ErrPermissionDenied
		}
		return extractArchive(d.user.Fs, src, d.settings.FileMode, d.settings.DirMode, quotaLimit)
	case "rename":
		if !d.user.Perm.Rename {
			return fberrors.ErrPermissionDenied
		}
		src = path.Clean("/" + src)
		dst = path.Clean("/" + dst)

		file, err := files.NewFileInfo(&files.FileOptions{
			Fs:         d.user.Fs,
			Path:       src,
			Modify:     d.user.Perm.Modify,
			Expand:     false,
			ReadHeader: false,
			Checker:    d,
		})
		if err != nil {
			return err
		}

		// delete thumbnails
		err = delThumbs(ctx, fileCache, file)
		if err != nil {
			return err
		}

		return fileutils.MoveFile(d.user.Fs, src, dst, d.settings.FileMode, d.settings.DirMode)
	default:
		return fmt.Errorf("unsupported action %s: %w", action, fberrors.ErrInvalidRequestParams)
	}
}

// extractArchive extracts a supported archive file (zip, tar, etc.) into the
// same directory the archive lives in. It uses mholt/archives for format
// detection and extraction.
func extractArchive(afs afero.Fs, src string, fileMode, dirMode os.FileMode, quotaLimit int64) error {
	file, err := afs.Open(src)
	if err != nil {
		return err
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return err
	}

	// Identify the archive format from the filename and stream.
	// afero.File implements io.ReadAt, io.Seeker, io.Reader, so we can
	// use the file directly as a ReaderAtSeeker.
	format, _, err := archives.Identify(context.Background(), stat.Name(), file)
	if err != nil {
		return fmt.Errorf("unsupported archive format: %w", err)
	}

	extractor, ok := format.(archives.Extractor)
	if !ok {
		return fmt.Errorf("format does not support extraction")
	}

	file.Seek(0, io.SeekStart) //nolint: errcheck

	dstDir := path.Clean(path.Dir(src))
	var extractedTotal int64

	return extractor.Extract(context.Background(), file, func(_ context.Context, info archives.FileInfo) error {
		if info.LinkTarget != "" || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to extract link entry: %q", info.NameInArchive)
		}

		raw := info.NameInArchive
		if strings.HasPrefix(raw, "/") {
			return fmt.Errorf("illegal file path in archive: %q", raw)
		}
		for _, seg := range strings.Split(raw, "/") {
			if seg == ".." {
				return fmt.Errorf("illegal file path in archive: %q", raw)
			}
		}

		name := path.Clean(raw)
		if name == "." || name == "" {
			return nil
		}

		destPath := path.Join(dstDir, name)
		if rel, err := filepath.Rel(dstDir, destPath); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("illegal file path in archive: %q", raw)
		}

		if info.IsDir() {
			return afs.MkdirAll(destPath, dirMode)
		}

		parentDir := path.Dir(destPath)
		if err := afs.MkdirAll(parentDir, dirMode); err != nil {
			return err
		}

		srcContent, err := info.Open()
		if err != nil {
			return err
		}
		defer srcContent.Close()

		dstFile, err := afs.OpenFile(destPath, os.O_RDWR|os.O_CREATE|os.O_TRUNC, fileMode)
		if err != nil {
			return err
		}
		defer dstFile.Close()

		if quotaLimit >= 0 {
			qw := &quotaWriter{
				w:         dstFile,
				remaining: quotaLimit - extractedTotal,
				hasQuota:  true,
			}
			n, copyErr := io.Copy(qw, srcContent)
			extractedTotal += n
			if copyErr != nil {
				_ = dstFile.Close()
				_ = afs.Remove(destPath)
				return copyErr
			}
			return dstFile.Close()
		}

		if _, err = io.Copy(dstFile, srcContent); err != nil {
			_ = dstFile.Close()
			_ = afs.Remove(destPath)
			return err
		}
		return dstFile.Close()
	})
}

// Guards for expensive tree walks: cap per-request entries, bound wall time,
// and expose basic offset/limit pagination. Frontend callers that omit the
// query params keep receiving a plain JSON array (truncated at the cap).
const (
	maxRecursiveEntries  = 10000
	maxDirSizeEntries    = 10000
	recursiveWalkTimeout = 30 * time.Second
	dirSizeWalkTimeout   = 30 * time.Second
)

var errWalkPageFilled = errors.New("page filled")

// parseOffsetLimit parses ?offset=&limit= for the recursive listing.
// limit <= 0 means "no explicit limit" (caller caps to maxRecursiveEntries).
func parseOffsetLimit(r *http.Request) (offset, limit int, err error) {
	q := r.URL.Query()
	if s := q.Get("offset"); s != "" {
		offset, err = strconv.Atoi(s)
		if err != nil || offset < 0 {
			return 0, 0, fmt.Errorf("invalid offset: %w", fberrors.ErrInvalidRequestParams)
		}
	}
	if s := q.Get("limit"); s != "" {
		limit, err = strconv.Atoi(s)
		if err != nil || limit < 0 {
			return 0, 0, fmt.Errorf("invalid limit: %w", fberrors.ErrInvalidRequestParams)
		}
	}
	if limit <= 0 || limit > maxRecursiveEntries {
		limit = maxRecursiveEntries
	}
	return offset, limit, nil
}

// RecursiveEntry is a single file/directory entry returned by the recursive listing endpoint.
type RecursiveEntry struct {
	Path    string    `json:"path"`
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modified"`
	IsDir   bool      `json:"isDir"`
}

// resourceGetRecursiveHandler returns a flat list of every file and directory
// under the requested path, walking the tree recursively on the server side
// so the client only needs a single HTTP call.
var resourceGetRecursiveHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	rootPath := r.URL.Path
	if rootPath == "" {
		rootPath = "/"
	}
	if rel, _, ok := tryGrantScope(rootPath, d, false); ok {
		rootPath = rel
	}

	// Make sure the root itself exists and is a directory.
	info, err := d.user.Fs.Stat(rootPath)
	if err != nil {
		return errToStatus(err), err
	}
	if !info.IsDir() {
		return http.StatusBadRequest, fmt.Errorf("path is not a directory")
	}

	offset, limit, err := parseOffsetLimit(r)
	if err != nil {
		return http.StatusBadRequest, err
	}
	paginated := r.URL.Query().Get("offset") != "" || r.URL.Query().Get("limit") != ""

	// Timeout per request + abort on client disconnect.
	ctx, cancel := context.WithTimeout(r.Context(), recursiveWalkTimeout)
	defer cancel()

	entries := make([]RecursiveEntry, 0, min(limit, 1024))

	var matched int64
	// The flat trash view walks the trash itself; every other recursive
	// listing skips it.
	skipTrash := hideTrash(rootPath)
	err = afero.Walk(d.user.Fs, rootPath, func(fPath string, info os.FileInfo, err error) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if err != nil {
			return nil // skip entries we cannot read
		}

		// Skip the root directory itself.
		if fPath == rootPath {
			return nil
		}

		if skipTrash && isTrashPath(fPath) {
			log.Printf("[DEBUG] skipping trash path in recursive listing: %s", fPath)
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		// Respect user rules.
		if !d.Check(fPath) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if matched < int64(offset) {
			matched++
			return nil
		}
		matched++

		if len(entries) >= limit {
			return errWalkPageFilled
		}

		entries = append(entries, RecursiveEntry{
			Path:    fPath,
			Name:    info.Name(),
			Size:    info.Size(),
			ModTime: info.ModTime(),
			IsDir:   info.IsDir(),
		})
		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, errWalkPageFilled):
			// Page filled: not an error, stop the walk early.
		case errors.Is(err, context.DeadlineExceeded) || ctx.Err() == context.DeadlineExceeded:
			return http.StatusGatewayTimeout, fmt.Errorf("recursive listing timed out")
		case errors.Is(err, context.Canceled) || ctx.Err() == context.Canceled:
			return 0, nil
		default:
			return http.StatusInternalServerError, err
		}
	}
	if ctx.Err() == context.DeadlineExceeded {
		return http.StatusGatewayTimeout, fmt.Errorf("recursive listing timed out")
	}
	if ctx.Err() == context.Canceled {
		return 0, nil
	}

	if !paginated && len(entries) >= maxRecursiveEntries {
		w.Header().Set("X-Truncated", "true")
		log.Printf("WARNING: recursive listing of %q truncated at %d entries", rootPath, maxRecursiveEntries)
	}

	return renderJSON(w, r, entries)
})

type DiskUsageResponse struct {
	Total         uint64 `json:"total"`
	Used          uint64 `json:"used"`
	Quota         uint64 `json:"quota"`
	HasQuota      bool   `json:"hasQuota"`
	ServerTotal   uint64 `json:"serverTotal,omitempty"`
	ServerUsed    uint64 `json:"serverUsed,omitempty"`
	HasServerDisk bool   `json:"hasServerDisk,omitempty"`
}

// effectiveQuota resolves the byte quota for the current request:
// active source quota > user quota > server flag/env quota > global settings quota.
// Returns 0 when no quota is configured.
func effectiveQuota(r *http.Request, d *data) uint64 {
	if srcID := activeSourceID(r); srcID != sources.ImplicitSourceID && userCanAccessSource(d.user, srcID) {
		if src, err := d.store.Sources.Get(srcID); err == nil && src.Quota > 0 {
			return src.Quota
		}
	}
	if d.user != nil {
		if d.user.QuotaUnlimited {
			return 0
		}
		if d.user.Quota > 0 {
			return d.user.Quota
		}
	}
	if d.server != nil && d.server.StorageQuota > 0 {
		return d.server.StorageQuota
	}
	if d.settings != nil && d.settings.StorageQuota > 0 {
		return d.settings.StorageQuota
	}
	return 0
}

// checkQuotaForUpload verifies whether adding incomingSize bytes (replacing
// existingSize bytes in the same scope) fits within the active storage quota.
func checkQuotaForUpload(ctx context.Context, r *http.Request, d *data, existingSize, incomingSize int64) (remaining int64, hasQuota bool, err error) {
	quota := effectiveQuota(r, d)
	if quota == 0 {
		return 0, false, nil
	}

	used, err := computeScopeUsedSize(ctx, d, "/")
	if err != nil {
		return 0, true, err
	}

	netUsed := used - existingSize
	if netUsed < 0 {
		netUsed = 0
	}

	var quotaInt int64
	if quota > math.MaxInt64 {
		quotaInt = math.MaxInt64
	} else {
		quotaInt = int64(quota)
	}

	remaining = quotaInt - netUsed
	if remaining < 0 {
		remaining = 0
	}
	if incomingSize > remaining || (incomingSize < 0 && remaining == 0) {
		return 0, true, fberrors.ErrStorageQuotaExceeded
	}
	return remaining, true, nil
}

var diskUsage = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	rootPath := r.URL.Path
	if rootPath == "" {
		rootPath = "/"
	}
	if rel, _, ok := tryGrantScope(rootPath, d, false); ok {
		rootPath = rel
	}

	var used int64
	info, err := d.user.Fs.Stat(rootPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return errToStatus(err), err
		}
	} else if !info.IsDir() {
		return renderJSON(w, r, &DiskUsageResponse{})
	} else {
		used, err = computeScopeUsedSize(r.Context(), d, rootPath)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return 0, nil
			}
			return errToStatus(err), err
		}
	}

	quota := effectiveQuota(r, d)
	resp := &DiskUsageResponse{
		Used:     uint64(used),
		Quota:    quota,
		HasQuota: quota > 0,
	}
	if quota > 0 {
		resp.Total = quota
	}

	// Admins also receive the underlying server disk capacity/usage so their
	// view never falls back to "Unlimited" and shows real server disk headroom.
	if d.user != nil && d.user.Perm.Admin {
		if file, fErr := files.NewFileInfo(&files.FileOptions{
			Fs:         d.user.Fs,
			Path:       rootPath,
			Modify:     d.user.Perm.Modify,
			Expand:     false,
			ReadHeader: false,
			Checker:    d,
			Content:    false,
		}); fErr == nil {
			if fPath := file.RealPath(); fPath != "" {
				if du, dErr := disk.UsageWithContext(r.Context(), fPath); dErr == nil && du != nil && du.Total > 0 {
					resp.ServerTotal = du.Total
					resp.ServerUsed = du.Used
					resp.HasServerDisk = true
					if !resp.HasQuota {
						resp.Total = du.Total
					}
				}
			}
		}
	}

	return renderJSON(w, r, resp)
})

// DirSizeResponse is the JSON payload for the directory size endpoint.
type DirSizeResponse struct {
	Size int64 `json:"size"`
}

// walkDirSize recursively sums non-directory file sizes under rootPath within
// the scoped filesystem, respecting trash hiding, access rules, timeout, and
// entry-count bounds.
func walkDirSize(ctx context.Context, afs afero.Fs, rootPath string, check func(string) bool) (int64, int, error) {
	walkCtx, cancel := context.WithTimeout(ctx, dirSizeWalkTimeout)
	defer cancel()

	var totalSize int64
	var visited int64

	// Dir sizes exclude the trash, unless the walk is rooted inside it.
	skipTrash := hideTrash(rootPath)
	err := afero.Walk(afs, rootPath, func(fPath string, info os.FileInfo, err error) error {
		select {
		case <-walkCtx.Done():
			return walkCtx.Err()
		default:
		}
		if err != nil {
			return nil // skip entries we cannot read
		}

		if skipTrash && isTrashPath(fPath) && fPath != rootPath {
			log.Printf("[DEBUG] skipping trash path in dirsize: %s", fPath)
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
			visited++
			if visited > maxDirSizeEntries {
				return fmt.Errorf("directory too large (>%d entries): %w", maxDirSizeEntries, fberrors.ErrInvalidRequestParams)
			}
			totalSize += info.Size()
		}
		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded) || walkCtx.Err() == context.DeadlineExceeded:
			return 0, http.StatusGatewayTimeout, fmt.Errorf("dirsize timed out")
		case errors.Is(err, context.Canceled) || walkCtx.Err() == context.Canceled:
			return 0, 0, err
		}
		if errors.Is(err, fberrors.ErrInvalidRequestParams) {
			return 0, http.StatusRequestEntityTooLarge, err
		}
		return 0, http.StatusInternalServerError, err
	}
	if walkCtx.Err() == context.DeadlineExceeded {
		return 0, http.StatusGatewayTimeout, fmt.Errorf("dirsize timed out")
	}
	if walkCtx.Err() == context.Canceled {
		return 0, 0, walkCtx.Err()
	}

	return totalSize, http.StatusOK, nil
}

// resourceDirSizeHandler walks the directory tree rooted at the request path
// and returns the total recursive size of all files within it.
var resourceDirSizeHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	rootPath := r.URL.Path
	if rootPath == "" {
		rootPath = "/"
	}
	if rel, _, ok := tryGrantScope(rootPath, d, false); ok {
		rootPath = rel
	}

	info, err := d.user.Fs.Stat(rootPath)
	if err != nil {
		return errToStatus(err), err
	}
	if !info.IsDir() {
		return http.StatusBadRequest, fmt.Errorf("path is not a directory")
	}

	totalSize, status, err := walkDirSize(r.Context(), d.user.Fs, rootPath, d.Check)
	if err != nil {
		if status == 0 {
			return 0, nil
		}
		return status, err
	}

	return renderJSON(w, r, &DirSizeResponse{Size: totalSize})
})
