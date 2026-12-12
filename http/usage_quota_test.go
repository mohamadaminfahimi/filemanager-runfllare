package fbhttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/B3llo/the-filebrowser/diskcache"
	"github.com/B3llo/the-filebrowser/settings"
	"github.com/B3llo/the-filebrowser/users"
)

func TestDiskUsageReportsScopedSizeAndQuota(t *testing.T) {
	scopeUsageCache.invalidate("")
	root := t.TempDir()
	userScope := filepath.Join(root, "user")
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(filepath.Join(userScope, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}

	// Write 100 bytes inside userScope and a large file outside userScope.
	if err := os.WriteFile(filepath.Join(userScope, "a.bin"), make([]byte, 40), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userScope, "sub", "b.bin"), make([]byte, 60), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "huge.bin"), make([]byte, 1024*1024), 0o644); err != nil {
		t.Fatal(err)
	}

	key := []byte("test-signing-key")
	perm := users.Permissions{Create: true, Modify: true, Download: true}
	st := scopedUserStorage(t, userScope, perm, key)
	signed := signToken(t, perm, key)

	t.Run("no quota reports only scoped used bytes", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, "/", http.NoBody)
		req.Header.Set("X-Auth", signed)
		rec := httptest.NewRecorder()
		handle(diskUsage, "", st, &settings.Server{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var resp DiskUsageResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Used != 100 {
			t.Fatalf("Used = %d, want 100", resp.Used)
		}
		if resp.HasQuota || resp.Total != 0 || resp.Quota != 0 || resp.HasServerDisk {
			t.Fatalf("expected no quota or server disk for non-admin, got %+v", resp)
		}
	})

	t.Run("admin receives server disk stats even without quota", func(t *testing.T) {
		adminPerm := users.Permissions{Admin: true, Create: true, Modify: true, Download: true}
		adminSt := scopedUserStorage(t, userScope, adminPerm, key)
		adminToken := signToken(t, adminPerm, key)

		req, _ := http.NewRequest(http.MethodGet, "/", http.NoBody)
		req.Header.Set("X-Auth", adminToken)
		rec := httptest.NewRecorder()
		handle(diskUsage, "", adminSt, &settings.Server{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var resp DiskUsageResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Used != 100 {
			t.Fatalf("Used = %d, want 100", resp.Used)
		}
		if !resp.HasServerDisk || resp.ServerTotal == 0 {
			t.Fatalf("expected server disk stats for admin, got %+v", resp)
		}
	})

	t.Run("server storageQuota sets total and enforces upload ceiling", func(t *testing.T) {
		srv := &settings.Server{StorageQuota: 150}

		req, _ := http.NewRequest(http.MethodGet, "/", http.NoBody)
		req.Header.Set("X-Auth", signed)
		rec := httptest.NewRecorder()
		handle(diskUsage, "", st, srv).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var resp DiskUsageResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Used != 100 || resp.Total != 150 || resp.Quota != 150 || !resp.HasQuota {
			t.Fatalf("unexpected usage response: %+v", resp)
		}

		// Upload 60 bytes (100 + 60 > 150) should be rejected with 507.
		upReq, _ := http.NewRequest(http.MethodPost, "/overflow.txt", strings.NewReader(strings.Repeat("x", 60)))
		upReq.Header.Set("X-Auth", signed)
		upRec := httptest.NewRecorder()
		handle(resourcePostHandler(diskcache.NewNoOp()), "", st, srv).ServeHTTP(upRec, upReq)
		if upRec.Code != http.StatusInsufficientStorage {
			t.Fatalf("expected 507 Insufficient Storage, got %d (%s)", upRec.Code, upRec.Body.String())
		}

		// Upload 40 bytes (100 + 40 <= 150) should succeed.
		okReq, _ := http.NewRequest(http.MethodPost, "/fits.txt", strings.NewReader(strings.Repeat("y", 40)))
		okReq.Header.Set("X-Auth", signed)
		okRec := httptest.NewRecorder()
		handle(resourcePostHandler(diskcache.NewNoOp()), "", st, srv).ServeHTTP(okRec, okReq)
		if okRec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (%s)", okRec.Code, okRec.Body.String())
		}

		// Copy 40 bytes (140 + 40 > 150) should be rejected with 507.
		copyReq, _ := http.NewRequest(http.MethodPatch, "/a.bin?action=copy&destination=/a-copy.bin", http.NoBody)
		copyReq.Header.Set("X-Auth", signed)
		copyRec := httptest.NewRecorder()
		handle(resourcePatchHandler(diskcache.NewNoOp()), "", st, srv).ServeHTTP(copyRec, copyReq)
		if copyRec.Code != http.StatusInsufficientStorage {
			t.Fatalf("expected 507 Insufficient Storage for copy, got %d (%s)", copyRec.Code, copyRec.Body.String())
		}
	})

	t.Run("QuotaUnlimited overrides global storageQuota", func(t *testing.T) {
		srv := &settings.Server{StorageQuota: 150}
		u, err := st.Users.Get("", false, uint(1))
		if err != nil {
			t.Fatal(err)
		}
		u.QuotaUnlimited = true
		if err := st.Users.Update(u, "QuotaUnlimited"); err != nil {
			t.Fatal(err)
		}

		req, _ := http.NewRequest(http.MethodGet, "/", http.NoBody)
		req.Header.Set("X-Auth", signed)
		rec := httptest.NewRecorder()
		handle(diskUsage, "", st, srv).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var resp DiskUsageResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.HasQuota || resp.Quota != 0 {
			t.Fatalf("expected unlimited quota to override global storageQuota, got %+v", resp)
		}

		// Upload 60 bytes (140 + 60 > 150) should succeed when QuotaUnlimited is true.
		upReq, _ := http.NewRequest(http.MethodPost, "/unlimited-ok.txt", strings.NewReader(strings.Repeat("z", 60)))
		upReq.Header.Set("X-Auth", signed)
		upRec := httptest.NewRecorder()
		handle(resourcePostHandler(diskcache.NewNoOp()), "", st, srv).ServeHTTP(upRec, upReq)
		if upRec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK under QuotaUnlimited, got %d (%s)", upRec.Code, upRec.Body.String())
		}
	})
}
