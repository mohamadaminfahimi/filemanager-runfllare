//go:build unix

package files

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/spf13/afero"
)

func TestChownAllowlist(t *testing.T) {
	al, err := ParseChownAllowlist("33:33,1000:1000", false)
	if err != nil {
		t.Fatalf("ParseChownAllowlist failed: %v", err)
	}
	if err := al.Allows(33, 33); err != nil {
		t.Fatalf("expected 33:33 to be allowed, got %v", err)
	}
	if err := al.Allows(-1, 1000); err != nil {
		t.Fatalf("expected group-only 1000 to be allowed, got %v", err)
	}
	if err := al.Allows(33, 1000); err != nil {
		t.Fatalf("expected cross pair from allowlisted ids (33:1000) to be allowed, got %v", err)
	}
	if err := al.Allows(0, -1); !errors.Is(err, ErrChownDisallowed) {
		t.Fatalf("expected ErrChownDisallowed for uid 0, got %v", err)
	}
	if err := al.Allows(-1, 0); !errors.Is(err, ErrChownDisallowed) {
		t.Fatalf("expected ErrChownDisallowed for gid 0, got %v", err)
	}
	if err := al.Allows(999, -1); !errors.Is(err, ErrChownDisallowed) {
		t.Fatalf("expected ErrChownDisallowed for uid 999, got %v", err)
	}

	if _, err := ParseChownAllowlist("0:0", false); !errors.Is(err, ErrChownDisallowed) {
		t.Fatalf("expected explicit 0:0 in allowlist without allowRoot to fail, got %v", err)
	}

	rootAL, err := ParseChownAllowlist("0:0,33:33", true)
	if err != nil {
		t.Fatalf("ParseChownAllowlist with allowRoot=true failed: %v", err)
	}
	if err := rootAL.Allows(0, 0); err != nil {
		t.Fatalf("expected 0:0 allowed when allowRoot=true, got %v", err)
	}

	implicitAL, err := ParseChownAllowlist("", false, "12345:12345")
	if err != nil {
		t.Fatalf("implicit ParseChownAllowlist failed: %v", err)
	}
	if err := implicitAL.Allows(12345, 12345); err != nil {
		t.Fatalf("expected implicit extra 12345:12345 allowed, got %v", err)
	}
	if err := implicitAL.Allows(0, 0); !errors.Is(err, ErrChownDisallowed) {
		t.Fatalf("expected root rejected in implicit allowlist, got %v", err)
	}
	if err := implicitAL.Allows(99998, -1); !errors.Is(err, ErrChownDisallowed) {
		t.Fatalf("expected unknown numeric UID rejected in implicit allowlist, got %v", err)
	}
}

func TestResolveConfinedTargetAndSymlinkTraversal(t *testing.T) {
	base := t.TempDir()
	scope := filepath.Join(base, "srv", "users", "amin")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(filepath.Join(scope, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	targetFile := filepath.Join(scope, "docs", "file.txt")
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(targetFile, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(scope, "docs", "escape-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(scope, "link-dir")); err != nil {
		t.Fatal(err)
	}

	got, err := ResolveConfinedTarget(scope, "/docs/file.txt")
	if err != nil {
		t.Fatalf("valid ResolveConfinedTarget failed: %v", err)
	}
	if filepath.Base(got) != "file.txt" {
		t.Fatalf("unexpected resolved target %q", got)
	}

	for _, bad := range []string{
		"../outside/secret.txt",
		"/docs/../../outside/secret.txt",
		"/docs/escape-link",
		"/link-dir/secret.txt",
		"/docs/\x00file",
	} {
		if _, err := ResolveConfinedTarget(scope, bad); !errors.Is(err, ErrChownDisallowed) {
			t.Fatalf("ResolveConfinedTarget(%q) expected ErrChownDisallowed, got %v", bad, err)
		}
	}

	if _, err := VerifySubScope(filepath.Join(base, "srv"), outside); !errors.Is(err, ErrChownDisallowed) {
		t.Fatalf("VerifySubScope outside srv expected ErrChownDisallowed, got %v", err)
	}
}

func TestClassifyChownErrorAndUnsupportedCache(t *testing.T) {
	ClearChownUnsupportedCache()
	t.Cleanup(ClearChownUnsupportedCache)

	cases := []struct {
		in   error
		want error
		kind ChownErrorKind
	}{
		{syscall.EACCES, ErrChownPermissionDenied, ChownErrPermissionDenied},
		{syscall.EPERM, ErrChownNotPermitted, ChownErrNotPermitted},
		{syscall.ENOTSUP, ErrChownUnsupported, ChownErrUnsupported},
		{syscall.EOPNOTSUPP, ErrChownUnsupported, ChownErrUnsupported},
		{syscall.ENOSYS, ErrChownUnsupported, ChownErrUnsupported},
		{syscall.EROFS, ErrChownReadOnly, ChownErrReadOnly},
		{os.ErrNotExist, os.ErrNotExist, ChownErrNotExist},
	}
	for _, tc := range cases {
		kind, got := ClassifyChownError(tc.in)
		if kind != tc.kind || !errors.Is(got, tc.want) {
			t.Fatalf("ClassifyChownError(%v) = (%s, %v), want (%s, %v)", tc.in, kind, got, tc.kind, tc.want)
		}
	}

	dir := t.TempDir()
	f := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsChownUnsupported(f) {
		t.Fatal("expected IsChownUnsupported false initially")
	}
	MarkChownUnsupported(f)
	if !IsChownUnsupported(f) {
		t.Fatal("expected IsChownUnsupported true after marking device")
	}

	uidSpec := formatIDPair(os.Getuid(), os.Getgid())
	al, err := ParseChownAllowlist(uidSpec, os.Getuid() == 0)
	if err != nil {
		t.Fatal(err)
	}
	exec := NewDirectChownExecutor(al)
	if err := exec.Chown(dir, "/sample.txt", os.Getuid(), os.Getgid()); !errors.Is(err, ErrChownUnsupported) {
		t.Fatalf("expected short-circuited ErrChownUnsupported, got %v", err)
	}
}

func TestChownWorkerProtocolAndDirectPrivileges(t *testing.T) {
	ClearChownUnsupportedCache()
	t.Cleanup(ClearChownUnsupportedCache)

	serverRoot := t.TempDir()
	scope := filepath.Join(serverRoot, "users", "amin")
	if err := os.MkdirAll(filepath.Join(scope, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(scope, "sub", "item.txt")
	if err := os.WriteFile(file, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(scope, "sub", "badlink")); err != nil {
		t.Fatal(err)
	}

	curUID := os.Getuid()
	curGID := os.Getgid()
	allowSpec := formatIDPair(curUID, curGID) + ",33:33"
	al, err := ParseChownAllowlist(allowSpec, curUID == 0)
	if err != nil {
		t.Fatal(err)
	}

	// Test real worker loop over an AF_UNIX socketpair.
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("Socketpair failed: %v", err)
	}
	parentSock := os.NewFile(uintptr(fds[0]), "test-parent")
	workerDone := make(chan error, 1)
	go func() {
		workerDone <- RunChownWorker(uintptr(fds[1]), serverRoot, al)
	}()

	scanner := bufio.NewScanner(parentSock)
	enc := json.NewEncoder(parentSock)

	if !scanner.Scan() {
		t.Fatalf("expected worker handshake line, err=%v", scanner.Err())
	}
	var hs workerHandshake
	if err := json.Unmarshal(scanner.Bytes(), &hs); err != nil {
		t.Fatalf("unmarshal handshake: %v", err)
	}
	if !hs.Ready {
		t.Fatalf("expected worker ready=true, got error=%q", hs.Error)
	}

	sendRPC := func(req chownRPCRequest) chownRPCResponse {
		if err := enc.Encode(req); err != nil {
			t.Fatalf("encode rpc: %v", err)
		}
		if !scanner.Scan() {
			t.Fatalf("read rpc response failed: %v", scanner.Err())
		}
		var resp chownRPCResponse
		if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
			t.Fatalf("decode rpc response: %v", err)
		}
		return resp
	}

	// Same-identity chown succeeds cleanly inside confined scope.
	if resp := sendRPC(chownRPCRequest{
		ScopeRoot: scope,
		RelPath:   "/sub/item.txt",
		UID:       curUID,
		GID:       curGID,
	}); !resp.OK {
		t.Fatalf("expected valid same-owner RPC to succeed, got %+v", resp)
	}

	// Traversal must fail with ChownErrDisallowed.
	if resp := sendRPC(chownRPCRequest{
		ScopeRoot: scope,
		RelPath:   "/../../etc/passwd",
		UID:       curUID,
		GID:       curGID,
	}); resp.OK || resp.Kind != ChownErrDisallowed {
		t.Fatalf("expected ChownErrDisallowed for traversal, got %+v", resp)
	}

	// Symlink escape must fail with ChownErrDisallowed.
	if resp := sendRPC(chownRPCRequest{
		ScopeRoot: scope,
		RelPath:   "/sub/badlink",
		UID:       curUID,
		GID:       curGID,
	}); resp.OK || resp.Kind != ChownErrDisallowed {
		t.Fatalf("expected ChownErrDisallowed for symlink target, got %+v", resp)
	}

	// Disallowed UID 0 must be rejected even if root.
	if resp := sendRPC(chownRPCRequest{
		ScopeRoot: scope,
		RelPath:   "/sub/item.txt",
		UID:       0,
		GID:       -1,
	}); resp.OK || resp.Kind != ChownErrDisallowed {
		t.Fatalf("expected ChownErrDisallowed for uid 0, got %+v", resp)
	}

	// Root vs non-root cross-user chown expectation:
	if curUID != 0 && !DetectProcessCapChown() {
		resp := sendRPC(chownRPCRequest{
			ScopeRoot: scope,
			RelPath:   "/sub/item.txt",
			UID:       33,
			GID:       33,
		})
		if resp.OK || resp.Kind != ChownErrNotPermitted {
			t.Fatalf("expected unprivileged cross-user chown to return ChownErrNotPermitted, got %+v", resp)
		}
	} else {
		// When run as root (e.g. inside Docker test container), verify real UID/GID switch 1000->33.
		if err := os.Chown(file, 1000, 1000); err == nil {
			resp := sendRPC(chownRPCRequest{
				ScopeRoot: scope,
				RelPath:   "/sub/item.txt",
				UID:       33,
				GID:       33,
			})
			if !resp.OK {
				t.Fatalf("expected root worker chown 1000->33 to succeed, got %+v", resp)
			}
			info, err := os.Lstat(file)
			if err != nil {
				t.Fatal(err)
			}
			u, g, ok := statOwnership(info)
			if !ok || u != 33 || g != 33 {
				t.Fatalf("expected file owned by 33:33 after worker chown, got %d:%d", u, g)
			}
		}
	}

	_ = parentSock.Close()
	if err := <-workerDone; err != nil {
		t.Fatalf("worker exited with unexpected error: %v", err)
	}

	// Verify OwnershipFs with WrapOwnershipWithExecutor delegates cleanly and preserves Rename ownership.
	policy, err := ParseFileOwnerPolicy("33:33")
	if err != nil {
		t.Fatal(err)
	}
	baseScoped := NewScopedFs(afero.NewOsFs(), scope)
	ofs := WrapOwnershipWithExecutor(baseScoped, policy, NewDirectChownExecutor(al))
	if err := ofs.Rename("/sub/item.txt", "/sub/item-renamed.txt"); err != nil {
		t.Fatalf("Rename under OwnershipFs failed: %v", err)
	}
}
