package fbhttp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/B3llo/the-filebrowser/files"
	"github.com/B3llo/the-filebrowser/settings"
	"github.com/B3llo/the-filebrowser/users"
	"github.com/spf13/afero"
)

func TestResourcePermissionsHandler(t *testing.T) {
	root := t.TempDir()
	userScope := filepath.Join(root, "user")
	if err := os.MkdirAll(filepath.Join(userScope, "docs", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	fileA := filepath.Join(userScope, "docs", "a.txt")
	fileB := filepath.Join(userScope, "docs", "sub", "b.txt")
	if err := os.WriteFile(fileA, []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("beta"), 0o644); err != nil {
		t.Fatal(err)
	}

	key := []byte("test-signing-key")
	perm := users.Permissions{Create: true, Modify: true, Download: true}
	st := scopedUserStorage(t, userScope, perm, key)
	signed := signToken(t, perm, key)

	t.Run("changes single file mode", func(t *testing.T) {
		body, _ := json.Marshal(permissionsRequest{
			Paths: []string{"/docs/a.txt"},
			Mode:  "0600",
		})
		req, _ := http.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		req.Header.Set("X-Auth", signed)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handle(resourcePermissionsHandler, "", st, &settings.Server{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}

		info, err := os.Stat(fileA)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600, got %o", info.Mode().Perm())
		}
	})

	t.Run("changes directory permissions recursively", func(t *testing.T) {
		body, _ := json.Marshal(permissionsRequest{
			Paths:     []string{"/docs/sub"},
			Mode:      "750",
			Recursive: true,
		})
		req, _ := http.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		req.Header.Set("X-Auth", signed)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handle(resourcePermissionsHandler, "", st, &settings.Server{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}

		subInfo, err := os.Stat(filepath.Join(userScope, "docs", "sub"))
		if err != nil {
			t.Fatal(err)
		}
		if subInfo.Mode().Perm() != 0o750 {
			t.Fatalf("expected dir mode 0750, got %o", subInfo.Mode().Perm())
		}

		bInfo, err := os.Stat(fileB)
		if err != nil {
			t.Fatal(err)
		}
		if bInfo.Mode().Perm() != 0o750 {
			t.Fatalf("expected file mode 0750, got %o", bInfo.Mode().Perm())
		}
	})

	t.Run("rejects chown from non-admin user", func(t *testing.T) {
		body, _ := json.Marshal(permissionsRequest{
			Paths: []string{"/docs/a.txt"},
			Owner: "0",
		})
		req, _ := http.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		req.Header.Set("X-Auth", signed)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handle(resourcePermissionsHandler, "", st, &settings.Server{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 Forbidden, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("listing includes owner and group on unix", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX ownership is unix-only")
		}
		req, _ := http.NewRequest(http.MethodGet, "/docs/", http.NoBody)
		req.Header.Set("X-Auth", signed)
		rec := httptest.NewRecorder()
		handle(resourceGetHandler, "", st, &settings.Server{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}

		var info files.FileInfo
		if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		if info.Owner == "" || info.Group == "" {
			t.Fatalf("expected owner and group on directory, got owner=%q group=%q", info.Owner, info.Group)
		}
		if len(info.Items) == 0 || info.Items[0].Owner == "" {
			t.Fatalf("expected owner on listing items, got %+v", info.Items)
		}
	})
}

type mockChownCall struct {
	scopeRoot string
	relPath   string
	uid       int
	gid       int
}

type mockChownExecutor struct {
	allowlist *files.ChownAllowlist
	caps      files.ChownCapabilityInfo
	err       error
	calls     []mockChownCall
}

func (m *mockChownExecutor) Allowlist() *files.ChownAllowlist {
	return m.allowlist
}

func (m *mockChownExecutor) Capabilities() files.ChownCapabilityInfo {
	return m.caps
}

func (m *mockChownExecutor) Close() error {
	return nil
}

func (m *mockChownExecutor) Chown(scopeRoot, relPath string, uid, gid int) error {
	if err := m.allowlist.Allows(uid, gid); err != nil {
		return err
	}
	if _, err := files.ResolveConfinedTarget(scopeRoot, relPath); err != nil {
		return err
	}
	m.calls = append(m.calls, mockChownCall{
		scopeRoot: scopeRoot,
		relPath:   relPath,
		uid:       uid,
		gid:       gid,
	})
	return m.err
}

func TestOwnershipScenarios(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX ownership is unix-only")
	}

	root := t.TempDir()
	userScope := filepath.Join(root, "users", "amin")
	outsideDir := filepath.Join(root, "outside")
	if err := os.MkdirAll(filepath.Join(userScope, "hhtt", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	targetFile := filepath.Join(userScope, "hhtt", "file.txt")
	nestedFile := filepath.Join(userScope, "hhtt", "nested", "inner.txt")
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(targetFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nestedFile, []byte("inner"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	symlinkEscape := filepath.Join(userScope, "hhtt", "escape")
	if err := os.Symlink(outsideFile, symlinkEscape); err != nil {
		t.Fatal(err)
	}

	curSpec := strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())
	allowlist, err := files.ParseChownAllowlist("33:33,1000:1000,"+curSpec, false)
	if err != nil {
		t.Fatal(err)
	}

	key := []byte("test-signing-key")
	adminPerm := users.Permissions{
		Admin:    true,
		Create:   true,
		Modify:   true,
		Rename:   true,
		Delete:   true,
		Download: true,
	}
	st := scopedUserStorage(t, userScope, adminPerm, key)
	adminToken := signToken(t, adminPerm, key)

	postPerm := func(srv *settings.Server, token string, reqBody permissionsRequest) *httptest.ResponseRecorder {
		body, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		req.Header.Set("X-Auth", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handle(resourcePermissionsHandler, "", st, srv).ServeHTTP(rec, req)
		return rec
	}

	t.Run("worker executor handles uid change, group-only, both uid+gid, file, and dir", func(t *testing.T) {
		mock := &mockChownExecutor{
			allowlist: allowlist,
			caps: files.ChownCapabilityInfo{
				CanChown:      true,
				Mode:          "worker",
				ProcessUID:    1000,
				ProcessGID:    1000,
				CapChown:      true,
				AllowedOwners: allowlist.Labels(),
			},
		}
		srv := &settings.Server{
			Root:           root,
			ChownAllowlist: allowlist,
			ChownExecutor:  mock,
		}

		// 1 & 5: File owner UID 1000 -> 33
		rec := postPerm(srv, adminToken, permissionsRequest{
			Paths: []string{"/hhtt/file.txt"},
			Owner: "33",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("file owner change status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if len(mock.calls) != 1 || mock.calls[0].uid != 33 || mock.calls[0].gid != -1 {
			t.Fatalf("unexpected file chown call: %+v", mock.calls)
		}

		// 2: Group-only change preserving owner (uid == -1, gid == 1000)
		mock.calls = nil
		rec = postPerm(srv, adminToken, permissionsRequest{
			Paths: []string{"/hhtt/file.txt"},
			Group: "1000",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("group-only change status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if len(mock.calls) != 1 || mock.calls[0].uid != -1 || mock.calls[0].gid != 1000 {
			t.Fatalf("expected uid=-1 gid=1000, got %+v", mock.calls)
		}

		// 3 & 4: Both UID+GID on directory recursively (symlink inside dir must be skipped)
		mock.calls = nil
		rec = postPerm(srv, adminToken, permissionsRequest{
			Paths:     []string{"/hhtt"},
			Owner:     "33",
			Group:     "1000",
			Recursive: true,
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("recursive dir change status = %d, body = %s", rec.Code, rec.Body.String())
		}
		// Should cover /hhtt, /hhtt/file.txt, /hhtt/nested, /hhtt/nested/inner.txt (4 entries), NOT escape symlink.
		if len(mock.calls) != 4 {
			t.Fatalf("expected 4 non-symlink chown calls, got %d (%+v)", len(mock.calls), mock.calls)
		}
		for _, c := range mock.calls {
			if c.uid != 33 || c.gid != 1000 || strings.Contains(c.relPath, "escape") {
				t.Fatalf("unexpected recursive call: %+v", c)
			}
		}
	})

	t.Run("rejects disallowed owner, path traversal, and symlink escape", func(t *testing.T) {
		mock := &mockChownExecutor{allowlist: allowlist}
		srv := &settings.Server{
			Root:           root,
			ChownAllowlist: allowlist,
			ChownExecutor:  mock,
		}

		// Disallowed UID 0 must be rejected before touching executor.
		rec := postPerm(srv, adminToken, permissionsRequest{
			Paths: []string{"/hhtt/file.txt"},
			Owner: "0",
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for root owner, got %d (%s)", rec.Code, rec.Body.String())
		}
		if len(mock.calls) != 0 {
			t.Fatalf("executor must not be called for disallowed owner, got %+v", mock.calls)
		}

		// Path traversal attack must be rejected with 403.
		rec = postPerm(srv, adminToken, permissionsRequest{
			Paths: []string{"/hhtt/../../outside/secret.txt"},
			Owner: "33",
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for path traversal, got %d (%s)", rec.Code, rec.Body.String())
		}

		// Symlink escape target must be rejected with 403.
		rec = postPerm(srv, adminToken, permissionsRequest{
			Paths: []string{"/hhtt/escape"},
			Owner: "33",
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for symlink target, got %d (%s)", rec.Code, rec.Body.String())
		}
		if len(mock.calls) != 0 {
			t.Fatalf("executor must not be called on traversal/symlink, got %+v", mock.calls)
		}
	})

	t.Run("stops on ENOTSUP without retrying recursive walk", func(t *testing.T) {
		mock := &mockChownExecutor{
			allowlist: allowlist,
			err:       files.ErrChownUnsupported,
		}
		srv := &settings.Server{
			Root:           root,
			ChownAllowlist: allowlist,
			ChownExecutor:  mock,
		}

		rec := postPerm(srv, adminToken, permissionsRequest{
			Paths:     []string{"/hhtt"},
			Owner:     "33",
			Recursive: true,
		})
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("expected 501 Not Implemented for ENOTSUP, got %d (%s)", rec.Code, rec.Body.String())
		}
		if len(mock.calls) != 1 {
			t.Fatalf("expected walk to abort after 1 ENOTSUP failure, got %d calls", len(mock.calls))
		}
	})

	t.Run("reports EPERM cleanly when CAP_CHOWN unavailable", func(t *testing.T) {
		direct := files.NewDirectChownExecutor(allowlist)
		srv := &settings.Server{
			Root:           root,
			ChownAllowlist: allowlist,
			ChownExecutor:  direct,
		}

		req, _ := http.NewRequest(http.MethodGet, "/", http.NoBody)
		req.Header.Set("X-Auth", adminToken)
		rec := httptest.NewRecorder()
		handle(resourceOwnersHandler, "", st, srv).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("owners status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var owners ownersResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &owners); err != nil {
			t.Fatal(err)
		}
		if owners.Capabilities == nil {
			t.Fatal("expected capabilities in /resources/owners response")
		}
		for _, u := range owners.Users {
			if u == "root" {
				t.Fatal("expected root user filtered out from /resources/owners when allowRoot=false")
			}
		}

		if os.Geteuid() != 0 && !files.DetectProcessCapChown() {
			if owners.Capabilities.CanChown {
				t.Fatalf("expected CanChown=false when unprivileged without CAP_CHOWN")
			}
			rec = postPerm(srv, adminToken, permissionsRequest{
				Paths: []string{"/hhtt/file.txt"},
				Owner: "33",
				Group: "33",
			})
			if rec.Code != http.StatusForbidden {
				t.Fatalf("expected 403 Forbidden without CAP_CHOWN, got %d (%s)", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "CAP_CHOWN") {
				t.Fatalf("expected error message mentioning CAP_CHOWN, got %q", rec.Body.String())
			}
		}
	})

	t.Run("chmod only leaves ownership unchanged and CRUD works under OwnershipFs", func(t *testing.T) {
		mock := &mockChownExecutor{allowlist: allowlist}
		srv := &settings.Server{
			Root:           root,
			ChownAllowlist: allowlist,
			ChownExecutor:  mock,
		}

		// Mode-only update must not call chown executor.
		rec := postPerm(srv, adminToken, permissionsRequest{
			Paths: []string{"/hhtt/file.txt"},
			Mode:  "0640",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("mode-only status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if len(mock.calls) != 0 {
			t.Fatalf("mode-only must not invoke chown executor, got %+v", mock.calls)
		}

		// File create/edit/rename/delete work cleanly with OwnershipFs + policy=none and policy=explicit.
		nonePolicy, _ := files.ParseFileOwnerPolicy("none")
		scoped := files.NewScopedFs(afero.NewOsFs(), userScope)
		ofsNone := files.WrapOwnershipWithExecutor(scoped, nonePolicy, mock)
		if err := afero.WriteFile(ofsNone, "/hhtt/created.txt", []byte("v1"), 0o644); err != nil {
			t.Fatalf("write failed: %v", err)
		}
		if err := ofsNone.Rename("/hhtt/created.txt", "/hhtt/renamed.txt"); err != nil {
			t.Fatalf("rename failed: %v", err)
		}
		if err := ofsNone.Remove("/hhtt/renamed.txt"); err != nil {
			t.Fatalf("remove failed: %v", err)
		}
		if len(mock.calls) != 0 {
			t.Fatalf("policy=none must never call chown, got %+v", mock.calls)
		}
	})
}
