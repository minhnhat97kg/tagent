package sidebar

import (
	"strings"
	"testing"
)

func TestScreenRegistry(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range screens {
		if seen[s.name] {
			t.Fatalf("screen %q listed twice", s.name)
		}
		seen[s.name] = true
		if _, ok := panes[s.pane]; s.hasPane && !ok {
			t.Fatalf("screen %q: pane %d is not in panes", s.name, s.pane)
		}
	}
	seen = map[string]bool{}
	for _, s := range subScreens {
		if seen[s.name] {
			t.Fatalf("sub-view %q listed twice", s.name)
		}
		seen[s.name] = true
		if _, ok := panes[s.pane]; s.hasPane && !ok {
			t.Fatalf("sub-view %q: pane %d is not in panes", s.name, s.pane)
		}
	}
}

// A screen added to the registry renders without touching View.
func TestScreenRegistryRendersFirstActive(t *testing.T) {
	saved := screens
	t.Cleanup(func() { screens = saved })
	screens = append([]screen{{name: "dummy", active: func(Model) bool { return true }, view: noWidth(func(Model) string { return "DUMMY SCREEN" })}}, saved...)
	m := dashSample()
	if got := m.View(); !strings.Contains(got, "DUMMY SCREEN") {
		t.Fatalf("View did not draw the first active screen:\n%s", got)
	}
}
