//go:build !unix

package cmd

import (
	"fmt"
	"strings"
)

func applyProcessOwner(spec string, _ []string, _ []string) error {
	if strings.TrimSpace(spec) == "" {
		return nil
	}
	return fmt.Errorf("running under a configured OS owner (%q) is only supported on Unix systems", spec)
}
