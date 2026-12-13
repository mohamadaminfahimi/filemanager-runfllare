package files

import (
	"fmt"
	"strings"
)

// FileOwnerMode controls how ownership is applied to newly created or replaced
// files and directories.
type FileOwnerMode string

const (
	// FileOwnerNone keeps the OS/process default ownership without explicit chown.
	FileOwnerNone FileOwnerMode = "none"
	// FileOwnerInherit copies the parent directory's UID/GID to new entries.
	FileOwnerInherit FileOwnerMode = "inherit"
	// FileOwnerExplicit applies a configured UID/GID to new entries.
	FileOwnerExplicit FileOwnerMode = "explicit"
)

// OwnerTarget represents a resolved OS user/group target for process privilege
// switching or explicit file ownership.
type OwnerTarget struct {
	UID     int
	GID     int
	Groups  []int
	HomeDir string
	Label   string
}

// FileOwnerPolicy describes how newly created or replaced entries inside a user
// filesystem should be owned.
type FileOwnerPolicy struct {
	Mode  FileOwnerMode
	UID   int
	GID   int
	Label string
}

// ParseFileOwnerPolicy parses FB_FILE_OWNER / --file-owner values:
//   - "" or "none": OS/process default behavior
//   - "inherit": inherit UID/GID from nearest existing parent directory
//   - "<user[:group]>" or "<uid[:gid]>": explicit owner resolved at runtime
func ParseFileOwnerPolicy(spec string) (*FileOwnerPolicy, error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" || strings.EqualFold(trimmed, string(FileOwnerNone)) {
		return &FileOwnerPolicy{Mode: FileOwnerNone, Label: "none"}, nil
	}
	if strings.EqualFold(trimmed, string(FileOwnerInherit)) {
		return &FileOwnerPolicy{Mode: FileOwnerInherit, Label: "inherit"}, nil
	}

	target, err := ResolveOwnerSpec(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid file owner %q: %w", spec, err)
	}
	return &FileOwnerPolicy{
		Mode:  FileOwnerExplicit,
		UID:   target.UID,
		GID:   target.GID,
		Label: trimmed,
	}, nil
}

// ShouldEnforce reports whether the policy actively sets ownership on new or
// replaced filesystem entries.
func (p *FileOwnerPolicy) ShouldEnforce() bool {
	return p != nil && (p.Mode == FileOwnerInherit || p.Mode == FileOwnerExplicit)
}
