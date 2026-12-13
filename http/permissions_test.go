package fbhttp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/B3llo/the-filebrowser/files"
	"github.com/B3llo/the-filebrowser/settings"
	"github.com/B3llo/the-filebrowser/users"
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
