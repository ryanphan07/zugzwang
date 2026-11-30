package version

import (
	"testing"

	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
)

func TestString(t *testing.T) {
	tests := []struct {
		name    string
		version string
		want    string
	}{
		{"default", "dev", "zugzwang dev"},
		{"tagged", "v0.1.0", "zugzwang v0.1.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := Version
			t.Cleanup(func() { Version = old })
			Version = tt.version
			if got := String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}
