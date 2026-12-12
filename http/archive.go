package fbhttp

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	fberrors "github.com/B3llo/the-filebrowser/errors"
	"github.com/B3llo/the-filebrowser/fileutils"
	"github.com/B3llo/the-filebrowser/grants"
	"github.com/mholt/archives"
)

type archiveRequest struct {
	Paths     []string `json:"paths"`
	Name      string   `json:"name"`
	Format    string   `json:"format"`
	Overwrite bool     `json:"overwrite"`
}

type archiveResponse struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type quotaWriter struct {
	w         io.Writer
	written   int64
	remaining int64
	hasQuota  bool
}

func (q *quotaWriter) Write(p []byte) (int, error) {
	if q.hasQuota && q.written+int64(len(p)) > q.remaining {
		return 0, fberrors.ErrStorageQuotaExceeded
	}
	n, err := q.w.Write(p)
	q.written += int64(n)
	return n, err
}

func randomTempSuffix() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "tmp"
	}
	return hex.EncodeToString(b[:])
}

// resourceArchiveHandler creates an archive file inside the target directory
// from one or more selected files/directories within the user's scope.
var resourceArchiveHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req archiveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return http.StatusBadRequest, err
	}

	if len(req.Paths) == 0 {
		return http.StatusBadRequest, fmt.Errorf("paths must not be empty: %w", fberrors.ErrInvalidRequestParams)
	}

	baseDir := path.Clean("/" + r.URL.Path)
	var activeGrant *grants.Grant
	if rel, gg, ok := tryGrantScope(baseDir, d, false); ok {
		if status, allow := grantWriteStatus(gg); !allow {
			return status, nil
		}
		activeGrant = gg
		baseDir = rel
	}

	if !d.user.Perm.Create || !d.Check(baseDir) {
		return http.StatusForbidden, nil
	}

	baseInfo, err := d.user.Fs.Stat(baseDir)
	if err != nil {
		return errToStatus(err), err
	}
	if !baseInfo.IsDir() {
		return http.StatusBadRequest, fmt.Errorf("destination is not a directory: %w", fberrors.ErrInvalidRequestParams)
	}

	ext, archiver, err := parseArchiveAlgorithm(req.Format)
	if err != nil {
		return http.StatusBadRequest, fmt.Errorf("%w: %w", err, fberrors.ErrInvalidRequestParams)
	}

	name := strings.TrimSpace(req.Name)
	if strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
		return http.StatusBadRequest, fmt.Errorf("invalid archive name: %w", fberrors.ErrInvalidRequestParams)
	}
	if name == "" {
		name = "archive"
	}
	if !strings.HasSuffix(strings.ToLower(name), ext) {
		name += ext
	}

	dst := path.Join(baseDir, name)
	if !d.Check(dst) {
		return http.StatusForbidden, nil
	}

	var existingSize int64
	if dstInfo, statErr := d.user.Fs.Stat(dst); statErr == nil {
		if dstInfo.IsDir() {
			return http.StatusConflict, nil
		}
		if !req.Overwrite {
			return http.StatusConflict, nil
		}
		if !d.user.Perm.Modify {
			return http.StatusForbidden, nil
		}
		existingSize = dstInfo.Size()
	}

	cleanedPaths := make([]string, 0, len(req.Paths))
	for _, rawP := range req.Paths {
		if unescaped, uErr := url.PathUnescape(rawP); uErr == nil {
			rawP = unescaped
		}
		p := path.Clean("/" + rawP)
		if activeGrant != nil {
			if p != activeGrant.Path && !strings.HasPrefix(p, activeGrant.Path+"/") {
				return http.StatusForbidden, nil
			}
			p = strings.TrimPrefix(p, activeGrant.Path)
			if p == "" {
				p = "/"
			}
			p = path.Clean("/" + p)
		}
		if p == "/" || !d.Check(p) {
			return http.StatusForbidden, nil
		}
		if _, statErr := d.user.Fs.Stat(p); statErr != nil {
			return errToStatus(statErr), statErr
		}
		cleanedPaths = append(cleanedPaths, p)
	}

	var rem int64
	var hasQuota bool
	if activeGrant == nil {
		var qErr error
		rem, hasQuota, qErr = checkQuotaForUpload(r.Context(), r, d, existingSize, 0)
		if qErr != nil {
			return errToStatus(qErr), qErr
		}
	}

	commonDir := fileutils.CommonPrefix(filepath.Separator, cleanedPaths...)
	if len(cleanedPaths) == 1 {
		commonDir = path.Dir(cleanedPaths[0])
	}

	var allFiles []archives.FileInfo
	for _, fname := range cleanedPaths {
		subFiles, gErr := getFiles(d, fname, commonDir)
		if gErr != nil {
			return errToStatus(gErr), gErr
		}
		allFiles = append(allFiles, subFiles...)
	}

	tmpPath := path.Join(baseDir, fmt.Sprintf(".%s.%s.tmp", name, randomTempSuffix()))
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = d.user.Fs.Remove(tmpPath)
		}
	}()

	err = d.RunHook(func() error {
		outFile, oErr := d.user.Fs.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, d.settings.FileMode)
		if oErr != nil {
			return oErr
		}

		qw := &quotaWriter{
			w:         outFile,
			remaining: rem,
			hasQuota:  hasQuota,
		}
		aErr := archiver.Archive(r.Context(), qw, allFiles)
		cErr := outFile.Close()
		if aErr != nil {
			return aErr
		}
		if cErr != nil {
			return cErr
		}

		return d.user.Fs.Rename(tmpPath, dst)
	}, "archive", dst, "", d.user)
	if err != nil {
		return errToStatus(err), err
	}
	cleanupTmp = false
	invalidateUsageCache(d)

	finalInfo, err := d.user.Fs.Stat(dst)
	if err != nil {
		return errToStatus(err), err
	}

	respPath := dst
	if activeGrant != nil {
		respPath = grantOwnerPath(activeGrant, dst)
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	return renderJSON(w, r, &archiveResponse{
		Path: respPath,
		Name: name,
		Size: finalInfo.Size(),
	})
})
