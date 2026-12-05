package routing

import (
	"testing"

	"tagent/internal/quota"
)

func TestUnknownExhausted(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c := Config{Unknown: "exhausted", Tiers: map[string][]string{"fast": {"claude:haiku"}}}
	if _, err := c.Select("fast", quota.Snapshot{}, nil); err == nil {
		t.Fatal("unknown quota was selected")
	}
	if got, err := c.First("fast"); err != nil || got.Model != "haiku" {
		t.Fatal(got, err)
	}
}
