package settings

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseByteSize parses a byte count or human-readable size string (e.g.
// "512MB", "10GiB", "5G", "0") using binary (1024-based) units.
// An empty string or "0" returns 0 (meaning unlimited / unset).
func ParseByteSize(raw string) (uint64, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "0" {
		return 0, nil
	}

	// Split numeric prefix (optional decimal) from unit suffix.
	split := 0
	seenDot := false
	for split < len(s) {
		c := s[split]
		if c >= '0' && c <= '9' {
			split++
			continue
		}
		if c == '.' && !seenDot {
			seenDot = true
			split++
			continue
		}
		break
	}
	if split == 0 {
		return 0, fmt.Errorf("invalid byte size %q", raw)
	}

	numStr := s[:split]
	unit := strings.ToUpper(strings.TrimSpace(s[split:]))

	var mult float64
	switch unit {
	case "", "B":
		mult = 1
	case "K", "KB", "KIB":
		mult = 1024
	case "M", "MB", "MIB":
		mult = 1024 * 1024
	case "G", "GB", "GIB":
		mult = 1024 * 1024 * 1024
	case "T", "TB", "TIB":
		mult = 1024 * 1024 * 1024 * 1024
	default:
		return 0, fmt.Errorf("unknown byte size unit %q in %q", unit, raw)
	}

	if !seenDot {
		n, err := strconv.ParseUint(numStr, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid byte size %q: %w", raw, err)
		}
		m := uint64(mult)
		if n > 0 && n > ^uint64(0)/m {
			return 0, fmt.Errorf("byte size %q overflows uint64", raw)
		}
		return n * m, nil
	}

	f, err := strconv.ParseFloat(numStr, 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("invalid byte size %q", raw)
	}
	return uint64(f * mult), nil
}
