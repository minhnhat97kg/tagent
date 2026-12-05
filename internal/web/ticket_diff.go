package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"tagent/internal/tasks"
	"tagent/internal/workplace"
)

// diffCap bounds what the drawer renders; a longer diff is cut at a line end.
const diffCap = 1 << 20

// mergeNote is the tagent merge comment that records the merged range.
var mergeNote = regexp.MustCompile(`^merged [0-9a-f]{7,40} into \S+ \(([0-9a-f]{40})\.\.([0-9a-f]{40})\)$`)

// safeID is a ticket id usable inside a git revision or grep pattern.
var safeID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// diffView is a ticket's code changes: where they came from and why there are none.
type diffView struct {
	Source    string `json:"source,omitempty"`
	Diff      string `json:"diff"`
	Truncated bool   `json:"truncated,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// ticketDiff answers GET /api/tasks/{id}/diff from git and the ticket only, so a
// restart gives the same answer. It never writes to the repo or its index.
func (s *server) ticketDiff(w http.ResponseWriter, r *http.Request) {
	dir := s.projectDir(r)
	t, err := tasks.Get(tasks.Scope(dir), r.PathValue("id"))
	if err != nil {
		http.Error(w, "ticket not found", http.StatusNotFound)
		return
	}
	v, err := ticketDiff(dir, t)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, v)
}

// ticketDiff picks the diff of a running ticket from its worktree, and of a
// finished one from the commits its merge left on the main checkout.
func ticketDiff(dir string, t tasks.Task) (diffView, error) {
	root := tasks.MainRoot(dir)
	if _, err := gitOut(root, "rev-parse", "--git-dir"); err != nil {
		return diffView{Reason: "this project is not a git repository"}, nil
	}
	if !safeID.MatchString(t.ID) {
		return diffView{Reason: "this ticket id cannot name a branch"}, nil
	}
	wp, err := tasks.TicketWorkplace(tasks.Scope(dir), t)
	if err != nil {
		return diffView{Reason: err.Error()}, nil
	}
	gitWP := false
	switch wp.(type) {
	case workplace.Git:
		gitWP = true
	case workplace.None: // the ticket ran in the main checkout: only commits can be shown
	default:
		return diffView{Reason: fmt.Sprintf("workplace %s keeps no git history to show", workplaceName(wp))}, nil
	}
	done := t.Status == "done" || t.Status == "closed"
	wt := workplace.Git{}.Output(root, t.ID)
	if !done && gitWP && workplace.Usable(wt) {
		return worktreeDiff(root, wt, t.ID)
	}
	if done {
		if v, ok, err := rangeDiff(root, t); err != nil {
			return diffView{}, err
		} else if ok {
			return v, nil
		}
		if v, ok, err := grepDiff(root, t); err != nil {
			return diffView{}, err
		} else if ok {
			return v, nil
		}
	}
	// A closed ticket whose merge left no reachable commit still has its checkout.
	if gitWP && workplace.Usable(wt) {
		return worktreeDiff(root, wt, t.ID)
	}
	if done {
		return diffView{Reason: "no commits found for this ticket"}, nil
	}
	return diffView{Reason: "no code changes yet"}, nil
}

func workplaceName(wp workplace.Workplace) string {
	switch wp.(type) {
	case workplace.Folder:
		return "folder"
	case workplace.Browser:
		return "browser"
	case workplace.Docker:
		return "docker"
	case workplace.Remote:
		return "remote"
	}
	return fmt.Sprintf("%T", wp)
}

// rangeDiff uses the range the merge comment recorded, when both commits still exist.
func rangeDiff(root string, t tasks.Task) (diffView, bool, error) {
	for _, c := range t.Comments {
		m := mergeNote.FindStringSubmatch(strings.TrimSpace(c.Body))
		if m == nil {
			continue
		}
		if _, err := gitOut(root, "cat-file", "-e", m[1]+"^{commit}"); err != nil {
			continue
		}
		if _, err := gitOut(root, "cat-file", "-e", m[2]+"^{commit}"); err != nil {
			continue
		}
		text, err := diffRange(root, m[1], m[2])
		if err != nil {
			return diffView{}, false, err
		}
		return capDiff(diffView{Source: "commits", Diff: text}), true, nil
	}
	return diffView{}, false, nil
}

// grepDiff is the fallback for older tickets: the commits on main that name the
// ticket, plus its merge commits, each against its first parent.
func grepDiff(root string, t tasks.Task) (diffView, bool, error) {
	out, err := gitOut(root, "log", "--format=%H", "--fixed-strings", "--grep=(#"+t.ID+")")
	if err != nil {
		return diffView{}, false, err
	}
	merges, err := gitOut(root, "log", "--merges", "--format=%H%x09%s")
	if err != nil {
		return diffView{}, false, err
	}
	branch := "agent/workflow-" + t.ID
	var hashes []string
	seen := map[string]bool{}
	add := func(h string) {
		if h != "" && !seen[h] {
			seen[h] = true
			hashes = append(hashes, h)
		}
	}
	for _, h := range strings.Fields(out) {
		add(h)
	}
	for _, line := range strings.Split(merges, "\n") {
		h, subject, ok := strings.Cut(line, "\t")
		if ok && (strings.HasPrefix(subject, "Merge branch '"+branch+"'") || strings.HasPrefix(subject, "Merge "+branch)) {
			add(h)
		}
	}
	if len(hashes) > 20 {
		hashes = hashes[:20]
	}
	var text strings.Builder
	for _, h := range hashes {
		d, err := diffRange(root, h+"^", h)
		if err != nil {
			continue // a root commit has no parent
		}
		text.WriteString(d)
	}
	if text.Len() == 0 {
		return diffView{}, false, nil
	}
	return capDiff(diffView{Source: "commits", Diff: text.String()}), true, nil
}

// worktreeDiff is the ticket's checkout against the merge base with main, so it
// holds committed and uncommitted work, then its untracked files.
func worktreeDiff(root, wt, id string) (diffView, error) {
	head, err := gitRev(root, "rev-parse", "HEAD")
	if err != nil {
		return diffView{}, err
	}
	base := head
	if b, err := gitRev(root, "merge-base", head, "agent/workflow-"+id); err == nil {
		base = b
	}
	text, err := diffRange(wt, base, "")
	if err != nil {
		return diffView{}, err
	}
	untracked, err := gitOut(wt, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return diffView{}, err
	}
	n := 0
	for _, f := range strings.Split(untracked, "\n") {
		if f == "" || strings.HasPrefix(f, "internal/web/dist/") { // generated UI, excluded from the tracked diff too
			continue
		}
		if n++; n > 20 {
			break
		}
		// --no-index exits 1 when the files differ, which is the normal case.
		d, err := gitOutAllow1(wt, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-index", "--", "/dev/null", f)
		if err != nil {
			return diffView{}, err
		}
		text += d
	}
	return capDiff(diffView{Source: "worktree", Diff: text}), nil
}

// diffRange diffs two revisions in dir. An empty to means the working tree.
func diffRange(dir, from, to string) (string, error) {
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", from}
	if to != "" {
		args = append(args, to)
	} else {
		args = append(args, "--")
	}
	return gitOut(dir, append(args, ".", ":(exclude)internal/web/dist")...)
}

func capDiff(v diffView) diffView {
	if len(v.Diff) > diffCap {
		cut := strings.LastIndexByte(v.Diff[:diffCap], '\n')
		if cut < 0 {
			cut = diffCap
		}
		v.Diff, v.Truncated = v.Diff[:cut], true
	}
	return v
}

func gitOut(dir string, args ...string) (string, error) { return gitRun(dir, false, args...) }

// gitRev is gitOut for a single revision or ref, which callers may concatenate.
func gitRev(dir string, args ...string) (string, error) {
	out, err := gitOut(dir, args...)
	return strings.TrimSpace(out), err
}

// gitOutAllow1 treats git's exit 1 (differences found) as success.
func gitOutAllow1(dir string, args ...string) (string, error) { return gitRun(dir, true, args...) }

// gitRun is the only way this endpoint calls git: bounded, read-only args, no shell.
func gitRun(dir string, allow1 bool, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "--no-pager"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("git %s timed out", args[0])
		}
		var exit *exec.ExitError
		if allow1 && errors.As(err, &exit) && exit.ExitCode() == 1 {
			return string(out), nil
		}
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}
