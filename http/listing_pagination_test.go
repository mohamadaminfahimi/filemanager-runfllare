package fbhttp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/B3llo/the-filebrowser/files"
	"github.com/B3llo/the-filebrowser/settings"
	"github.com/B3llo/the-filebrowser/users"
)

func TestResourceGetPagination(t *testing.T) {
	root := t.TempDir()
	userScope := filepath.Join(root, "user")
	if err := os.MkdirAll(filepath.Join(userScope, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		name := fmt.Sprintf("file-%d.txt", i)
		if err := os.WriteFile(filepath.Join(userScope, name), []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	key := []byte("pagination-test-key")
	perm := users.Permissions{Download: true}
	st := scopedUserStorage(t, userScope, perm, key)
	signed := signToken(t, perm, key)
	handler := handle(resourceGetHandler, "", st, &settings.Server{})

	// Page 1: offset=0, limit=3 -> subdir + file-1.txt + file-2.txt
	req1, _ := http.NewRequest(http.MethodGet, "/?offset=0&limit=3", http.NoBody)
	req1.Header.Set("X-Auth", signed)
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("page1 status = %d, body = %s", rec1.Code, rec1.Body.String())
	}
	var page1 files.FileInfo
	if err := json.Unmarshal(rec1.Body.Bytes(), &page1); err != nil {
		t.Fatal(err)
	}
	if page1.NumDirs != 1 || page1.NumFiles != 5 || page1.TotalCount != 6 || !page1.HasMore {
		t.Fatalf("unexpected page1 metadata: %+v", page1.Listing)
	}
	if len(page1.Items) != 3 {
		t.Fatalf("page1 items = %d, want 3", len(page1.Items))
	}

	// Page 2: offset=3, limit=3 -> file-3.txt, file-4.txt, file-5.txt
	req2, _ := http.NewRequest(http.MethodGet, "/?offset=3&limit=3", http.NoBody)
	req2.Header.Set("X-Auth", signed)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("page2 status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	var page2 files.FileInfo
	if err := json.Unmarshal(rec2.Body.Bytes(), &page2); err != nil {
		t.Fatal(err)
	}
	if page2.HasMore || page2.TotalCount != 6 || len(page2.Items) != 3 {
		t.Fatalf("unexpected page2 state: hasMore=%v total=%d len=%d", page2.HasMore, page2.TotalCount, len(page2.Items))
	}

	// Unpaginated request preserves backward compatibility (returns all 6 items).
	reqAll, _ := http.NewRequest(http.MethodGet, "/", http.NoBody)
	reqAll.Header.Set("X-Auth", signed)
	recAll := httptest.NewRecorder()
	handler.ServeHTTP(recAll, reqAll)
	if recAll.Code != http.StatusOK {
		t.Fatalf("full status = %d, body = %s", recAll.Code, recAll.Body.String())
	}
	var full files.FileInfo
	if err := json.Unmarshal(recAll.Body.Bytes(), &full); err != nil {
		t.Fatal(err)
	}
	if len(full.Items) != 6 {
		t.Fatalf("full items = %d, want 6", len(full.Items))
	}
}
