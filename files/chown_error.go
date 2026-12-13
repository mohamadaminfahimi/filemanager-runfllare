package files

import (
	"errors"
	"fmt"
	"os"
)

var (
	// ErrChownPermissionDenied indicates DAC/directory access denial (EACCES).
	ErrChownPermissionDenied = fmt.Errorf("%w: permission denied accessing target path", os.ErrPermission)
	// ErrChownNotPermitted indicates missing privilege/CAP_CHOWN (EPERM).
	ErrChownNotPermitted = fmt.Errorf("%w: operation not permitted (missing CAP_CHOWN or privilege)", os.ErrPermission)
	// ErrChownDisallowed indicates the requested UID/GID violates the server's ownership policy.
	ErrChownDisallowed = fmt.Errorf("%w: requested owner or group is not permitted", os.ErrPermission)
	// ErrChownUnsupported indicates the storage filesystem does not support chown (ENOTSUP/EOPNOTSUPP/ENOSYS).
	ErrChownUnsupported = errors.New("ownership change is not supported by this storage backend")
	// ErrChownReadOnly indicates the storage filesystem is mounted read-only (EROFS).
	ErrChownReadOnly = errors.New("storage filesystem is read-only")
)

// ChownCapabilityInfo reports whether the running File Manager can perform
// ownership changes and why.
type ChownCapabilityInfo struct {
	CanChown      bool     `json:"canChown"`
	Mode          string   `json:"mode"`
	ProcessUID    int      `json:"processUid"`
	ProcessGID    int      `json:"processGid"`
	CapChown      bool     `json:"capChown"`
	AllowedOwners []string `json:"allowedOwners,omitempty"`
	Reason        string   `json:"reason,omitempty"`
}

// ChownErrorKind identifies structured chown failure categories across the
// worker IPC boundary and HTTP handlers.
type ChownErrorKind string

const (
	ChownErrNone             ChownErrorKind = ""
	ChownErrPermissionDenied ChownErrorKind = "eacces"
	ChownErrNotPermitted     ChownErrorKind = "eperm"
	ChownErrUnsupported      ChownErrorKind = "enotsup"
	ChownErrReadOnly         ChownErrorKind = "erofs"
	ChownErrNotExist         ChownErrorKind = "enoent"
	ChownErrDisallowed       ChownErrorKind = "disallowed"
	ChownErrInvalid          ChownErrorKind = "einval"
	ChownErrInternal         ChownErrorKind = "internal"
)

// ErrorFromKind reconstructs a typed Go error from a structured worker response.
func ErrorFromKind(kind ChownErrorKind, detail string) error {
	switch kind {
	case ChownErrNone:
		return nil
	case ChownErrPermissionDenied:
		return ErrChownPermissionDenied
	case ChownErrNotPermitted:
		return ErrChownNotPermitted
	case ChownErrDisallowed:
		if detail != "" {
			return fmt.Errorf("%w: %s", ErrChownDisallowed, detail)
		}
		return ErrChownDisallowed
	case ChownErrUnsupported:
		return ErrChownUnsupported
	case ChownErrReadOnly:
		return ErrChownReadOnly
	case ChownErrNotExist:
		return os.ErrNotExist
	case ChownErrInvalid:
		if detail != "" {
			return fmt.Errorf("%w: %s", os.ErrInvalid, detail)
		}
		return os.ErrInvalid
	default:
		if detail != "" {
			return errors.New(detail)
		}
		return errors.New("ownership change failed")
	}
}
