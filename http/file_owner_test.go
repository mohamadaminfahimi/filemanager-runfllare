//go:build unix

package fbhttp

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/B3llo/the-filebrowser/diskcache"
	"github.com/B3llo/the-filebrowser/files"
	"github.com/B3llo/the-filebrowser/fileutils"
	"github.com/B3llo/the-filebrowser/settings"
	"github.com/B3llo/the-filebrowser/storage"
	"github.com/B3llo/the-filebrowser/storage/bolt"
	"github.com/B3llo/the-filebrowser/users"
	"github.com/asdine/storm/v3"
	"github.com/spf13/afero"
)

type httpTrackedInfo struct {
	os.FileInfo
	uid int
	gid int
}

func (ti *httpTrackedInfo) Sys() any {
	return &syscall.Stat_t{Uid: uint32(ti.uid), Gid: uint32(ti.gid)}
}

type httpSimFs struct {
	afero.Fs
	mu        sync.Mutex
	owners    map[string][2]int
	defaultID [2]int
	denyChown bool
	exdev     bool
}

func newHTTPSimFs(base afero.Fs, uid, gid int) *httpSimFs {
	return &httpSimFs{
		Fs:        base,
		owners:    make(map[string][2]int),
		defaultID: [2]int{uid, gid},
	}
}

func (s *httpSimFs) cleanKey(name string) string {
	return filepath.ToSlash(filepath.Clean("/" + name))
}

func (s *httpSimFs) setOwner(name string, uid, gid int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.owners[s.cleanKey(name)] = [2]int{uid, gid}
}

func (s *httpSimFs) getOwner(name string) [2]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.owners[s.cleanKey(name)]; ok {
		return v
	}
	return s.defaultID
}

func (s *httpSimFs) Chown(name string, uid, gid int) error {
	if s.denyChown {
		return os.ErrPermission
	}
	key := s.cleanKey(name)
	s.mu.Lock()
	cur := s.defaultID
	if v, ok := s.owners[key]; ok {
		cur = v
	}
	if uid >= 0 {
		cur[0] = uid
	}
	if gid >= 0 {
		cur[1] = gid
	}
	s.owners[key] = cur
	s.mu.Unlock()
	return nil
}

func (s *httpSimFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	f, err := s.Fs.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}
	if (flag & os.O_CREATE) != 0 {
		key := s.cleanKey(name)
		s.mu.Lock()
		if _, ok := s.owners[key]; !ok {
			s.owners[key] = s.defaultID
		}
		s.mu.Unlock()
	}
	return f, nil
}

func (s *httpSimFs) Mkdir(name string, perm os.FileMode) error {
	if err := s.Fs.Mkdir(name, perm); err != nil {
		return err
	}
	s.setOwner(name, s.defaultID[0], s.defaultID[1])
	return nil
}

func (s *httpSimFs) Rename(oldname, newname string) error {
	if s.exdev {
		return syscall.EXDEV
	}
	if err := s.Fs.Rename(oldname, newname); err != nil {
		return err
	}
	s.mu.Lock()
	oldK := s.cleanKey(oldname)
	newK := s.cleanKey(newname)
	if v, ok := s.owners[oldK]; ok {
		delete(s.owners, oldK)
		s.owners[newK] = v
	}
	s.mu.Unlock()
	return nil
}

func (s *httpSimFs) Stat(name string) (os.FileInfo, error) {
	info, err := s.Fs.Stat(name)
	if err != nil {
		return nil, err
	}
	id := s.getOwner(name)
	return &httpTrackedInfo{FileInfo: info, uid: id[0], gid: id[1]}, nil
}

func (s *httpSimFs) LstatIfPossible(name string) (os.FileInfo, bool, error) {
	var (
		info os.FileInfo
		used bool
		err  error
	)
	if lstater, ok := s.Fs.(afero.Lstater); ok {
		info, used, err = lstater.LstatIfPossible(name)
	} else {
		info, err = s.Fs.Stat(name)
	}
	if err != nil {
		return nil, used, err
	}
	id := s.getOwner(name)
	return &httpTrackedInfo{FileInfo: info, uid: id[0], gid: id[1]}, used, nil
}

func (s *httpSimFs) RealPath(name string) (string, error) {
	if rpf, ok := s.Fs.(interface {
		RealPath(string) (string, error)
	}); ok {
		return rpf.RealPath(name)
	}
	return name, nil
}

func ownershipTestStorage(t *testing.T, customFs afero.Fs, perm users.Permissions, key []byte) *storage.Storage {
	t.Helper()
	db, err := storm.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st, err := bolt.NewStorage(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Users.Save(&users.User{Username: "u", Password: "pw", Perm: perm}); err != nil {
		t.Fatal(err)
	}
	if err := st.Settings.Save(&settings.Settings{Key: key, FileMode: 0o644, DirMode: 0o755}); err != nil {
		t.Fatal(err)
	}
	st.Users = &customFSUser{Store: st.Users, fs: customFs}
	return st
}

func buildZipBytes(t *testing.T, filesMap map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range filesMap {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFileOperationsHonorFileOwnerPolicy(t *testing.T) {
	scope := t.TempDir()
	if err := os.MkdirAll(filepath.Join(scope, "wp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scope, "wp", "seed.txt"), []byte("seed"), 0o644); err != nil {
		t.Fatal(err)
	}
	zipData := buildZipBytes(t, map[string]string{"bundle/theme.php": "<?php echo 1;"})
	if err := os.WriteFile(filepath.Join(scope, "wp", "theme.zip"), zipData, 0o644); err != nil {
		t.Fatal(err)
	}

	sim := newHTTPSimFs(files.NewScopedFs(afero.NewOsFs(), scope), 1000, 1000)
	sim.setOwner("/wp", 33, 33)
	sim.setOwner("/wp/seed.txt", 500, 500)

	policy, err := files.ParseFileOwnerPolicy("inherit")
	if err != nil {
		t.Fatal(err)
	}
	srv := &settings.Server{FileOwner: "inherit", FileOwnerPolicy: policy}
	key := []byte("file-owner-http-key")
	perm := users.Permissions{Create: true, Modify: true, Delete: true, Rename: true, Download: true}
	st := ownershipTestStorage(t, sim, perm, key)
	signed := signToken(t, perm, key)
	fc := diskcache.NewNoOp()

	t.Run("NewDir inherits parent owner", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, "/wp/plugins/", http.NoBody)
		req.Header.Set("X-Auth", signed)
		rec := httptest.NewRecorder()
		handle(resourcePostHandler(fc), "", st, srv).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if got := sim.getOwner("/wp/plugins"); got != [2]int{33, 33} {
			t.Fatalf("new dir owner = %v, want [33 33]", got)
		}
	})

	t.Run("NewFile and Upload inherit parent owner", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, "/wp/new.php", strings.NewReader("<?php"))
		req.Header.Set("X-Auth", signed)
		rec := httptest.NewRecorder()
		handle(resourcePostHandler(fc), "", st, srv).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if got := sim.getOwner("/wp/new.php"); got != [2]int{33, 33} {
			t.Fatalf("uploaded file owner = %v, want [33 33]", got)
		}
	})

	t.Run("Editor Save atomic replacement applies owner", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPut, "/wp/seed.txt", strings.NewReader("updated"))
		req.Header.Set("X-Auth", signed)
		rec := httptest.NewRecorder()
		handle(resourcePutHandler, "", st, srv).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if got := sim.getOwner("/wp/seed.txt"); got != [2]int{33, 33} {
			t.Fatalf("saved file owner = %v, want [33 33]", got)
		}
	})

	t.Run("TUS upload creates and patches with policy owner", func(t *testing.T) {
		uc := newMemoryUploadCache()
		postReq, _ := http.NewRequest(http.MethodPost, "/wp/tus.bin", http.NoBody)
		postReq.Header.Set("X-Auth", signed)
		postReq.Header.Set("Upload-Length", "4")
		postRec := httptest.NewRecorder()
		handle(tusPostHandler(uc), "", st, srv).ServeHTTP(postRec, postReq)
		if postRec.Code != http.StatusCreated {
			t.Fatalf("tus post status=%d body=%s", postRec.Code, postRec.Body.String())
		}

		patchReq, _ := http.NewRequest(http.MethodPatch, "/wp/tus.bin", strings.NewReader("data"))
		patchReq.Header.Set("X-Auth", signed)
		patchReq.Header.Set("Upload-Offset", "0")
		patchReq.Header.Set("Content-Type", "application/offset+octet-stream")
		patchRec := httptest.NewRecorder()
		handle(tusPatchHandler(uc, fc), "", st, srv).ServeHTTP(patchRec, patchReq)
		if patchRec.Code != http.StatusNoContent {
			t.Fatalf("tus patch status=%d body=%s", patchRec.Code, patchRec.Body.String())
		}
		if got := sim.getOwner("/wp/tus.bin"); got != [2]int{33, 33} {
			t.Fatalf("tus file owner = %v, want [33 33]", got)
		}
	})

	t.Run("Copy gets destination owner and Rename preserves existing owner", func(t *testing.T) {
		sim.setOwner("/wp/seed.txt", 777, 777)
		copyReq, _ := http.NewRequest(http.MethodPatch, "/wp/seed.txt?action=copy&destination=/wp/copied.txt", http.NoBody)
		copyReq.Header.Set("X-Auth", signed)
		copyRec := httptest.NewRecorder()
		handle(resourcePatchHandler(fc), "", st, srv).ServeHTTP(copyRec, copyReq)
		if copyRec.Code != http.StatusOK {
			t.Fatalf("copy status=%d body=%s", copyRec.Code, copyRec.Body.String())
		}
		if got := sim.getOwner("/wp/copied.txt"); got != [2]int{33, 33} {
			t.Fatalf("copied owner = %v, want [33 33]", got)
		}

		renReq, _ := http.NewRequest(http.MethodPatch, "/wp/seed.txt?action=rename&destination=/wp/seed-renamed.txt", http.NoBody)
		renReq.Header.Set("X-Auth", signed)
		renRec := httptest.NewRecorder()
		handle(resourcePatchHandler(fc), "", st, srv).ServeHTTP(renRec, renReq)
		if renRec.Code != http.StatusOK {
			t.Fatalf("rename status=%d body=%s", renRec.Code, renRec.Body.String())
		}
		if got := sim.getOwner("/wp/seed-renamed.txt"); got != [2]int{777, 777} {
			t.Fatalf("rename altered existing owner to %v, want [777 777]", got)
		}
	})

	t.Run("Archive create and extract apply policy owner", func(t *testing.T) {
		arcBody, _ := json.Marshal(archiveRequest{
			Paths:  []string{"/wp/new.php"},
			Name:   "backup",
			Format: "zip",
		})
		arcReq, _ := http.NewRequest(http.MethodPost, "/wp/", bytes.NewReader(arcBody))
		arcReq.Header.Set("X-Auth", signed)
		arcReq.Header.Set("Content-Type", "application/json")
		arcRec := httptest.NewRecorder()
		handle(resourceArchiveHandler, "", st, srv).ServeHTTP(arcRec, arcReq)
		if arcRec.Code != http.StatusOK {
			t.Fatalf("archive status=%d body=%s", arcRec.Code, arcRec.Body.String())
		}
		if got := sim.getOwner("/wp/backup.zip"); got != [2]int{33, 33} {
			t.Fatalf("archive owner = %v, want [33 33]", got)
		}

		extReq, _ := http.NewRequest(http.MethodPatch, "/wp/theme.zip?action=extract", http.NoBody)
		extReq.Header.Set("X-Auth", signed)
		extRec := httptest.NewRecorder()
		handle(resourcePatchHandler(fc), "", st, srv).ServeHTTP(extRec, extReq)
		if extRec.Code != http.StatusOK {
			t.Fatalf("extract status=%d body=%s", extRec.Code, extRec.Body.String())
		}
		if got := sim.getOwner("/wp/bundle/theme.php"); got != [2]int{33, 33} {
			t.Fatalf("extracted file owner = %v, want [33 33]", got)
		}
	})

	t.Run("Cross-FS MoveFile fallback applies policy owner while leaving failed destination clean", func(t *testing.T) {
		sim.setOwner("/wp/seed-renamed.txt", 777, 777)
		sim.exdev = true
		defer func() { sim.exdev = false }()

		wrapped := files.WrapOwnership(sim, policy)
		if err := fileutils.MoveFile(wrapped, "/wp/seed-renamed.txt", "/wp/moved-exdev.txt", 0o644, 0o755); err != nil {
			t.Fatalf("MoveFile exdev error = %v", err)
		}
		if got := sim.getOwner("/wp/moved-exdev.txt"); got != [2]int{33, 33} {
			t.Fatalf("cross-FS moved owner = %v, want [33 33]", got)
		}
	})

	t.Run("Chown denial preserves original file on Editor Save and fails cleanly without host path leak", func(t *testing.T) {
		sim.denyChown = true
		defer func() { sim.denyChown = false }()

		req, _ := http.NewRequest(http.MethodPut, "/wp/moved-exdev.txt", strings.NewReader("corrupted"))
		req.Header.Set("X-Auth", signed)
		rec := httptest.NewRecorder()
		handle(resourcePutHandler, "", st, srv).ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 Forbidden on chown error, got %d (%s)", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), scope) {
			t.Fatalf("error response leaked host path %q: %s", scope, rec.Body.String())
		}
		raw, err := os.ReadFile(filepath.Join(scope, "wp", "moved-exdev.txt"))
		if err != nil || string(raw) != "updated" {
			t.Fatalf("original file should stay intact on failed chown, got %q (err=%v)", string(raw), err)
		}
	})

	t.Run("Non-admin cannot change file owner via permissions endpoint", func(t *testing.T) {
		body, _ := json.Marshal(permissionsRequest{
			Paths: []string{"/wp/new.php"},
			Owner: strconv.Itoa(os.Getuid()),
		})
		req, _ := http.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		req.Header.Set("X-Auth", signed)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handle(resourcePermissionsHandler, "", st, srv).ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for non-admin chown, got %d", rec.Code)
		}
	})

	t.Run("Real OS chown failure test when running unprivileged", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("running as root; unprivileged chown failure test skipped")
		}
		realScope := t.TempDir()
		realScoped := files.NewScopedFs(afero.NewOsFs(), realScope)
		explicit, _ := files.ParseFileOwnerPolicy("33:33")
		ofs := files.WrapOwnership(realScoped, explicit)
		_, openErr := ofs.OpenFile("/real-fail.txt", os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
		if !errors.Is(openErr, os.ErrPermission) {
			t.Fatalf("expected ErrPermission, got %v", openErr)
		}
		if _, serr := os.Stat(filepath.Join(realScope, "real-fail.txt")); !os.IsNotExist(serr) {
			t.Fatalf("expected failed file to be removed from disk")
		}
	})
}
