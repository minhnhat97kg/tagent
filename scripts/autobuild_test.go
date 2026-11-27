package scripts

// Tests for the autobuild hook, runner and the Makefile targets around them. They use real
// git repos in temp dirs; `make` and `tmux` are fakes on PATH, and HOME is a temp dir.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

var gitIdentity = []string{
	"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
	"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
}

// isolate sets HOME to a temp dir and clears the env that disables autobuild.
func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TAGENT_NO_AUTOBUILD", "")
	t.Setenv("CI", "")
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("AUTOBUILD_DEBOUNCE", "0")
	t.Setenv("FAKE_MAKE_SLEEP", "0")
	t.Setenv("FAKE_MAKE_FAIL", "")
}

func cmdOut(t *testing.T, dir string, env []string, name string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mustRun(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	if out, err := cmdOut(t, dir, gitIdentity, name, args...); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func git(t *testing.T, dir string, args ...string) { t.Helper(); mustRun(t, dir, "git", args...) }

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o755); err != nil {
		t.Fatal(err)
	}
}

// newRepo returns a main checkout on branch main with the Makefile and autobuild scripts committed.
func newRepo(t *testing.T) string {
	t.Helper()
	isolate(t)
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	for _, f := range []string{"Makefile", "scripts/autobuild.sh", "scripts/autobuild-hook.sh"} {
		copyFile(t, filepath.Join("..", f), filepath.Join(dir, f))
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "init")
	return dir
}

// fakeBin puts a fake make (counts builds in $HOME/builds, fails when FAKE_MAKE_FAIL is set)
// and a fake tmux (records calls in $HOME/tmux) first on PATH.
func fakeBin(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	make := `#!/bin/sh
echo build >>"$HOME/builds"
sleep "${FAKE_MAKE_SLEEP:-0}"
[ -z "$FAKE_MAKE_FAIL" ] || { echo "boom: compile error" >&2; exit 2; }
`
	tmux := `#!/bin/sh
echo "$@" >>"$HOME/tmux"
exit 1
`
	for name, body := range map[string]string{"make": make, "tmux": tmux} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bin
}

func home(t *testing.T) string { return os.Getenv("HOME") }

func stateFile(t *testing.T, name string) string {
	return filepath.Join(home(t), ".local", "state", "tagent", name)
}

func count(t *testing.T, path, needle string) int {
	b, _ := os.ReadFile(path)
	return strings.Count(string(b), needle)
}

// writeFakeRunner replaces the runner with one that records each start in $HOME/marks.
func writeFakeRunner(t *testing.T, repo string) {
	t.Helper()
	fake := "#!/bin/sh\necho run >>\"$HOME/marks\"\n"
	if err := os.WriteFile(filepath.Join(repo, "scripts", "autobuild.sh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
}

func waitCount(t *testing.T, path, needle string, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for count(t, path, needle) < want && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := count(t, path, needle); got != want {
		t.Fatalf("%s: %q count = %d, want %d", path, needle, got, want)
	}
}

// expectNoRun checks the hook did not start the runner (the runner would start within ms).
func expectNoRun(t *testing.T) {
	t.Helper()
	time.Sleep(300 * time.Millisecond)
	if n := count(t, filepath.Join(home(t), "marks"), "run"); n != 0 {
		t.Fatalf("runner started %d times, want 0", n)
	}
}

func makeHooks(t *testing.T, dir string) {
	t.Helper()
	mustRun(t, dir, "make", "hooks")
}

func callHook(t *testing.T, repo, phase, stdin string) {
	t.Helper()
	cmd := exec.Command("sh", filepath.Join(repo, "scripts", "autobuild-hook.sh"), phase)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Env = os.Environ()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("hook %s: %v\n%s", phase, err, out)
	}
}

func runRunner(t *testing.T, repo string) int {
	t.Helper()
	cmd := exec.Command("sh", filepath.Join(repo, "scripts", "autobuild.sh"))
	cmd.Env = os.Environ()
	err := cmd.Run()
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	t.Fatal(err)
	return -1
}

func startRunner(t *testing.T, repo string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sh", filepath.Join(repo, "scripts", "autobuild.sh"))
	cmd.Env = os.Environ()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

// waitAll waits for runner processes to exit, failing after 15s.
func waitAll(t *testing.T, cmds ...*exec.Cmd) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		for _, c := range cmds {
			_ = c.Wait()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("runners still running after 15s")
	}
}

func TestHookTriggersOnMainRefUpdate(t *testing.T) {
	repo := newRepo(t)
	git(t, repo, "checkout", "-q", "-b", "feat")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "two")
	git(t, repo, "checkout", "-q", "--detach")
	writeFakeRunner(t, repo)
	makeHooks(t, repo)
	// main is not checked out: this moves refs/heads/main only, as `git fetch . feat:main` does.
	git(t, repo, "fetch", "-q", ".", "feat:main")
	waitCount(t, filepath.Join(home(t), "marks"), "run", 1)
}

func TestHookTriggersOnCheckoutBranchCommit(t *testing.T) {
	repo := newRepo(t)
	git(t, repo, "checkout", "-q", "-b", "feat")
	writeFakeRunner(t, repo)
	makeHooks(t, repo)
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "on checked-out branch")
	waitCount(t, filepath.Join(home(t), "marks"), "run", 1)
}

func TestHookIgnoresOtherRefsAndPhases(t *testing.T) {
	repo := newRepo(t)
	writeFakeRunner(t, repo)
	makeHooks(t, repo)
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, repo, "worktree", "add", "-q", wt, "-b", "agent")
	git(t, wt, "commit", "-q", "--allow-empty", "-m", "agent work")
	expectNoRun(t)

	callHook(t, repo, "prepared", "0000 1111 refs/heads/main\n")
	callHook(t, repo, "aborted", "0000 1111 refs/heads/main\n")
	expectNoRun(t)
}

func TestHookSkippedByEnv(t *testing.T) {
	repo := newRepo(t)
	writeFakeRunner(t, repo)
	for _, env := range [][2]string{{"TAGENT_NO_AUTOBUILD", "1"}, {"CI", "true"}, {"GITHUB_ACTIONS", "true"}} {
		t.Setenv(env[0], env[1])
		callHook(t, repo, "committed", "0000 1111 refs/heads/main\n")
		t.Setenv(env[0], "")
	}
	expectNoRun(t)

	// Control: the same call without the skip variables does start the runner.
	callHook(t, repo, "committed", "0000 1111 refs/heads/main\n")
	waitCount(t, filepath.Join(home(t), "marks"), "run", 1)
}

func TestRunnerRefusesWorktree(t *testing.T) {
	repo := newRepo(t)
	fakeBin(t)
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, repo, "worktree", "add", "-q", wt, "-b", "agent")
	if rc := runRunner(t, wt); rc != 1 {
		t.Fatalf("exit = %d, want 1", rc)
	}
	if n := count(t, filepath.Join(home(t), "builds"), "build"); n != 0 {
		t.Fatalf("built %d times from a worktree", n)
	}
	if !strings.Contains(readLog(t), "refusing to build from a worktree") {
		t.Fatalf("log lacks refusal:\n%s", readLog(t))
	}
}

func readLog(t *testing.T) string {
	b, _ := os.ReadFile(stateFile(t, "autobuild.log"))
	return string(b)
}

func TestRunnerDebounceAndRebuildOnce(t *testing.T) {
	repo := newRepo(t)
	fakeBin(t)
	t.Setenv("AUTOBUILD_DEBOUNCE", "1")
	t.Setenv("FAKE_MAKE_SLEEP", "0.5")
	builds := filepath.Join(home(t), "builds")

	// Five triggers inside the debounce window: one build.
	var all []*exec.Cmd
	for i := 0; i < 5; i++ {
		all = append(all, startRunner(t, repo))
	}
	waitAll(t, all...)
	if n := count(t, builds, "build"); n != 1 {
		t.Fatalf("debounced builds = %d, want 1", n)
	}

	// A trigger during a build: exactly one more build afterwards.
	holder := startRunner(t, repo)
	waitCount(t, builds, "build", 2) // one from phase 1, one started here
	waitAll(t, holder, startRunner(t, repo))
	// Phase 1 built once; phase 2 built once plus one more for the trigger during its build.
	if n := count(t, builds, "build"); n != 3 {
		t.Fatalf("mid-build trigger: builds = %d, want 3", n)
	}
}

func TestRunnerStaleLock(t *testing.T) {
	repo := newRepo(t)
	fakeBin(t)
	lock := stateFile(t, "autobuild.lock")
	builds := filepath.Join(home(t), "builds")

	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(strconv.Itoa(dead.Process.Pid), lock); err != nil {
		t.Fatal(err)
	}
	if rc := runRunner(t, repo); rc != 0 {
		t.Fatalf("stale lock: exit %d", rc)
	}
	if n := count(t, builds, "build"); n != 1 {
		t.Fatalf("stale lock: builds = %d, want 1", n)
	}

	// A live holder (this test process): the runner only queues a rebuild.
	os.Remove(lock)
	if err := os.Symlink(strconv.Itoa(os.Getpid()), lock); err != nil {
		t.Fatal(err)
	}
	if rc := runRunner(t, repo); rc != 0 {
		t.Fatalf("live lock: exit %d", rc)
	}
	if n := count(t, builds, "build"); n != 1 {
		t.Fatalf("live lock: builds = %d, want still 1", n)
	}
	if _, err := os.Stat(stateFile(t, "autobuild.pending")); err != nil {
		t.Fatalf("live lock: no pending marker: %v", err)
	}
	os.RemoveAll(lock)
}

func TestBuildFailureNotifies(t *testing.T) {
	repo := newRepo(t)
	fakeBin(t)
	t.Setenv("FAKE_MAKE_FAIL", "1")
	if rc := runRunner(t, repo); rc == 0 {
		t.Fatal("failed build exited 0")
	}
	log := readLog(t)
	if !strings.Contains(log, "FAILED") || !strings.Contains(log, "boom: compile error") {
		t.Fatalf("log lacks failure:\n%s", log)
	}
	if n := count(t, filepath.Join(home(t), "tmux"), "tagent autobuild failed"); n != 1 {
		t.Fatalf("tmux notified %d times, want 1", n)
	}
}

func TestRunnerTmuxMissing(t *testing.T) {
	repo := newRepo(t)
	bin := fakeBin(t)
	os.Remove(filepath.Join(bin, "tmux"))
	// PATH with no tmux: fake make, a dir holding only a git link, then the system dirs.
	// (git's own dir can hold tmux, e.g. a Nix profile, so it is not used directly.)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	gitDir := t.TempDir()
	if err := os.Symlink(gitPath, filepath.Join(gitDir, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+gitDir+":/bin:/usr/bin")
	t.Setenv("FAKE_MAKE_FAIL", "1")
	if rc := runRunner(t, repo); rc == 0 {
		t.Fatal("failed build exited 0")
	}
	if !strings.Contains(readLog(t), "could not show the tmux message") {
		t.Fatalf("log lacks tmux note:\n%s", readLog(t))
	}
}

func TestRunnerMissingStateDir(t *testing.T) {
	repo := newRepo(t)
	fakeBin(t)
	// No state dir yet: the runner creates it and builds.
	if rc := runRunner(t, repo); rc != 0 {
		t.Fatalf("exit %d", rc)
	}
	if n := count(t, filepath.Join(home(t), "builds"), "build"); n != 1 {
		t.Fatalf("builds = %d, want 1", n)
	}
	// HOME is a file, so the state dir cannot exist: exit 0 quietly, no build.
	bad := filepath.Join(t.TempDir(), "notadir")
	if err := os.WriteFile(bad, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", bad)
	if rc := runRunner(t, repo); rc != 0 {
		t.Fatalf("unwritable state: exit %d, want 0", rc)
	}
}

func TestBuildFailureKeepsBinary(t *testing.T) {
	dir := t.TempDir()
	isolate(t)
	must := func(name string, args ...string) {
		t.Helper()
		if out, err := cmdOut(t, dir, nil, name, args...); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
	copyFile(t, filepath.Join("..", "Makefile"), filepath.Join(dir, "Makefile"))
	must("go", "version")
	write := func(p, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "go.mod"), "module x\n\ngo 1.21\n")
	write(filepath.Join(dir, "bin", ".keep"), "")
	main := filepath.Join(dir, "cmd", "tagent", "main.go")
	write(main, "package main\n\nfunc main() { println(\"one\") }\n")
	must("make", "build")
	before, _ := os.ReadFile(filepath.Join(dir, "bin", "tagent"))

	write(main, "package main\n\nfunc main( {\n")
	if _, err := cmdOut(t, dir, nil, "make", "build"); err == nil {
		t.Fatal("broken build succeeded")
	}
	after, _ := os.ReadFile(filepath.Join(dir, "bin", "tagent"))
	if string(before) != string(after) || len(before) == 0 {
		t.Fatal("bin/tagent changed by a failed build")
	}
	if _, err := os.Stat(filepath.Join(dir, "bin", "tagent.new")); err == nil {
		t.Fatal("bin/tagent.new left behind")
	}
}

func TestMakeHooksIdempotent(t *testing.T) {
	repo := newRepo(t)
	makeHooks(t, repo)
	hook := filepath.Join(repo, ".git", "hooks", "reference-transaction")
	first, err := os.ReadFile(hook)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first), "# tagent-autobuild") {
		t.Fatalf("hook lacks marker:\n%s", first)
	}
	makeHooks(t, repo)
	second, _ := os.ReadFile(hook)
	if string(first) != string(second) {
		t.Fatalf("second make hooks changed the hook")
	}

	// From a worktree, the hook goes to the shared common dir of the main checkout.
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, repo, "worktree", "add", "-q", wt, "-b", "agent")
	os.Remove(hook)
	makeHooks(t, wt)
	if _, err := os.Stat(hook); err != nil {
		t.Fatalf("worktree make hooks did not write the common hook: %v", err)
	}
}

func TestMakeHooksKeepsForeignHook(t *testing.T) {
	repo := newRepo(t)
	hook := filepath.Join(repo, ".git", "hooks", "reference-transaction")
	os.MkdirAll(filepath.Dir(hook), 0o755)
	foreign := "#!/bin/sh\necho mine\n"
	os.WriteFile(hook, []byte(foreign), 0o755)
	if _, err := cmdOut(t, repo, nil, "make", "hooks"); err == nil {
		t.Fatal("make hooks overwrote a foreign hook")
	}
	if b, _ := os.ReadFile(hook); string(b) != foreign {
		t.Fatalf("foreign hook changed:\n%s", b)
	}
}

func TestMakeUnhooks(t *testing.T) {
	repo := newRepo(t)
	if out, err := cmdOut(t, repo, nil, "make", "unhooks"); err != nil {
		t.Fatalf("unhooks without a hook: %v\n%s", err, out)
	}
	makeHooks(t, repo)
	mustRun(t, repo, "make", "unhooks")
	if _, err := os.Stat(filepath.Join(repo, ".git", "hooks", "reference-transaction")); err == nil {
		t.Fatal("unhooks left the hook")
	}
	hook := filepath.Join(repo, ".git", "hooks", "reference-transaction")
	os.WriteFile(hook, []byte("#!/bin/sh\necho mine\n"), 0o755)
	mustRun(t, repo, "make", "unhooks")
	if _, err := os.Stat(hook); err != nil {
		t.Fatal("unhooks removed a foreign hook")
	}
}

func TestShipDoesNotTriggerAutobuild(t *testing.T) {
	b, err := os.ReadFile("ship.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "export TAGENT_NO_AUTOBUILD=1") {
		t.Fatal("ship.sh must export TAGENT_NO_AUTOBUILD=1 so its own merge and commit do not start a second build")
	}
}
