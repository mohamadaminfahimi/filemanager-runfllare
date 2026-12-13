//go:build !unix

package files

import (
	"fmt"

	"github.com/spf13/afero"
)

// ResolveOwnerSpec is unsupported on non-Unix platforms.
func ResolveOwnerSpec(spec string) (*OwnerTarget, error) {
	if spec == "" {
		return nil, nil
	}
	return nil, fmt.Errorf("owner resolution is only supported on Unix systems")
}

// Apply returns an error when active ownership enforcement is configured on non-Unix platforms.
func (p *FileOwnerPolicy) Apply(_ afero.Fs, _ string) error {
	if p.ShouldEnforce() {
		return fmt.Errorf("file owner policy %q is only supported on Unix systems", p.Label)
	}
	return nil
}

// ApplyWithExecutor delegates to Apply on non-Unix platforms.
func (p *FileOwnerPolicy) ApplyWithExecutor(afs afero.Fs, targetPath string, _ ChownExecutor) error {
	return p.Apply(afs, targetPath)
}
