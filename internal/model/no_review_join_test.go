package model

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// Reads the same way as NewEnv (ENV_CONTENTS JSON / env.toml), confirming false when not configured and true when configured.
func TestNoReviewJoinDisabledFromConfig(t *testing.T) {
	cases := []struct {
		name, typ, content string
		want               bool
	}{
		{"JSON not configured (Mosavi)", "json", `{"Basic":{"Env":"release"}}`, false},
		{"JSON configured true", "json", `{"Basic":{"Env":"release","NoReviewJoinDisabled":true}}`, true},
		{"JSON configured false", "json", `{"Basic":{"NoReviewJoinDisabled":false}}`, false},
		{"TOML not configured", "toml", "[basic]\nEnv = \"debug\"\n", false},
		{"TOML configured true", "toml", "[basic]\nNoReviewJoinDisabled = true\n", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := viper.New()
			v.SetConfigType(c.typ)
			if err := v.ReadConfig(strings.NewReader(c.content)); err != nil {
				t.Fatal(err)
			}
			var env Env
			if err := v.Unmarshal(&env); err != nil {
				t.Fatal(err)
			}
			if env.Basic.NoReviewJoinDisabled != c.want {
				t.Fatalf("NoReviewJoinDisabled = %v, want %v", env.Basic.NoReviewJoinDisabled, c.want)
			}
		})
	}
}
