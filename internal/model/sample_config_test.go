package model

import (
	"net"
	"os"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// The sample configuration must listen on loopback only: the service trusts the Pubkey header and /internal/v1 has no
// authentication, so whoever can reach the port can act as any user. Exposing it is a deliberate step (README).
func TestSampleConfigListensOnLoopback(t *testing.T) {
	v := viper.New()
	v.SetConfigType("toml")
	sample, err := os.Open("../../env.toml.sample")
	if err != nil {
		t.Fatal(err)
	}
	defer sample.Close()
	if err := v.ReadConfig(sample); err != nil {
		t.Fatal(err)
	}
	var env Env
	if err := v.Unmarshal(&env); err != nil {
		t.Fatal(err)
	}
	host, _, err := net.SplitHostPort(env.Basic.HttpAddress)
	if err != nil {
		t.Fatalf("HttpAddress %q: %v", env.Basic.HttpAddress, err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		t.Fatalf("the sample HttpAddress %q must be a loopback address", env.Basic.HttpAddress)
	}

	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(readme), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "HttpAddress") && !strings.Contains(line, "127.0.0.1") {
			t.Fatalf("README example should listen on loopback: %q", line)
		}
	}
}
