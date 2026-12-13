//go:build !unix

package files

import "os"

// DetectProcessCapChown always returns false on non-Unix platforms.
func DetectProcessCapChown() bool {
	return false
}

// ClassifyChownError classifies errors on non-Unix platforms.
func ClassifyChownError(err error) (ChownErrorKind, error) {
	if err == nil {
		return ChownErrNone, nil
	}
	if os.IsPermission(err) {
		return ChownErrNotPermitted, ErrChownNotPermitted
	}
	if os.IsNotExist(err) {
		return ChownErrNotExist, os.ErrNotExist
	}
	return ChownErrUnsupported, ErrChownUnsupported
}

func MarkChownUnsupported(_ string) {}
func IsChownUnsupported(_ string) bool {
	return false
}
func ClearChownUnsupportedCache() {}
