package fbhttp

import (
	"encoding/json"
	"errors"
	"fmt"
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
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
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

func applyPermSingle(afs afero.Fs, target string, hasMode bool, mode os.FileMode, hasOwner bool, uid, gid int) error {
	// Change ownership before mode so setuid/setgid bits (if any) are not
	// cleared by a subsequent chown.
	if hasOwner {
		if err := afs.Chown(target, uid, gid); err != nil {
			return err
		}
	}
	if hasMode {
		if err := afs.Chmod(target, mode); err != nil {
			return err
		}
	}
	return nil
}

var resourceOwnersHandler = withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
	if d.user == nil || !d.user.Perm.Admin {
		return http.StatusForbidden, nil
	}
	osUsers, osGroups := files.ListOSUsersAndGroups()
	return renderJSON(w, r, &ownersResponse{
		Users:  osUsers,
		Groups: osGroups,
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
	}

	if !hasMode && !hasOwner && !hasGroup {
		return http.StatusBadRequest, fmt.Errorf("at least one of mode, owner, or group must be provided: %w", fberrors.ErrInvalidRequestParams)
	}

	cleaned := make([]string, 0, len(req.Paths))
	for _, rawP := range req.Paths {
		if unescaped, err := url.PathUnescape(rawP); err == nil {
			rawP = unescaped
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
		if _, err := d.user.Fs.Stat(p); err != nil {
			return errToStatus(err), err
		}
		cleaned = append(cleaned, p)
	}

	updated := 0
	for _, p := range cleaned {
		err := d.RunHook(func() error {
			info, err := d.user.Fs.Stat(p)
			if err != nil {
				return err
			}
			if !req.Recursive || !info.IsDir() {
				if err := applyPermSingle(d.user.Fs, p, hasMode, targetMode, hasOwner || hasGroup, uid, gid); err != nil {
					return err
				}
				updated++
				return nil
			}

			skipTrash := hideTrash(p)
			lstater, hasLstat := d.user.Fs.(afero.Lstater)
			return afero.Walk(d.user.Fs, p, func(sub string, subInfo os.FileInfo, walkErr error) error {
				if walkErr != nil {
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

				if err := applyPermSingle(d.user.Fs, sub, hasMode, targetMode, hasOwner || hasGroup, uid, gid); err != nil {
					return err
				}
				updated++
				return nil
			})
		}, "permissions", p, "", d.user)
		if err != nil {
			if os.IsPermission(err) || errors.Is(err, os.ErrPermission) {
				msg := err.Error()
				if hasOwner || hasGroup {
					msg = fmt.Sprintf("permission denied changing owner/group (%v). Ensure File Browser runs as root or with sufficient privileges.", err)
				}
				http.Error(w, msg, http.StatusForbidden)
				return 0, nil
			}
			return errToStatus(err), err
		}
	}

	return renderJSON(w, r, &permissionsResponse{Updated: updated})
})
