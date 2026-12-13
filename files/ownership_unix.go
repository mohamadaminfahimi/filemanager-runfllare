//go:build unix

package files

import (
	"bufio"
	"fmt"
	"os"
	"os/user"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

const maxOwnershipCacheEntries = 4096

var (
	uidNameCache sync.Map // int -> string
	gidNameCache sync.Map // int -> string
)

func cacheSizeOk(m *sync.Map) bool {
	count := 0
	m.Range(func(_, _ any) bool {
		count++
		return count < maxOwnershipCacheEntries
	})
	return count < maxOwnershipCacheEntries
}

func lookupUserName(uid int) string {
	if cached, ok := uidNameCache.Load(uid); ok {
		return cached.(string)
	}
	name := strconv.Itoa(uid)
	if u, err := user.LookupId(name); err == nil && u != nil && u.Username != "" {
		name = u.Username
	}
	if cacheSizeOk(&uidNameCache) {
		uidNameCache.Store(uid, name)
	}
	return name
}

func lookupGroupName(gid int) string {
	if cached, ok := gidNameCache.Load(gid); ok {
		return cached.(string)
	}
	name := strconv.Itoa(gid)
	if g, err := user.LookupGroupId(name); err == nil && g != nil && g.Name != "" {
		name = g.Name
	}
	if cacheSizeOk(&gidNameCache) {
		gidNameCache.Store(gid, name)
	}
	return name
}

func populateOwnership(f *FileInfo, info os.FileInfo) {
	if f == nil || info == nil {
		return
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return
	}
	uid := int(st.Uid)
	gid := int(st.Gid)
	f.UID = &uid
	f.GID = &gid
	f.Owner = lookupUserName(uid)
	f.Group = lookupGroupName(gid)
}

// ResolveUserID resolves a username or numeric UID string to an integer UID.
// Empty input returns -1 (no change).
func ResolveUserID(spec string) (int, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return -1, nil
	}
	if uid, err := strconv.Atoi(spec); err == nil {
		if uid < 0 {
			return -1, fmt.Errorf("invalid uid: %d", uid)
		}
		return uid, nil
	}
	u, err := user.Lookup(spec)
	if err != nil {
		return -1, fmt.Errorf("unknown user %q: %w", spec, err)
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return -1, fmt.Errorf("invalid uid %q for user %q: %w", u.Uid, spec, err)
	}
	return uid, nil
}

// ResolveGroupID resolves a group name or numeric GID string to an integer GID.
// Empty input returns -1 (no change).
func ResolveGroupID(spec string) (int, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return -1, nil
	}
	if gid, err := strconv.Atoi(spec); err == nil {
		if gid < 0 {
			return -1, fmt.Errorf("invalid gid: %d", gid)
		}
		return gid, nil
	}
	g, err := user.LookupGroup(spec)
	if err != nil {
		return -1, fmt.Errorf("unknown group %q: %w", spec, err)
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return -1, fmt.Errorf("invalid gid %q for group %q: %w", g.Gid, spec, err)
	}
	return gid, nil
}

func readColonFirstField(filePath string) []string {
	f, err := os.Open(filePath)
	if err != nil {
		return nil
	}
	defer f.Close()

	seen := make(map[string]struct{})
	var items []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, _, ok := strings.Cut(line, ":")
		if !ok || name == "" {
			continue
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		items = append(items, name)
	}
	sort.Strings(items)
	return items
}

// ListOSUsersAndGroups returns sorted user and group names from /etc/passwd
// and /etc/group when available.
func ListOSUsersAndGroups() (users []string, groups []string) {
	return readColonFirstField("/etc/passwd"), readColonFirstField("/etc/group")
}
