//go:build unix

package files

import (
	"bufio"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

var (
	unsupportedChownDevs sync.Map // uint64 (Stat_t.Dev) -> struct{}
)

// DetectProcessCapChown checks whether the current process holds CAP_CHOWN
// (effective capability bit 0 on Linux via /proc/self/status, or euid == 0 on
// non-Linux Unix systems).
func DetectProcessCapChown() bool {
	if os.Geteuid() == 0 {
		return true
	}

	f, err := os.Open("/proc/self/status")
	if err != nil {
		return false
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "CapEff:") {
			continue
		}
		hexVal := strings.TrimSpace(strings.TrimPrefix(line, "CapEff:"))
		mask, perr := strconv.ParseUint(hexVal, 16, 64)
		if perr != nil {
			return false
		}
		// CAP_CHOWN is capability 0 (bitmask 1).
		return (mask & 1) != 0
	}
	return false
}

// ClassifyChownError converts raw OS/syscall chown errors into typed sentinel
// errors without exposing raw host filesystem paths.
func ClassifyChownError(err error) (ChownErrorKind, error) {
	if err == nil {
		return ChownErrNone, nil
	}
	switch {
	case errors.Is(err, ErrChownDisallowed):
		return ChownErrDisallowed, ErrChownDisallowed
	case errors.Is(err, ErrChownUnsupported),
		errors.Is(err, syscall.ENOTSUP),
		errors.Is(err, syscall.EOPNOTSUPP),
		errors.Is(err, syscall.ENOSYS):
		return ChownErrUnsupported, ErrChownUnsupported
	case errors.Is(err, ErrChownReadOnly), errors.Is(err, syscall.EROFS):
		return ChownErrReadOnly, ErrChownReadOnly
	case errors.Is(err, ErrChownNotPermitted), errors.Is(err, syscall.EPERM):
		return ChownErrNotPermitted, ErrChownNotPermitted
	case errors.Is(err, ErrChownPermissionDenied), errors.Is(err, syscall.EACCES):
		return ChownErrPermissionDenied, ErrChownPermissionDenied
	case os.IsNotExist(err), errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ENOENT):
		return ChownErrNotExist, os.ErrNotExist
	case errors.Is(err, syscall.EINVAL):
		return ChownErrInvalid, os.ErrInvalid
	case os.IsPermission(err), errors.Is(err, os.ErrPermission):
		return ChownErrNotPermitted, ErrChownNotPermitted
	default:
		return ChownErrInternal, err
	}
}

func devForPath(realPath string) (uint64, bool) {
	info, err := os.Lstat(realPath)
	if err != nil {
		return 0, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, false
	}
	return uint64(st.Dev), true
}

// MarkChownUnsupported records that the filesystem backing realPath does not
// support chown so subsequent operations fail fast without repeated retries.
func MarkChownUnsupported(realPath string) {
	if dev, ok := devForPath(realPath); ok {
		unsupportedChownDevs.Store(dev, struct{}{})
	}
}

// IsChownUnsupported reports whether the filesystem backing realPath was
// previously detected as not supporting chown.
func IsChownUnsupported(realPath string) bool {
	dev, ok := devForPath(realPath)
	if !ok {
		return false
	}
	_, found := unsupportedChownDevs.Load(dev)
	return found
}

// ClearChownUnsupportedCache clears cached unsupported device flags (for tests).
func ClearChownUnsupportedCache() {
	unsupportedChownDevs.Range(func(k, _ any) bool {
		unsupportedChownDevs.Delete(k)
		return true
	})
}
