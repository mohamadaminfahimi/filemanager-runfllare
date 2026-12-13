package settings

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/B3llo/the-filebrowser/files"
	"github.com/spf13/afero"
)

var (
	invalidFilenameChars = regexp.MustCompile(`[^0-9A-Za-z@_\-.]`)

	dashes = regexp.MustCompile(`[\-]+`)
)

// MakeUserDir makes the user directory according to settings.
func (s *Settings) MakeUserDir(username, userScope, serverRoot string) (string, error) {
	return s.MakeUserDirWithPolicy(username, userScope, serverRoot, nil)
}

// MakeUserDirWithPolicy makes the user directory according to settings and
// applies policy to newly created directory segments when configured.
func (s *Settings) MakeUserDirWithPolicy(username, userScope, serverRoot string, policy *files.FileOwnerPolicy) (string, error) {
	return s.MakeUserDirWithExecutor(username, userScope, serverRoot, policy, nil)
}

// MakeUserDirWithExecutor behaves like MakeUserDirWithPolicy while optionally
// delegating ownership enforcement through an isolated ChownExecutor.
func (s *Settings) MakeUserDirWithExecutor(username, userScope, serverRoot string, policy *files.FileOwnerPolicy, exec files.ChownExecutor) (string, error) {
	userScope = strings.TrimSpace(userScope)
	if userScope == "" && s.CreateUserDir {
		username = cleanUsername(username)
		if username == "" || username == "-" || username == "." {
			log.Printf("create user: invalid user for home dir creation: [%s]", username)
			return "", errors.New("invalid user for home dir creation")
		}
		userScope = path.Join(s.UserHomeBasePath, username)
	}

	// An empty scope resolves to the server root via path.Join below.
	// Explicit "/" is rejected to force callers to pass "." for root,
	// keeping empty (legacy defaults) working with a warning.
	if userScope == "/" {
		return "", errors.New("invalid user scope: must not be \"/\", use \".\" for root")
	}
	if userScope == "" {
		log.Printf("warning: empty user scope, defaulting to server root; set an explicit scope in settings")
		userScope = "."
	}

	userScope = path.Join("/", userScope)

	var fs afero.Fs = afero.NewBasePathFs(afero.NewOsFs(), serverRoot)
	fs = files.WrapOwnershipWithExecutor(fs, policy, exec)
	if err := fs.MkdirAll(userScope, os.ModePerm); err != nil {
		return "", fmt.Errorf("failed to create user home dir: [%s]: %w", userScope, err)
	}
	return userScope, nil
}

func cleanUsername(s string) string {
	// Remove any trailing space to avoid ending on -
	s = strings.Trim(s, " ")
	s = strings.ReplaceAll(s, "..", "")

	// Replace all characters which not in the list `0-9A-Za-z@_\-.` with a dash
	s = invalidFilenameChars.ReplaceAllString(s, "-")

	// Remove any multiple dashes caused by replacements above
	s = dashes.ReplaceAllString(s, "-")
	return s
}
