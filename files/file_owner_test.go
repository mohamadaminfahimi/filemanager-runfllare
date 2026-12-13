//go:build unix

package files

import (
	"errors"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"

	"github.com/spf13/afero"
)

// trackedInfo wraps os.FileInfo so tests running without root privileges can
// still verify inherit/explicit UID/GID assignment deterministically.
type trackedInfo struct {
	os.FileInfo
	uid int
	gid int
}

func (ti *trackedInfo) Sys() any {
	return &syscall.Stat_t{Uid: uint32(ti.uid), Gid: uint32(ti.gid)}
}

type ownerPair struct {
	uid int
	gid int
}

type simOwnershipFs struct {
	afero.Fs
	mu        sync.Mutex
	owners    map[string]ownerPair
	defaultID ownerPair
	denyChown bool
	exdev     bool
}

func newSimOwnershipFs(base afero.Fs, defaultUID, defaultGID int) *simOwnershipFs {
	return &simOwnershipFs{
		Fs:        base,
		owners:    make(map[string]ownerPair),
		defaultID: ownerPair{uid: defaultUID, gid: defaultGID},
	}
}

func (s *simOwnershipFs) setOwner(name string, uid, gid int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.owners[path.Clean("/"+filepath.ToSlash(name))] = ownerPair{uid: uid, gid: gid}
}

func (s *simOwnershipFs) getOwner(name string) ownerPair {
	s.mu.Lock()
	defer s.mu.Unlock()
	clean := path.Clean("/" + filepath.ToSlash(name))
	if p, ok := s.owners[clean]; ok {
		return p
	}
	return s.defaultID
}

func (s *simOwnershipFs) Chown(name string, uid, gid int) error {
	if s.denyChown {
		return os.ErrPermission
	}
	clean := path.Clean("/" + filepath.ToSlash(name))
	s.mu.Lock()
	cur := s.defaultID
	if existing, ok := s.owners[clean]; ok {
		cur = existing
	}
	if uid >= 0 {
		cur.uid = uid
	}
	if gid >= 0 {
		cur.gid = gid
	}
	s.owners[clean] = cur
	s.mu.Unlock()
	return nil
}

func (s *simOwnershipFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	f, err := s.Fs.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}
	if (flag & os.O_CREATE) != 0 {
		clean := path.Clean("/" + filepath.ToSlash(name))
		s.mu.Lock()
		if _, ok := s.owners[clean]; !ok {
			s.owners[clean] = s.defaultID
		}
		s.mu.Unlock()
	}
	return f, nil
}

func (s *simOwnershipFs) Mkdir(name string, perm os.FileMode) error {
	if err := s.Fs.Mkdir(name, perm); err != nil {
		return err
	}
	s.setOwner(name, s.defaultID.uid, s.defaultID.gid)
	return nil
}

func (s *simOwnershipFs) Rename(oldname, newname string) error {
	if s.exdev {
		return syscall.EXDEV
	}
	if err := s.Fs.Rename(oldname, newname); err != nil {
		return err
	}
	s.mu.Lock()
	oldClean := path.Clean("/" + filepath.ToSlash(oldname))
	newClean := path.Clean("/" + filepath.ToSlash(newname))
	if p, ok := s.owners[oldClean]; ok {
		delete(s.owners, oldClean)
		s.owners[newClean] = p
	}
	s.mu.Unlock()
	return nil
}

func (s *simOwnershipFs) Stat(name string) (os.FileInfo, error) {
	info, err := s.Fs.Stat(name)
	if err != nil {
		return nil, err
	}
	p := s.getOwner(name)
	return &trackedInfo{FileInfo: info, uid: p.uid, gid: p.gid}, nil
}

func (s *simOwnershipFs) LstatIfPossible(name string) (os.FileInfo, bool, error) {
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
	p := s.getOwner(name)
	return &trackedInfo{FileInfo: info, uid: p.uid, gid: p.gid}, used, nil
}

func TestParseFileOwnerPolicy(t *testing.T) {
	t.Run("none and empty disable enforcement", func(t *testing.T) {
		for _, spec := range []string{"", "none", "NONE"} {
			p, err := ParseFileOwnerPolicy(spec)
			if err != nil {
				t.Fatalf("ParseFileOwnerPolicy(%q) error = %v", spec, err)
			}
			if p.Mode != FileOwnerNone || p.ShouldEnforce() {
				t.Fatalf("expected none policy for %q, got %+v", spec, p)
			}
		}
	})

	t.Run("inherit enables parent inheritance", func(t *testing.T) {
		p, err := ParseFileOwnerPolicy("inherit")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if p.Mode != FileOwnerInherit || !p.ShouldEnforce() {
			t.Fatalf("expected inherit policy, got %+v", p)
		}
	})

	t.Run("numeric uid:gid works across Debian 33:33 and Alpine 82:82", func(t *testing.T) {
		for _, tc := range []struct {
			spec string
			uid  int
			gid  int
		}{
			{"33:33", 33, 33},
			{"82:82", 82, 82},
		} {
			p, err := ParseFileOwnerPolicy(tc.spec)
			if err != nil {
				t.Fatalf("ParseFileOwnerPolicy(%q) error = %v", tc.spec, err)
			}
			if p.Mode != FileOwnerExplicit || p.UID != tc.uid || p.GID != tc.gid {
				t.Fatalf("got %+v, want %d:%d", p, tc.uid, tc.gid)
			}
		}
	})

	t.Run("current OS username resolves dynamically", func(t *testing.T) {
		cur, err := user.Current()
		if err != nil {
			t.Skipf("user.Current failed: %v", err)
		}
		wantUID, _ := strconv.Atoi(cur.Uid)
		wantGID, _ := strconv.Atoi(cur.Gid)
		p, err := ParseFileOwnerPolicy(cur.Username)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if p.UID != wantUID || p.GID != wantGID {
			t.Fatalf("got %d:%d, want %d:%d", p.UID, p.GID, wantUID, wantGID)
		}
	})

	t.Run("invalid specs fail clearly", func(t *testing.T) {
		for _, spec := range []string{"nonexistent-user-xyz", ":33", "33:", "-1:33"} {
			if _, err := ParseFileOwnerPolicy(spec); err == nil {
				t.Fatalf("expected error for invalid spec %q", spec)
			}
		}
	})
}

func TestOwnershipFsModesAndCleanup(t *testing.T) {
	t.Run("inherit applies parent dir owner to new file and nested dirs", func(t *testing.T) {
		scope := t.TempDir()
		if err := os.MkdirAll(filepath.Join(scope, "wp-content"), 0o755); err != nil {
			t.Fatal(err)
		}
		sim := newSimOwnershipFs(NewScopedFs(afero.NewOsFs(), scope), 1000, 1000)
		sim.setOwner("/wp-content", 33, 33)

		policy, err := ParseFileOwnerPolicy("inherit")
		if err != nil {
			t.Fatal(err)
		}
		ofs := WrapOwnership(sim, policy)

		if err := ofs.MkdirAll("/wp-content/uploads/2026", 0o755); err != nil {
			t.Fatalf("MkdirAll error = %v", err)
		}
		for _, dir := range []string{"/wp-content/uploads", "/wp-content/uploads/2026"} {
			got := sim.getOwner(dir)
			if got.uid != 33 || got.gid != 33 {
				t.Fatalf("dir %s got %+v, want 33:33", dir, got)
			}
		}

		f, err := ofs.OpenFile("/wp-content/uploads/2026/photo.jpg", os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
		if err != nil {
			t.Fatalf("OpenFile error = %v", err)
		}
		_ = f.Close()

		gotFile := sim.getOwner("/wp-content/uploads/2026/photo.jpg")
		if gotFile.uid != 33 || gotFile.gid != 33 {
			t.Fatalf("file got %+v, want 33:33", gotFile)
		}
	})

	t.Run("none leaves default ownership untouched", func(t *testing.T) {
		scope := t.TempDir()
		sim := newSimOwnershipFs(NewScopedFs(afero.NewOsFs(), scope), 1000, 1000)
		sim.setOwner("/existing.txt", 33, 33)

		policy, _ := ParseFileOwnerPolicy("none")
		ofs := WrapOwnership(sim, policy)
		if ofs != sim {
			t.Fatal("expected WrapOwnership with none policy to return base fs unchanged")
		}
		f, err := ofs.Create("/new.txt")
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		if got := sim.getOwner("/existing.txt"); got.uid != 33 || got.gid != 33 {
			t.Fatalf("existing file owner changed unexpectedly: %+v", got)
		}
		if got := sim.getOwner("/new.txt"); got.uid != 1000 || got.gid != 1000 {
			t.Fatalf("new file got %+v, want default 1000:1000", got)
		}
	})

	t.Run("rename preserves existing ownership", func(t *testing.T) {
		scope := t.TempDir()
		if err := os.WriteFile(filepath.Join(scope, "old.txt"), []byte("hi"), 0o644); err != nil {
			t.Fatal(err)
		}
		sim := newSimOwnershipFs(NewScopedFs(afero.NewOsFs(), scope), 1000, 1000)
		sim.setOwner("/old.txt", 500, 500)

		policy, _ := ParseFileOwnerPolicy("33:33")
		ofs := WrapOwnership(sim, policy)
		if err := ofs.Rename("/old.txt", "/renamed.txt"); err != nil {
			t.Fatalf("Rename error = %v", err)
		}
		if got := sim.getOwner("/renamed.txt"); got.uid != 500 || got.gid != 500 {
			t.Fatalf("rename changed existing owner to %+v, want 500:500", got)
		}
	})

	t.Run("chown failure cleans up incomplete file and nested dirs and avoids path leak", func(t *testing.T) {
		scope := t.TempDir()
		sim := newSimOwnershipFs(NewScopedFs(afero.NewOsFs(), scope), 1000, 1000)
		sim.denyChown = true

		policy, _ := ParseFileOwnerPolicy("33:33")
		ofs := WrapOwnership(sim, policy)

		_, err := ofs.OpenFile("/should-not-remain.txt", os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("expected ErrPermission, got %v", err)
		}
		if _, serr := os.Stat(filepath.Join(scope, "should-not-remain.txt")); !os.IsNotExist(serr) {
			t.Fatalf("partial file remained on disk after chown failure")
		}

		err = ofs.MkdirAll("/nested/dir", 0o755)
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("expected ErrPermission on MkdirAll, got %v", err)
		}
		if _, serr := os.Stat(filepath.Join(scope, "nested")); !os.IsNotExist(serr) {
			t.Fatalf("incomplete nested directory remained on disk after chown failure")
		}
	})
}
