package files

import (
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/spf13/afero"
)

// OwnershipFs wraps an afero.Fs to enforce a FileOwnerPolicy centrally on
// newly created files, replaced files, and newly created directories while
// leaving same-filesystem Rename ownership untouched and rolling back partial
// creations if applying ownership fails.
type OwnershipFs struct {
	base   afero.Fs
	policy *FileOwnerPolicy
	exec   ChownExecutor
}

var (
	_ afero.Fs      = (*OwnershipFs)(nil)
	_ afero.Lstater = (*OwnershipFs)(nil)
)

// WrapOwnership wraps base with policy when enforcement is enabled.
// When policy is nil or FileOwnerNone, base is returned unchanged.
func WrapOwnership(base afero.Fs, policy *FileOwnerPolicy) afero.Fs {
	return WrapOwnershipWithExecutor(base, policy, nil)
}

// WrapOwnershipWithExecutor wraps base with policy and optional isolated ChownExecutor.
func WrapOwnershipWithExecutor(base afero.Fs, policy *FileOwnerPolicy, exec ChownExecutor) afero.Fs {
	if base == nil || policy == nil || !policy.ShouldEnforce() {
		return base
	}
	base = UnwrapOwnership(base)
	return &OwnershipFs{base: base, policy: policy, exec: exec}
}

// UnwrapOwnership returns the underlying filesystem if afs is an *OwnershipFs.
func UnwrapOwnership(afs afero.Fs) afero.Fs {
	for {
		o, ok := afs.(*OwnershipFs)
		if !ok {
			return afs
		}
		afs = o.base
	}
}

func cleanPosixPath(p string) string {
	p = filepath.ToSlash(p)
	if p == "" {
		return "."
	}
	return path.Clean(p)
}

func (o *OwnershipFs) lstatExists(name string) bool {
	if lstater, ok := o.base.(afero.Lstater); ok {
		_, _, err := lstater.LstatIfPossible(name)
		return err == nil
	}
	_, err := o.base.Stat(name)
	return err == nil
}

func (o *OwnershipFs) Create(name string) (afero.File, error) {
	return o.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (o *OwnershipFs) Mkdir(name string, perm os.FileMode) error {
	existed := o.lstatExists(name)
	if err := o.base.Mkdir(name, perm); err != nil {
		return err
	}
	if !existed {
		if err := o.policy.ApplyWithExecutor(o.base, name, o.exec); err != nil {
			_ = o.base.Remove(name)
			return err
		}
	}
	return nil
}

func (o *OwnershipFs) MkdirAll(dir string, perm os.FileMode) error {
	cleanDir := cleanPosixPath(dir)
	if o.lstatExists(cleanDir) {
		info, err := o.base.Stat(cleanDir)
		if err == nil && info.IsDir() {
			return nil
		}
	}

	// Collect missing directory segments from deepest up to nearest existing ancestor.
	var missing []string
	cur := cleanDir
	for {
		if o.lstatExists(cur) {
			break
		}
		missing = append(missing, cur)
		parent := path.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}

	created := make([]string, 0, len(missing))
	for idx := len(missing) - 1; idx >= 0; idx-- {
		seg := missing[idx]
		if err := o.base.Mkdir(seg, perm); err != nil {
			// Handle benign concurrent creation if seg became an existing dir.
			if info, serr := o.base.Stat(seg); serr == nil && info.IsDir() {
				continue
			}
			for r := len(created) - 1; r >= 0; r-- {
				_ = o.base.Remove(created[r])
			}
			return err
		}
		created = append(created, seg)
		if err := o.policy.ApplyWithExecutor(o.base, seg, o.exec); err != nil {
			for r := len(created) - 1; r >= 0; r-- {
				_ = o.base.Remove(created[r])
			}
			return err
		}
	}
	return nil
}

func (o *OwnershipFs) Open(name string) (afero.File, error) {
	return o.base.Open(name)
}

func (o *OwnershipFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	creating := (flag & os.O_CREATE) != 0
	existed := false
	if creating {
		existed = o.lstatExists(name)
	}

	f, err := o.base.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}

	if creating && (!existed || (flag&os.O_TRUNC) != 0) {
		if applyErr := o.policy.ApplyWithExecutor(o.base, name, o.exec); applyErr != nil {
			_ = f.Close()
			if !existed {
				_ = o.base.Remove(name)
			}
			return nil, applyErr
		}
	}
	return f, nil
}

func (o *OwnershipFs) Remove(name string) error {
	return o.base.Remove(name)
}

func (o *OwnershipFs) RemoveAll(path string) error {
	return o.base.RemoveAll(path)
}

// Rename preserves existing filesystem ownership when moving/renaming on the same
// volume (per requirement: do not alter inode ownership unnecessarily on same-FS rename/move).
func (o *OwnershipFs) Rename(oldname, newname string) error {
	return o.base.Rename(oldname, newname)
}

func (o *OwnershipFs) Stat(name string) (os.FileInfo, error) {
	return o.base.Stat(name)
}

func (o *OwnershipFs) Name() string {
	return o.base.Name()
}

func (o *OwnershipFs) Chmod(name string, mode os.FileMode) error {
	return o.base.Chmod(name, mode)
}

func (o *OwnershipFs) Chown(name string, uid, gid int) error {
	return o.base.Chown(name, uid, gid)
}

func (o *OwnershipFs) Chtimes(name string, atime, mtime time.Time) error {
	return o.base.Chtimes(name, atime, mtime)
}

func (o *OwnershipFs) LstatIfPossible(name string) (os.FileInfo, bool, error) {
	if lstater, ok := o.base.(afero.Lstater); ok {
		return lstater.LstatIfPossible(name)
	}
	info, err := o.base.Stat(name)
	return info, false, err
}

func (o *OwnershipFs) RealPath(name string) (string, error) {
	if rpf, ok := o.base.(interface {
		RealPath(string) (string, error)
	}); ok {
		return rpf.RealPath(name)
	}
	return name, nil
}
