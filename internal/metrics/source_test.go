package metrics

import (
	"testing"

	"tagent/internal/harnessusage"
)

// fakeUsage overrides Harness only; the rest come from live.
type fakeUsage struct {
	live
	harness []string
}

func (f *fakeUsage) Harness(name string) ([]harnessusage.Reading, bool) {
	f.harness = append(f.harness, name)
	return []harnessusage.Reading{{Label: "fake", Used: 1}}, true
}

func TestUsageSourceSwap(t *testing.T) {
	saved := Usage
	defer func() { Usage = saved }()
	fake := &fakeUsage{}
	Usage = fake
	if rs, ok := Usage.Harness("claude"); !ok || len(rs) != 1 || rs[0].Label != "fake" {
		t.Fatalf("Harness did not reach the fake: %v %v", rs, ok)
	}
	if len(fake.harness) != 1 || fake.harness[0] != "claude" {
		t.Fatalf("fake saw %v", fake.harness)
	}
}
