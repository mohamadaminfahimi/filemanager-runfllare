//go:build !unix

package cmd

import (
	"fmt"
	"strings"
)

func validateProcessOwner(spec string) error {
	if strings.TrimSpace(spec) == "" {
		return nil
	}
	return fmt.Errorf("running under a configured OS owner (%q) is only supported on Unix systems", spec)
}

func applyProcessOwner(spec string, _ []string, _ []string) error {
	return validateProcessOwner(spec)
}
