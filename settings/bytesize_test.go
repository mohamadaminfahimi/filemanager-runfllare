package settings

import "testing"

func TestParseByteSize(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw     string
		want    uint64
		wantErr bool
	}{
		{"", 0, false},
		{"0", 0, false},
		{"1024", 1024, false},
		{"512B", 512, false},
		{"1KB", 1024, false},
		{"2KiB", 2048, false},
		{"10MB", 10 * 1024 * 1024, false},
		{"5GB", 5 * 1024 * 1024 * 1024, false},
		{"1.5GiB", uint64(1.5 * 1024 * 1024 * 1024), false},
		{"1TB", 1024 * 1024 * 1024 * 1024, false},
		{"abc", 0, true},
		{"5XB", 0, true},
	}

	for _, tc := range cases {
		got, err := ParseByteSize(tc.raw)
		if (err != nil) != tc.wantErr {
			t.Errorf("ParseByteSize(%q) err=%v, wantErr=%v", tc.raw, err, tc.wantErr)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseByteSize(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}
