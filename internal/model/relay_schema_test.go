package model

import (
	"testing"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
)

func TestGetRelayEventTable(t *testing.T) {
	cases := []struct {
		name string
		conf string
		want string
	}{
		{"default value when not configured (mosavi behaviour unchanged)", "", "relay.event"},
		{"whitespace only counts as not configured", "   ", "relay.event"},
		{"configured value takes precedence (other deployments)", "other_relay", "other_relay.event"},
		{"leading and trailing whitespace is trimmed", " other_relay ", "other_relay.event"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := (DBConfig{RelaySchema: c.conf}).GetRelayEventTable(); got != c.want {
				t.Errorf("GetRelayEventTable() = %q, want %q", got, c.want)
			}
		})
	}
	if constants.RelaySchema != "relay" {
		t.Errorf("the default relay schema should stay relay, got %q", constants.RelaySchema)
	}
}
