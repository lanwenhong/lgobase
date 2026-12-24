package postgres

import "testing"

func TestMergeSupportedByServerVersion(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    bool
	}{
		{version: "PostgreSQL 14.25 (Debian)", want: false},
		{version: "16.16", want: true},
		{version: "", want: true},
	} {
		if got := (Dialect{ServerVersion: tc.version}).MergeSupported(); got != tc.want {
			t.Fatalf("version %q MergeSupported() = %v, want %v", tc.version, got, tc.want)
		}
	}
}
