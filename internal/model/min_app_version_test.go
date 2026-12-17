package model

import (
	"testing"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
)

func TestGetMinAppVersion(t *testing.T) {
	cases := []struct {
		name string
		conf string
		want string
	}{
		{"default value when not configured", "", constants.MinAppVersion},
		{"whitespace only counts as not configured", "   ", constants.MinAppVersion},
		{"configured value takes precedence", "0.0.0", "0.0.0"},
		{"leading and trailing whitespace is trimmed", " 1.0.0 ", "1.0.0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := (Basic{MinAppVersion: c.conf}).GetMinAppVersion(); got != c.want {
				t.Errorf("GetMinAppVersion() = %q, want %q", got, c.want)
			}
		})
	}
	if constants.MinAppVersion != "1.8.0" {
		t.Errorf("the default group metadata version should stay 1.8.0, got %q", constants.MinAppVersion)
	}
}
