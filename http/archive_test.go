package fbhttp

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/B3llo/the-filebrowser/settings"
	"github.com/B3llo/the-filebrowser/users"
)

func TestResourceArchiveHandler(t *testing.T) {
	root := t.TempDir()
	userScope := filepath.Join(root, "user")
	if err := os.MkdirAll(filepath.Join(userScope, "docs", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userScope, "docs", "a.txt"), []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userScope, "docs", "my file.txt"), []byte("gamma"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userScope, "docs", "sub", "b.txt"), []byte("beta"), 0o644); err != nil {
		t.Fatal(err)
	}

	key := []byte("test-signing-key")
	perm := users.Permissions{Create: true, Modify: true, Download: true}
	st := scopedUserStorage(t, userScope, perm, key)
	signed := signToken(t, perm, key)

	t.Run("archives multiple selected paths into zip", func(t *testing.T) {
		body, _ := json.Marshal(archiveRequest{
			Paths:  []string{"/docs/a.txt", "/docs/my%20file.txt", "/docs/sub"},
			Name:   "bundle",
			Format: "zip",
		})
		req, _ := http.NewRequest(http.MethodPost, "/docs/", bytes.NewReader(body))
		req.Header.Set("X-Auth", signed)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handle(resourceArchiveHandler, "", st, &settings.Server{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}

		var resp archiveResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Path != "/docs/bundle.zip" || resp.Name != "bundle.zip" {
			t.Fatalf("unexpected response: %+v", resp)
		}

		zipBytes, err := os.ReadFile(filepath.Join(userScope, "docs", "bundle.zip"))
		if err != nil {
			t.Fatal(err)
		}
		zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
		if err != nil {
			t.Fatal(err)
		}
		entries := map[string]bool{}
		for _, f := range zr.File {
			entries[f.Name] = true
		}
		if !entries["a.txt"] || !entries["my file.txt"] || !entries["sub/b.txt"] {
			t.Fatalf("expected a.txt, my file.txt and sub/b.txt in zip, got %v", entries)
		}
	})

	t.Run("rejects overwrite without flag and honors quota", func(t *testing.T) {
		body, _ := json.Marshal(archiveRequest{
			Paths:  []string{"/docs/a.txt"},
			Name:   "bundle.zip",
			Format: "zip",
		})
		req, _ := http.NewRequest(http.MethodPost, "/docs/", bytes.NewReader(body))
		req.Header.Set("X-Auth", signed)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handle(resourceArchiveHandler, "", st, &settings.Server{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Fatalf("expected 409 Conflict, got %d (%s)", rec.Code, rec.Body.String())
		}

		// Exceeding quota should fail with 507.
		qBody, _ := json.Marshal(archiveRequest{
			Paths:  []string{"/docs/a.txt"},
			Name:   "tight.zip",
			Format: "zip",
		})
		qReq, _ := http.NewRequest(http.MethodPost, "/docs/", bytes.NewReader(qBody))
		qReq.Header.Set("X-Auth", signed)
		qReq.Header.Set("Content-Type", "application/json")
		qRec := httptest.NewRecorder()
		handle(resourceArchiveHandler, "", st, &settings.Server{StorageQuota: 10}).ServeHTTP(qRec, qReq)
		if qRec.Code != http.StatusInsufficientStorage {
			t.Fatalf("expected 507 Insufficient Storage, got %d (%s)", qRec.Code, qRec.Body.String())
		}
	})
}
