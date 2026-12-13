//go:build unix

package cmd

import (
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type ownerTarget struct {
	uid     int
	gid     int
	groups  []int
	homeDir string
	label   string
}

func resolveOwnerTarget(spec string) (*ownerTarget, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}

	userPart, groupPart, hasColon := strings.Cut(spec, ":")
	userPart = strings.TrimSpace(userPart)
	groupPart = strings.TrimSpace(groupPart)
	if userPart == "" {
		return nil, fmt.Errorf("invalid owner %q: user cannot be empty", spec)
	}

	var (
		uid     int
		gid     int
		haveGID bool
		groups  []int
		homeDir string
		uObj    *user.User
	)

	if parsedUID, err := strconv.Atoi(userPart); err == nil {
		if parsedUID < 0 {
			return nil, fmt.Errorf("invalid owner %q: uid must be non-negative", spec)
		}
		uid = parsedUID
		if looked, lerr := user.LookupId(userPart); lerr == nil {
			uObj = looked
		}
	} else {
		looked, lerr := user.Lookup(userPart)
		if lerr != nil {
			return nil, fmt.Errorf("unknown owner user %q (use a valid username or numeric uid:gid): %w", userPart, lerr)
		}
		parsedUID, perr := strconv.Atoi(looked.Uid)
		if perr != nil {
			return nil, fmt.Errorf("invalid uid %q for user %q: %w", looked.Uid, userPart, perr)
		}
		uid = parsedUID
		uObj = looked
	}

	if uObj != nil {
		homeDir = uObj.HomeDir
		if parsedGID, err := strconv.Atoi(uObj.Gid); err == nil && parsedGID >= 0 {
			gid = parsedGID
			haveGID = true
		}
		if gids, err := uObj.GroupIds(); err == nil {
			for _, gs := range gids {
				if gval, gerr := strconv.Atoi(gs); gerr == nil && gval >= 0 {
					groups = append(groups, gval)
				}
			}
		}
	}

	if hasColon {
		if groupPart == "" {
			return nil, fmt.Errorf("invalid owner %q: group after ':' cannot be empty", spec)
		}
		if parsedGID, err := strconv.Atoi(groupPart); err == nil {
			if parsedGID < 0 {
				return nil, fmt.Errorf("invalid owner %q: gid must be non-negative", spec)
			}
			gid = parsedGID
			haveGID = true
		} else {
			gObj, gerr := user.LookupGroup(groupPart)
			if gerr != nil {
				return nil, fmt.Errorf("unknown owner group %q (use a valid group name or numeric gid): %w", groupPart, gerr)
			}
			parsedGID, perr := strconv.Atoi(gObj.Gid)
			if perr != nil {
				return nil, fmt.Errorf("invalid gid %q for group %q: %w", gObj.Gid, groupPart, perr)
			}
			gid = parsedGID
			haveGID = true
		}
	}

	if !haveGID {
		gid = uid
	}
	if len(groups) == 0 {
		groups = []int{gid}
	} else {
		hasPrimary := false
		for _, g := range groups {
			if g == gid {
				hasPrimary = true
				break
			}
		}
		if !hasPrimary {
			groups = append([]int{gid}, groups...)
		}
	}

	return &ownerTarget{
		uid:     uid,
		gid:     gid,
		groups:  groups,
		homeDir: homeDir,
		label:   spec,
	}, nil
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
