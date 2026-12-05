package internal

// Architecture guard for internal/ packages. See docs/modules.md for the
// module map and the rank meaning.
//
// Rules:
//  1. Every internal package directory must be listed in rank below, so a new
//     package forces a conscious layer decision.
//  2. A package may import another internal package only if the imported
//     package's rank is <= its own rank (dependencies point downward).
//  3. Known violations live in knownViolations. The list may only shrink; a
//     new violation fails the test. Remove entries as the refactor slices land.

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "tagent/internal/"

// rank orders the internal packages. Lower rank = more foundational.
var rank = map[string]int{
	// 0: leaves; import no other internal package (or only other rank-0 ones).
	"apppath": 0, "activity": 0, "checkpoint": 0, "clipboard": 0, "clock": 0, "event": 0,
	"exitcode": 0, "frametest": 0, "git": 0, "library": 0, "memgraph": 0, "portscan": 0,
	"process": 0, "report": 0, "roles": 0, "session": 0, "settings": 0,
	"skill": 0, "toollabel": 0, "transcript": 0, "ummem": 0, "version": 0,
	"workplace": 0, "adapter": 0, "vieneu": 0, "audiocpp": 0, "asr": 0, "modelhost": 0,

	// 1: tmux, pure data/logic on top of leaves.
	"config": 1, "harnessusage": 1, "notify": 1, "panes": 1, "quota": 1,
	"setup": 1, "sharedctx": 1, "skillsrc": 1, "tmux": 1, "usage": 1,
	"workflow": 1,

	// 2: task store and things that drive tmux/tasks.
	"hook": 2, "install": 2, "queue": 2, "roster": 2, "tasks": 2,
	"worktree": 2,

	// 3: routing needs the task store and quota.
	"routing": 3, "metrics": 3, "mcpserve": 3,

	// 4: board dispatcher; spawn starts agents on routing and tasks.
	"agents": 4, "board": 4, "spawn": 4, "taskcli": 4,

	// 5: schedule drives board.
	"schedule": 5,

	// 6: scrape aggregates board, schedule, hook, tasks.
	"scrape": 6,

	// 7: TUI; agentcli drives the sidebar's pane commands.
	"sidebar": 7, "agentcli": 7,

	// 8: front ends (web and watch consume the TUI and config). configui is
	// the settings screen: it sits on the TUI and board, so it ranks with them.
	"configui": 8, "watch": 8, "web": 8,
}

// knownViolations: "from -> to" edges that break rule 2 today. Shrink only.
// Empty since config became a leaf and the settings screen moved to configui.
var knownViolations = map[string]bool{}

func TestInternalPackagesAreRanked(t *testing.T) {
	for _, dir := range internalDirs(t) {
		if _, ok := rank[dir]; !ok {
			t.Errorf("internal/%s has no rank; add it to rank in internal/arch_test.go and docs/modules.md", dir)
		}
	}
	for name := range rank {
		if _, err := os.Stat(name); err != nil {
			t.Errorf("rank lists internal/%s, which does not exist; remove it", name)
		}
	}
}

func TestImportsPointDown(t *testing.T) {
	seen := map[string]bool{}
	for _, from := range internalDirs(t) {
		fromRank, ok := rank[from]
		if !ok {
			continue // reported by TestInternalPackagesAreRanked
		}
		for _, to := range importsOf(t, from) {
			toRank, ok := rank[to]
			if !ok {
				t.Errorf("internal/%s imports internal/%s, which is not ranked", from, to)
				continue
			}
			if toRank <= fromRank {
				continue
			}
			edge := from + " -> " + to
			if knownViolations[edge] {
				seen[edge] = true
				continue
			}
			t.Errorf("layer violation: %s (rank %d) imports %s (rank %d); depend downward or move the code", from, fromRank, to, toRank)
		}
	}
	for edge := range knownViolations {
		if !seen[edge] {
			t.Errorf("knownViolations entry %q no longer occurs; remove it from internal/arch_test.go", edge)
		}
	}
}

// internalDirs returns the names of internal/ subdirectories containing
// non-test Go files. The test runs with internal/ as its working directory.
func internalDirs(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read internal/: %v", err)
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if len(goFiles(t, e.Name())) > 0 {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// importsOf returns the internal packages (by directory name) imported by the
// non-test Go files of pkg.
func importsOf(t *testing.T, pkg string) []string {
	t.Helper()
	set := map[string]bool{}
	fset := token.NewFileSet()
	for _, file := range goFiles(t, pkg) {
		f, err := parser.ParseFile(fset, filepath.Join(pkg, file), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s/%s: %v", pkg, file, err)
		}
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s/%s: %v", pkg, file, err)
			}
			if !strings.HasPrefix(path, modulePrefix) {
				continue
			}
			name := strings.TrimPrefix(path, modulePrefix)
			// Only the first path element is the package directory's rank key.
			if i := strings.Index(name, "/"); i >= 0 {
				name = name[:i]
			}
			if name != pkg {
				set[name] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// goFiles lists the non-test .go files directly inside dir.
func goFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != dir {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			out = append(out, name)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return out
}
