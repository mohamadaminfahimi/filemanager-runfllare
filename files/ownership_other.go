//go:build !unix

package files

import (
	"fmt"
	"os"
)

func populateOwnership(_ *FileInfo, _ os.FileInfo) {}

// ResolveUserID is unsupported on non-Unix platforms.
func ResolveUserID(spec string) (int, error) {
	if spec == "" {
		return -1, nil
	}
	return -1, fmt.Errorf("changing file owner is only supported on Unix systems")
}

// ResolveGroupID is unsupported on non-Unix platforms.
func ResolveGroupID(spec string) (int, error) {
	if spec == "" {
		return -1, nil
	}
	return -1, fmt.Errorf("changing file group is only supported on Unix systems")
}

// ListOSUsersAndGroups returns empty slices on non-Unix platforms.
func ListOSUsersAndGroups() ([]string, []string) {
	return nil, nil
}
