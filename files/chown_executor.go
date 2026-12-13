package files

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ChownExecutor performs validated ownership changes within a confined scope
// and reports runtime chown capability details.
type ChownExecutor interface {
	Chown(scopeRoot, relPath string, uid, gid int) error
	Capabilities() ChownCapabilityInfo
	Allowlist() *ChownAllowlist
	Close() error
}

// ChownAllowlist enforces which UIDs and GIDs may be assigned via File Manager
// ownership policies or chown requests.
type ChownAllowlist struct {
	allowRoot          bool
	explicitConfigured bool
	allowedUIDs        map[int]struct{}
	allowedGIDs        map[int]struct{}
	labels             []string
}

// ParseChownAllowlist builds an ownership allowlist from an optional comma/space-
// separated specification (e.g. "33:33,1000:1000" or "www-data,user").
//
// When raw is non-empty, only UIDs and GIDs resolved from raw are allowed.
// When raw is empty, non-root implicitExtras (such as FB_OWNER / FB_FILE_OWNER)
// plus the current non-root process identity and non-root OS accounts are allowed.
// UID 0 and GID 0 are always rejected unless allowRoot is true.
func ParseChownAllowlist(raw string, allowRoot bool, implicitExtras ...string) (*ChownAllowlist, error) {
	al := &ChownAllowlist{
		allowRoot:          allowRoot,
		explicitConfigured: strings.TrimSpace(raw) != "",
		allowedUIDs:        make(map[int]struct{}),
		allowedGIDs:        make(map[int]struct{}),
	}

	seenLabels := make(map[string]struct{})
	addLabel := func(label string) {
		label = strings.TrimSpace(label)
		if label == "" {
			return
		}
		if _, ok := seenLabels[label]; ok {
			return
		}
		seenLabels[label] = struct{}{}
		al.labels = append(al.labels, label)
	}

	addPair := func(uid, gid int, label string, rejectRoot bool) error {
		if rejectRoot && !allowRoot && (uid == 0 || gid == 0) {
			return fmt.Errorf("%w: root (uid/gid 0) is disallowed unless FB_CHOWN_ALLOW_ROOT=true", ErrChownDisallowed)
		}
		if uid > 0 || (allowRoot && uid == 0) {
			al.allowedUIDs[uid] = struct{}{}
		}
		if gid > 0 || (allowRoot && gid == 0) {
			al.allowedGIDs[gid] = struct{}{}
		}
		if label != "" {
			addLabel(label)
		}
		return nil
	}

	if al.explicitConfigured {
		tokens := splitAllowlistTokens(raw)
		for _, tok := range tokens {
			target, err := ResolveOwnerSpec(tok)
			if err != nil {
				return nil, fmt.Errorf("invalid FB_CHOWN_ALLOWED_OWNERS entry %q: %w", tok, err)
			}
			if target == nil {
				continue
			}
			gid := target.GID
			if !target.HasGID {
				gid = target.UID
			}
			if err := addPair(target.UID, gid, tok, true); err != nil {
				return nil, err
			}
		}
		sort.Strings(al.labels)
		return al, nil
	}

	// Implicit mode: include current process identity if non-root (or root allowed).
	procUID := os.Getuid()
	procGID := os.Getgid()
	if procUID > 0 || allowRoot {
		al.allowedUIDs[procUID] = struct{}{}
	}
	if procGID > 0 || allowRoot {
		al.allowedGIDs[procGID] = struct{}{}
	}

	// Include configured extras (e.g. FB_OWNER, FB_FILE_OWNER) safely.
	for _, extra := range implicitExtras {
		extra = strings.TrimSpace(extra)
		if extra == "" || strings.EqualFold(extra, "none") || strings.EqualFold(extra, "inherit") {
			continue
		}
		target, err := ResolveOwnerSpec(extra)
		if err != nil || target == nil {
			continue
		}
		gid := target.GID
		if !target.HasGID {
			gid = target.UID
		}
		if !allowRoot && (target.UID == 0 || gid == 0) {
			continue
		}
		al.allowedUIDs[target.UID] = struct{}{}
		al.allowedGIDs[gid] = struct{}{}
		addLabel(extra)
	}

	// Include valid non-root OS accounts so standard users such as www-data and user
	// remain selectable regardless of distro-specific UID numbering (Debian vs Alpine).
	for _, entry := range readPlatformAccounts() {
		if entry.isGroup {
			if entry.id == 0 && !allowRoot {
				continue
			}
			al.allowedGIDs[entry.id] = struct{}{}
			continue
		}
		if entry.id == 0 && !allowRoot {
			continue
		}
		al.allowedUIDs[entry.id] = struct{}{}
		if entry.gid > 0 || allowRoot {
			al.allowedGIDs[entry.gid] = struct{}{}
		}
		addLabel(entry.name)
	}

	sort.Strings(al.labels)
	return al, nil
}

func splitAllowlistTokens(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == ';'
	})
}

// Allows checks whether setting (uid, gid) — where -1 leaves a field unchanged —
// is permitted by the allowlist.
func (al *ChownAllowlist) Allows(uid, gid int) error {
	if uid < -1 || gid < -1 {
		return fmt.Errorf("%w: negative uid/gid", os.ErrInvalid)
	}
	if uid == -1 && gid == -1 {
		return nil
	}
	if al == nil {
		if uid == 0 || gid == 0 {
			return fmt.Errorf("%w: root ownership requires explicit opt-in", ErrChownDisallowed)
		}
		return nil
	}
	if !al.allowRoot && (uid == 0 || gid == 0) {
		return fmt.Errorf("%w: changing ownership to root (uid/gid 0) is disabled", ErrChownDisallowed)
	}
	if uid != -1 {
		if _, ok := al.allowedUIDs[uid]; !ok {
			return fmt.Errorf("%w: uid %d is not in allowed ownership list", ErrChownDisallowed, uid)
		}
	}
	if gid != -1 {
		if _, ok := al.allowedGIDs[gid]; !ok {
			return fmt.Errorf("%w: gid %d is not in allowed ownership list", ErrChownDisallowed, gid)
		}
	}
	return nil
}

// Labels returns a copy of configured or discovered non-root owner labels.
func (al *ChownAllowlist) Labels() []string {
	if al == nil || len(al.labels) == 0 {
		return nil
	}
	out := make([]string, len(al.labels))
	copy(out, al.labels)
	return out
}

// IsExplicit reports whether FB_CHOWN_ALLOWED_OWNERS was explicitly configured.
func (al *ChownAllowlist) IsExplicit() bool {
	return al != nil && al.explicitConfigured
}

// AllowRoot reports whether UID/GID 0 is permitted by policy.
func (al *ChownAllowlist) AllowRoot() bool {
	return al != nil && al.allowRoot
}

// FilterOwners returns only usernames or groups permitted by this allowlist.
func (al *ChownAllowlist) FilterOwners(users, groups []string, lookupUID func(string) (int, bool), lookupGID func(string) (int, bool)) ([]string, []string) {
	if al == nil {
		return users, groups
	}
	var outUsers []string
	for _, u := range users {
		if uid, ok := lookupUID(u); ok {
			if al.Allows(uid, -1) == nil {
				outUsers = append(outUsers, u)
			}
		}
	}
	var outGroups []string
	for _, g := range groups {
		if gid, ok := lookupGID(g); ok {
			if al.Allows(-1, gid) == nil {
				outGroups = append(outGroups, g)
			}
		}
	}
	return outUsers, outGroups
}

type platformAccount struct {
	name    string
	id      int
	gid     int
	isGroup bool
}

// ResolveConfinedTarget validates and resolves relPath strictly inside scopeRoot
// without traversing or targeting symbolic links.
func ResolveConfinedTarget(scopeRoot, relPath string) (string, error) {
	if strings.ContainsRune(scopeRoot, '\x00') || strings.ContainsRune(relPath, '\x00') {
		return "", fmt.Errorf("%w: null byte in path", ErrChownDisallowed)
	}
	cleanScope := filepath.Clean(scopeRoot)
	if !filepath.IsAbs(cleanScope) {
		return "", fmt.Errorf("%w: scope root must be absolute", os.ErrInvalid)
	}
	evalScope, err := filepath.EvalSymlinks(cleanScope)
	if err != nil {
		_, classified := ClassifyChownError(err)
		return "", classified
	}
	scopeInfo, err := os.Lstat(evalScope)
	if err != nil {
		_, classified := ClassifyChownError(err)
		return "", classified
	}
	if !scopeInfo.IsDir() {
		return "", fmt.Errorf("%w: scope root is not a directory", os.ErrInvalid)
	}

	slashRel := filepath.ToSlash(strings.TrimSpace(relPath))
	slashRel = strings.TrimPrefix(slashRel, "/")
	if slashRel == "" || slashRel == "." {
		return evalScope, nil
	}

	cur := evalScope
	parts := strings.Split(slashRel, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." || strings.ContainsRune(seg, '/') || strings.ContainsRune(seg, filepath.Separator) {
			return "", fmt.Errorf("%w: path traversal is not allowed", ErrChownDisallowed)
		}
		cur = filepath.Join(cur, seg)
		info, lerr := os.Lstat(cur)
		if lerr != nil {
			_, classified := ClassifyChownError(lerr)
			return "", classified
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: symlinks cannot be traversed or chowned", ErrChownDisallowed)
		}
	}

	relCheck, rerr := filepath.Rel(evalScope, cur)
	if rerr != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: path escapes authorized scope", ErrChownDisallowed)
	}

	return cur, nil
}

// VerifySubScope checks that scopeRoot is equal to or strictly inside serverRoot
// without escaping through symlinks.
func VerifySubScope(serverRoot, scopeRoot string) (string, error) {
	if strings.TrimSpace(serverRoot) == "" {
		return "", fmt.Errorf("%w: server root is empty", os.ErrInvalid)
	}
	evalServer, err := filepath.EvalSymlinks(filepath.Clean(serverRoot))
	if err != nil {
		_, classified := ClassifyChownError(err)
		return "", classified
	}
	evalScope, err := filepath.EvalSymlinks(filepath.Clean(scopeRoot))
	if err != nil {
		_, classified := ClassifyChownError(err)
		return "", classified
	}
	rel, err := filepath.Rel(evalServer, evalScope)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: scope outside server root", ErrChownDisallowed)
	}
	return evalScope, nil
}

func formatIDPair(uid, gid int) string {
	return strconv.Itoa(uid) + ":" + strconv.Itoa(gid)
}
