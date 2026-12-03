package configui

import "testing"

func TestCycle(t *testing.T) {
	c := []string{"a", "b", "c"}
	if cycle(c, "c", 1) != "a" || cycle(c, "a", -1) != "c" || cycle(c, "zzz", 1) != "a" {
		t.Error("cycle wraps both ways and starts over on unknown values")
	}
}
