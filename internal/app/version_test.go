package app

import "testing"

func TestVersionOf(t *testing.T) {
	tests := []struct {
		name   string
		linked string
		built  string
		want   string
	}{
		{"linked value wins", "v0.2.0", "v0.1.0", "v0.2.0"},
		{"build info without linked value", "", "v0.1.0", "v0.1.0"},
		{"devel build info", "", "(devel)", "devel"},
		{"no build info", "", "", "devel"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := versionOf(tt.linked, tt.built); got != tt.want {
				t.Errorf("versionOf(%q, %q) = %q, want %q", tt.linked, tt.built, got, tt.want)
			}
		})
	}
}
