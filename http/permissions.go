package fbhttp

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	fberrors "github.com/B3llo/the-filebrowser/errors"
	"github.com/B3llo/the-filebrowser/files"
	"github.com/spf13/afero"
)

type permissionsRequest struct {
	Paths     []string `json:"paths"`
	Mode      string   `json:"mode"`
	Owner     string   `json:"owner"`
	Group     string   `json:"group"`
	Recursive bool     `json:"recursive"`
}

type permissionsResponse struct {
	Updated int `json:"updated"`
}

type ownersResponse struct {
	Users        []string                   `json:"users"`
	Groups       []string                   `json:"groups"`
	Capabilities *files.ChownCapabilityInfo `json:"capabilities,omitempty"`
}

func (d *data) chownAllowlist() *files.ChownAllowlist {
	if d.server != nil && d.server.ChownAllowlist != nil {
		return d.server.ChownAllowlist
	}
	var fileOwner string
	if d.server != nil {
		fileOwner = d.server.FileOwner
	}
	al, _ := files.ParseChownAllowlist("", false, fileOwner)
	return al
}

func (d *data) chownExecutor() files.ChownExecutor {
	if d.server != nil && d.server.ChownExecutor != nil {
		return d.server.ChownExecutor
	}
	return files.NewDirectChownExecutor(d.chownAllowlist())
}

func hasTraversalSegment(raw string) bool {
	normalized := strings.ReplaceAll(raw, "\\", "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func parseOctalMode(raw string) (os.FileMode, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "0o")
	s = strings.TrimPrefix(s, "0O")
	if s == "" {
		return 0, fmt.Errorf("empty mode: %w", fberrors.ErrInvalidRequestParams)
	}
	parsed, err := strconv.ParseUint(s, 8, 32)
	if err != nil || parsed > 0o7777 {
		return 0, fmt.Errorf("invalid mode %q: %w", raw, fberrors.ErrInvalidRequestParams)
	}
	return os.FileMode(parsed), nil
}

func applyPermSingle(afs afero.Fs, exec files.ChownExecutor, scopeRoot string, target string, hasMode bool, mode os.FileMode, hasOwner bool, uid, gid int) error {
	// Change ownership before mode so setuid/setgid bits (if any) are not
	// cleared by a subsequent chown.
	if hasOwner {
		if exec != nil && scopeRoot != "" {
			if err := exec.Chown(scopeRoot, target, uid, gid); err != nil {
				return err
			}
		} else {
			if err := afs.Chown(target, uid, gid); err != nil {
				_, classified := files.ClassifyChownError(err)
				return classified
			}
		}
	}
	if hasMode {
		if err := afs.Chmod(target, mode); err != nil {
			_, classified := files.ClassifyChownError(err)
			return classified
		}
	}
	return nil
}

var resourceOwnersHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	if d.user == nil || !d.user.Perm.Admin {
		return http.StatusForbidden, nil
	}
	allowlist := d.chownAllowlist()
	exec := d.chownExecutor()
	osUsers, osGroups := files.ListOSUsersAndGroups()
	osUsers, osGroups = allowlist.FilterOwners(
		osUsers,
		osGroups,
		func(name string) (int, bool) {
			uid, err := files.ResolveUserID(name)
			return uid, err == nil && uid >= 0
		},
		func(name string) (int, bool) {
			gid, err := files.ResolveGroupID(name)
			return gid, err == nil && gid >= 0
		},
	)
	caps := exec.Capabilities()
	return renderJSON(w, r, &ownersResponse{
		Users:        osUsers,
		Groups:       osGroups,
		Capabilities: &caps,
	})
})

var resourcePermissionsHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req permissionsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return http.StatusBadRequest, err
	}

	if len(req.Paths) == 0 {
		return http.StatusBadRequest, fmt.Errorf("paths must not be empty: %w", fberrors.ErrInvalidRequestParams)
	}

	var (
		hasMode    bool
		targetMode os.FileMode
	)
	if strings.TrimSpace(req.Mode) != "" {
		if !d.user.Perm.Modify {
			return http.StatusForbidden, nil
		}
		parsed, err := parseOctalMode(req.Mode)
		if err != nil {
			return http.StatusBadRequest, err
		}
		hasMode = true
		targetMode = parsed
	}

	allowlist := d.chownAllowlist()
	exec := d.chownExecutor()
	hasOwner := strings.TrimSpace(req.Owner) != ""
	hasGroup := strings.TrimSpace(req.Group) != ""
	uid, gid := -1, -1
	if hasOwner || hasGroup {
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		var err error
		uid, err = files.ResolveUserID(req.Owner)
		if err != nil {
			return http.StatusBadRequest, fmt.Errorf("%w: %w", err, fberrors.ErrInvalidRequestParams)
		}
		gid, err = files.ResolveGroupID(req.Group)
		if err != nil {
			return http.StatusBadRequest, fmt.Errorf("%w: %w", err, fberrors.ErrInvalidRequestParams)
		}
		if err := allowlist.Allows(uid, gid); err != nil {
			log.Printf("permissions: disallowed owner/group request (owner=%q uid=%d, group=%q gid=%d): %v", req.Owner, uid, req.Group, gid, err)
			http.Error(w, "requested owner or group is not permitted by ownership policy", http.StatusForbidden)
			return 0, nil
		}
	}

	if !hasMode && !hasOwner && !hasGroup {
		return http.StatusBadRequest, fmt.Errorf("at least one of mode, owner, or group must be provided: %w", fberrors.ErrInvalidRequestParams)
	}

	lstater, hasLstat := d.user.Fs.(afero.Lstater)
	cleaned := make([]string, 0, len(req.Paths))
	for _, rawP := range req.Paths {
		if unescaped, err := url.PathUnescape(rawP); err == nil {
			rawP = unescaped
		}
		if hasTraversalSegment(rawP) {
			http.Error(w, "path traversal is not allowed", http.StatusForbidden)
			return 0, nil
		}
		p := cleanUserPath(rawP)
		if rel, gg, ok := tryGrantScope(p, d, false); ok {
			if hasOwner || hasGroup {
				return http.StatusForbidden, nil
			}
			if status, allow := grantWriteStatus(gg); !allow {
				return status, nil
			}
			p = rel
		}
		if p == "/" || !d.Check(p) {
			return http.StatusForbidden, nil
		}
		if hasLstat {
			linfo, _, lerr := lstater.LstatIfPossible(p)
			if lerr != nil {
				return errToStatus(lerr), lerr
			}
			if files.IsSymlink(linfo.Mode()) {
				http.Error(w, "cannot modify ownership or permissions of symbolic links", http.StatusForbidden)
				return 0, nil
			}
		} else if _, err := d.user.Fs.Stat(p); err != nil {
			return errToStatus(err), err
		}
		cleaned = append(cleaned, p)
	}

	var scopeRoot string
	if rpf, ok := d.user.Fs.(interface {
		RealPath(string) (string, error)
	}); ok {
		if sr, rerr := rpf.RealPath("/"); rerr == nil && filepath.IsAbs(sr) {
			scopeRoot = sr
		}
	}

	updated := 0
	for _, p := range cleaned {
		err := d.RunHook(func() error {
			info, err := d.user.Fs.Stat(p)
			if err != nil {
				return err
			}
			if !req.Recursive || !info.IsDir() {
				if err := applyPermSingle(d.user.Fs, exec, scopeRoot, p, hasMode, targetMode, hasOwner || hasGroup, uid, gid); err != nil {
					return err
				}
				updated++
				return nil
			}

			skipTrash := hideTrash(p)
			return afero.Walk(d.user.Fs, p, func(sub string, subInfo os.FileInfo, walkErr error) error {
				if walkErr != nil {
					if sub != p && os.IsPermission(walkErr) {
						if bp := files.BasePath(d.user.Fs); bp != nil {
							if linfo, _, lerr := bp.LstatIfPossible(sub); lerr == nil && files.IsSymlink(linfo.Mode()) {
								return nil
							}
						}
					}
					return walkErr
				}
				if sub != p && skipTrash && isTrashPath(sub) {
					if subInfo != nil && subInfo.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if !d.Check(sub) {
					if subInfo != nil && subInfo.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if hasLstat {
					if linfo, _, lerr := lstater.LstatIfPossible(sub); lerr == nil && files.IsSymlink(linfo.Mode()) {
						if subInfo != nil && subInfo.IsDir() {
							return filepath.SkipDir
						}
						return nil
					}
				} else if subInfo != nil && files.IsSymlink(subInfo.Mode()) {
					return nil
				}

				if err := applyPermSingle(d.user.Fs, exec, scopeRoot, sub, hasMode, targetMode, hasOwner || hasGroup, uid, gid); err != nil {
					return err
				}
				updated++
				return nil
			})
		}, "permissions", p, "", d.user)
		if err != nil {
			switch {
			case errors.Is(err, files.ErrChownUnsupported):
				log.Printf("permissions: ownership changes unsupported for %q: %v", p, err)
				http.Error(w, "ownership changes are not supported by the underlying storage backend", http.StatusNotImplemented)
				return 0, nil
			case errors.Is(err, files.ErrChownReadOnly):
				log.Printf("permissions: read-only storage for %q: %v", p, err)
				http.Error(w, "cannot update ownership or permissions: storage filesystem is read-only", http.StatusForbidden)
				return 0, nil
			case errors.Is(err, files.ErrChownDisallowed):
				log.Printf("permissions: disallowed change for %q (owner=%q, group=%q): %v", p, req.Owner, req.Group, err)
				http.Error(w, "requested owner, group, or target path is not permitted", http.StatusForbidden)
				return 0, nil
			case errors.Is(err, files.ErrChownNotPermitted):
				log.Printf("permissions: operation not permitted (EPERM) for %q (owner=%q, group=%q): %v", p, req.Owner, req.Group, err)
				http.Error(w, "operation not permitted changing ownership (process lacks CAP_CHOWN or ownership worker privilege)", http.StatusForbidden)
				return 0, nil
			case errors.Is(err, files.ErrChownPermissionDenied):
				log.Printf("permissions: permission denied (EACCES) for %q (owner=%q, group=%q): %v", p, req.Owner, req.Group, err)
				http.Error(w, "permission denied accessing target path", http.StatusForbidden)
				return 0, nil
			case os.IsPermission(err), errors.Is(err, os.ErrPermission):
				log.Printf("permissions: denied changing %q (mode=%v, owner=%q, group=%q): %v", p, hasMode, req.Owner, req.Group, err)
				msg := "permission denied updating file permissions"
				if hasOwner || hasGroup {
					msg = "permission denied changing owner/group (process lacks required privileges)"
				}
				http.Error(w, msg, http.StatusForbidden)
				return 0, nil
			default:
				return errToStatus(err), err
			}
		}
	}

	return renderJSON(w, r, &permissionsResponse{Updated: updated})
})
