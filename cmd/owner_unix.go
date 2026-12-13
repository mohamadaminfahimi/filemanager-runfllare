//go:build unix

package cmd

import (
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"syscall"

	"github.com/B3llo/the-filebrowser/files"
)

type ownerTarget struct {
	uid     int
	gid     int
	groups  []int
	homeDir string
	label   string
}

func resolveOwnerTarget(spec string) (*ownerTarget, error) {
	resolved, err := files.ResolveOwnerSpec(spec)
	if err != nil || resolved == nil {
		return nil, err
	}
	return &ownerTarget{
		uid:     resolved.UID,
		gid:     resolved.GID,
		groups:  resolved.Groups,
		homeDir: resolved.HomeDir,
		label:   resolved.Label,
	}, nil
}

// validateProcessOwner verifies early during startup that a configured process
// owner is valid and can be honored under the current privileges, preventing
// unintended root execution when privilege dropping is requested.
func validateProcessOwner(spec string) error {
	target, err := resolveOwnerTarget(spec)
	if err != nil || target == nil {
		return err
	}
	curUID := os.Geteuid()
	curGID := os.Getegid()
	if curUID != 0 && (curUID != target.uid || curGID != target.gid) {
		return fmt.Errorf(
			"cannot switch process owner to %q (uid=%d, gid=%d): current process is not root (euid=%d, egid=%d)",
			spec, target.uid, target.gid, curUID, curGID,
		)
	}
	return nil
}

func chownPath(p string, uid, gid int, recursive bool) {
	if p == "" {
		return
	}
	info, err := os.Lstat(p)
	if err != nil {
		return
	}
	if !recursive || !info.IsDir() {
		if cerr := os.Chown(p, uid, gid); cerr != nil {
			log.Printf("WARNING: could not chown %s to %d:%d: %v", p, uid, gid, cerr)
		}
		return
	}
	_ = filepath.WalkDir(p, func(sub string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if cerr := os.Chown(sub, uid, gid); cerr != nil {
			log.Printf("WARNING: could not chown %s to %d:%d: %v", sub, uid, gid, cerr)
		}
		return nil
	})
}

func applyProcessOwner(spec string, singlePaths []string, recursivePaths []string) error {
	target, err := resolveOwnerTarget(spec)
	if err != nil || target == nil {
		return err
	}

	curUID := os.Geteuid()
	curGID := os.Getegid()
	if curUID != 0 {
		if curUID == target.uid && curGID == target.gid {
			log.Printf("Running under configured owner %s (uid=%d, gid=%d)", target.label, target.uid, target.gid)
			return nil
		}
		return fmt.Errorf(
			"cannot switch process owner to %q (uid=%d, gid=%d): current process is not root (euid=%d, egid=%d)",
			spec, target.uid, target.gid, curUID, curGID,
		)
	}

	if target.uid == 0 && target.gid == 0 {
		log.Printf("Running under configured owner %s (uid=0, gid=0)", target.label)
		return nil
	}

	for _, p := range singlePaths {
		chownPath(p, target.uid, target.gid, false)
	}
	for _, p := range recursivePaths {
		chownPath(p, target.uid, target.gid, true)
	}

	if err := syscall.Setgroups(target.groups); err != nil {
		return fmt.Errorf("failed to set supplementary groups for %q: %w", spec, err)
	}
	if err := syscall.Setgid(target.gid); err != nil {
		return fmt.Errorf("failed to set gid %d for %q: %w", target.gid, spec, err)
	}
	if err := syscall.Setuid(target.uid); err != nil {
		return fmt.Errorf("failed to set uid %d for %q: %w", target.uid, spec, err)
	}
	if os.Geteuid() != target.uid || os.Getegid() != target.gid {
		return fmt.Errorf("privilege drop verification failed: got uid=%d gid=%d, want uid=%d gid=%d",
			os.Geteuid(), os.Getegid(), target.uid, target.gid)
	}

	if target.homeDir != "" {
		_ = os.Setenv("HOME", target.homeDir)
	}

	log.Printf("Dropped privileges to owner %s (uid=%d, gid=%d)", target.label, target.uid, target.gid)
	return nil
}
