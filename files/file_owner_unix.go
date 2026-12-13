//go:build unix

package files

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/afero"
)

// ResolveOwnerSpec resolves "user", "user:group", "uid", "uid:gid", "user:gid",
// or "uid:group" dynamically against the host/container OS user & group database.
func ResolveOwnerSpec(spec string) (*OwnerTarget, error) {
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

	return &OwnerTarget{
		UID:     uid,
		GID:     gid,
		Groups:  groups,
		HomeDir: homeDir,
		Label:   spec,
	}, nil
}

func statOwnership(info os.FileInfo) (int, int, bool) {
	if info == nil {
		return 0, 0, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}

func lstatOrStat(afs afero.Fs, name string) (os.FileInfo, error) {
	if lstater, ok := afs.(afero.Lstater); ok {
		info, _, err := lstater.LstatIfPossible(name)
		return info, err
	}
	return afs.Stat(name)
}

func (p *FileOwnerPolicy) resolveTarget(afs afero.Fs, targetPath string) (uid, gid int, apply bool, err error) {
	if !p.ShouldEnforce() {
		return 0, 0, false, nil
	}
	if p.Mode == FileOwnerExplicit {
		return p.UID, p.GID, true, nil
	}

	// FileOwnerInherit: climb parent chain inside afs until an existing directory is found.
	cur := path.Dir(cleanPosixPath(targetPath))
	for i := 0; i < 256; i++ {
		info, serr := lstatOrStat(afs, cur)
		if serr == nil && info != nil {
			u, g, ok := statOwnership(info)
			if !ok {
				return 0, 0, false, nil
			}
			return u, g, true, nil
		}
		if errors.Is(serr, os.ErrPermission) {
			return 0, 0, false, serr
		}
		parent := path.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return 0, 0, false, fmt.Errorf("could not determine parent directory ownership")
}

// Apply sets the configured ownership on targetPath within afs according to the
// policy. On failure, technical details are logged server-side and a sanitized
// error without host filesystem paths is returned.
func (p *FileOwnerPolicy) Apply(afs afero.Fs, targetPath string) error {
	return p.ApplyWithExecutor(afs, targetPath, nil)
}

// ApplyWithExecutor sets the configured ownership on targetPath within afs,
// delegating to exec when available and skipping redundant chown calls when the
// target already matches the desired ownership.
func (p *FileOwnerPolicy) ApplyWithExecutor(afs afero.Fs, targetPath string, exec ChownExecutor) error {
	uid, gid, apply, err := p.resolveTarget(afs, targetPath)
	if err != nil || !apply {
		return err
	}

	if info, lerr := lstatOrStat(afs, targetPath); lerr == nil && info != nil {
		if curUID, curGID, ok := statOwnership(info); ok && curUID == uid && curGID == gid {
			return nil
		}
	}

	if exec != nil {
		if rpf, ok := afs.(interface {
			RealPath(string) (string, error)
		}); ok {
			if scopeRoot, rerr := rpf.RealPath("/"); rerr == nil && filepath.IsAbs(scopeRoot) {
				if cerr := exec.Chown(scopeRoot, targetPath, uid, gid); cerr != nil {
					log.Printf("ownership: failed to apply %d:%d via executor on %q: %v", uid, gid, targetPath, cerr)
					return cerr
				}
				return nil
			}
		}
	}

	var realTarget string
	if rpf, ok := afs.(interface {
		RealPath(string) (string, error)
	}); ok {
		if resolved, rerr := rpf.RealPath(targetPath); rerr == nil {
			realTarget = resolved
			if IsChownUnsupported(realTarget) {
				return ErrChownUnsupported
			}
		}
	}

	if err := afs.Chown(targetPath, uid, gid); err != nil {
		log.Printf("ownership: failed to chown %q to %d:%d: %v", targetPath, uid, gid, err)
		kind, classified := ClassifyChownError(err)
		if kind == ChownErrUnsupported && realTarget != "" {
			MarkChownUnsupported(realTarget)
		}
		if kind == ChownErrNotPermitted || kind == ChownErrPermissionDenied ||
			kind == ChownErrUnsupported || kind == ChownErrReadOnly || kind == ChownErrDisallowed {
			return classified
		}
		return fmt.Errorf("failed to apply file ownership %d:%d", uid, gid)
	}
	return nil
}
