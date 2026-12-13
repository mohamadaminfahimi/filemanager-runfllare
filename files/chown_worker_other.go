//go:build !unix

package files

import (
	"errors"
	"os"
)

func readPlatformAccounts() []platformAccount {
	return nil
}

// DirectChownExecutor reports unsupported ownership changes on non-Unix platforms.
type DirectChownExecutor struct {
	allowlist *ChownAllowlist
}

func NewDirectChownExecutor(allowlist *ChownAllowlist) *DirectChownExecutor {
	return &DirectChownExecutor{allowlist: allowlist}
}

func (e *DirectChownExecutor) Allowlist() *ChownAllowlist {
	return e.allowlist
}

func (e *DirectChownExecutor) Close() error {
	return nil
}

func (e *DirectChownExecutor) Capabilities() ChownCapabilityInfo {
	return ChownCapabilityInfo{
		CanChown:      false,
		Mode:          "unsupported",
		ProcessUID:    os.Geteuid(),
		ProcessGID:    os.Getegid(),
		CapChown:      false,
		AllowedOwners: e.allowlist.Labels(),
		Reason:        "POSIX ownership changes are only supported on Unix systems.",
	}
}

func (e *DirectChownExecutor) Chown(_, _ string, _, _ int) error {
	return ErrChownUnsupported
}

func StartChownWorker(_, _, _ string, _ bool, _ *ChownAllowlist, _ ...string) (ChownExecutor, error) {
	return nil, ErrChownUnsupported
}

func RunChownWorker(_ uintptr, _ string, _ *ChownAllowlist) error {
	return errors.New("ownership worker is only supported on Unix systems")
}
