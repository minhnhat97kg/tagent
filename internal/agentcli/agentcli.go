package agentcli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"tagent/internal/exitcode"
	"tagent/internal/metrics"
	"text/tabwriter"
	"time"

	"tagent/internal/queue"
	"tagent/internal/report"
	"tagent/internal/scrape"
	"tagent/internal/sharedctx"
	"tagent/internal/sidebar"
	"tagent/internal/spawn"
	"tagent/internal/tmux"
	"tagent/internal/usage"
)

// Agent-to-agent commands (herdr's `agent list/read/prompt/wait`): let one
// agent — or a script — drive another agent's pane. All of them read the
// same @pane_* options the hooks/scraper write; none keep state of their own.
//
//	tagent list
//	tagent name [<pane>] <name>
//	tagent read <pane> [-n 50]
//	tagent new [--name N] [--agent claude] [--cwd DIR] [--no-wait] [-- args]
//	tagent send <pane> [--wait] [--until …] [--timeout …] <text...>
//	tagent report wait|show <file>
//	tagent next
//	tagent kill <pane|name>...
//	tagent reload
//	tagent wait <pane> [--until stopped|idle|waiting] [--timeout 30m]
//	tagent ctx [--global] [ls] | add <text...> | rm <id> | clear [--mine] | scope
//
// <pane> is an agent name (see `name`) or any tmux target (%12, sess:1.2, …).

// DisplayStatus folds @pane_unseen into the status shown to scripts: an idle
// pane the user hasn't looked at yet is reported as "done".
func DisplayStatus(status tmux.PaneStatus, unseen bool) string {
	if status == tmux.StatusIdle && unseen {
		return "done"
	}
	return string(status)
}

// agentJSON is one agent in `list --json` (stable field names for scripts).
type agentJSON struct {
	Pane    string `json:"pane"`
	Name    string `json:"name,omitempty"`
	Agent   string `json:"agent"`
	Status  string `json:"status"`
	Session string `json:"session"`
	Window  string `json:"window"`
	Path    string `json:"path"`
	Elapsed int64  `json:"elapsed_s,omitempty"`
}

func List(args []string, stdout io.Writer) int {
	asJSON := len(args) > 0 && args[0] == "--json"
	var out []agentJSON
	for _, s := range tmux.QuerySessions() {
		for _, w := range s.Windows {
			for _, p := range w.Panes {
				a := agentJSON{Pane: p.PaneID, Name: p.Name, Agent: string(p.Agent), Status: DisplayStatus(p.Status, p.Unseen),
					Session: s.SessionName, Window: w.WindowIndex + ":" + w.WindowName, Path: p.Path}
				if p.Status.IsActive() && p.StartedAt > 0 {
					a.Elapsed = time.Now().Unix() - p.StartedAt
				}
				out = append(out, a)
			}
		}
	}
	if asJSON {
		if out == nil {
			out = []agentJSON{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.Encode(out)
		return exitcode.OK
	}
	for _, a := range out {
		name := a.Name
		if name == "" {
			name = "-"
		}
		fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%s:%s\t%s\n", a.Pane, name, a.Agent, a.Status, a.Session, a.Window, a.Path)
	}
	return exitcode.OK
}

func Read(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("read", flag.ContinueOnError)
	fs.SetOutput(stderr)
	lines := fs.Int("n", 50, "number of lines from the bottom (includes scrollback)")
	pane, ok := parsePaneArg(fs, args, stderr, "read <pane> [-n lines]")
	if !ok {
		return exitcode.Usage
	}
	out, err := tmux.CaptureTail(pane, *lines)
	if err != nil {
		fmt.Fprintln(stderr, "read:", err)
		return exitcode.Failure
	}
	fmt.Fprintln(stdout, out)
	return exitcode.OK
}

// sendEnterDelay separates the typed text from Enter. TUIs like Claude Code
// treat a burst of input as a paste and would swallow an Enter that arrives
// in the same burst as a literal newline.
var sendEnterDelay = 300 * time.Millisecond

// Send is `tagent send` run from a shell: the sender is this process's pane.
func Send(args []string, stdout, stderr io.Writer) int {
	return SendPrompt(args, os.Getenv("TMUX_PANE"), stdout, stderr)
}

// SendPrompt delivers args to a pane. from is the sending pane, "" for system
// sends (the board dispatcher), which are never signed. Only an agent sender is signed.
func SendPrompt(args []string, from string, stdout, stderr io.Writer) int {
	const usage = "usage: tagent send <pane> [--now] [--wait] [--until stopped|idle|waiting] [--timeout 30m] [--report <file>] <text...>"
	if len(args) < 2 {
		fmt.Fprintln(stderr, usage)
		return exitcode.Usage
	}
	pane, err := tmux.ResolvePaneChecked(args[0])
	if err != nil {
		fmt.Fprintln(stderr, "send:", err)
		return exitcode.Failure
	}
	rest := args[1:]
	// Options sit between the pane and the text; the text itself may start
	// with "-", so only these exact flags are consumed.
	wait, now, waitArgs := false, false, []string{pane}
	reportFile, reportTimeout := "", 30*time.Minute
	for len(rest) > 1 {
		switch rest[0] {
		case "--wait":
			wait, rest = true, rest[1:]
			continue
		case "--now":
			now, rest = true, rest[1:]
			continue
		case "--report":
			reportFile, rest = rest[1], rest[2:]
			continue
		case "--until", "--timeout":
			if rest[0] == "--timeout" {
				if d, err := time.ParseDuration(rest[1]); err == nil {
					reportTimeout = d
				}
			}
			wait, waitArgs, rest = true, append(waitArgs, rest[0], rest[1]), rest[2:]
			continue
		}
		break
	}
	text := strings.Join(rest, " ")
	if text == "" {
		fmt.Fprintln(stderr, usage)
		return exitcode.Usage
	}
	// An agent sending to another agent signs the message so the receiver knows whom to answer.
	// Slash commands (/clear, /model ...) stay unsigned: a prefix turns them into plain text.
	if from != "" && from != pane && !strings.HasPrefix(text, "/") && tmux.GetPaneOptionValue(from, tmux.PaneStatusOpt) != "" {
		name := tmux.PaneLabel(from)
		text = fmt.Sprintf("[from %s; reply: tagent send %s <text>] %s", name, name, text)
	}
	awaitDone := func() int { return Wait(waitArgs, stdout, stderr) }
	if reportFile != "" {
		os.Remove(reportFile)
		text += "\n\n" + report.Instruction(reportFile)
		awaitDone = func() int { return waitReport(reportFile, reportTimeout, stdout, stderr) }
	}
	status := tmux.ParsePaneStatus(tmux.GetPaneOptionValue(pane, tmux.PaneStatusOpt))
	busy := queue.Busy(status)
	if now && status == tmux.StatusWaiting {
		// Typing into a pending approval dialog would answer it with
		// whatever the text happens to start with.
		fmt.Fprintf(stderr, "send: %s is waiting for approval; answer it first (or drop --now to queue)\n", tmux.PaneLabel(pane))
		return exitcode.Failure
	}
	if busy && !now {
		// Don't barge into a turn: queue it; the scraper delivers it when
		// the agent is idle again.
		pos, id, err := queue.Push(pane, text)
		if err != nil {
			fmt.Fprintln(stderr, "send:", err)
			return exitcode.Failure
		}
		fmt.Fprintf(stdout, "queued for %s (#%d, it's %s)\n", args[0], pos, status)
		if !wait {
			return exitcode.OK
		}
		for queue.Pending(id) {
			if _, alive := tmux.PaneSessionName(pane); !alive {
				fmt.Fprintf(stderr, "send: %s is gone\n", pane)
				return exitcode.Failure
			}
			time.Sleep(WaitPoll)
		}
		return awaitDone()
	}
	if _, ok := tmux.PaneSessionName(pane); !ok {
		fmt.Fprintf(stderr, "send: no pane %q\n", args[0])
		return exitcode.Failure
	}
	tmux.TypeLine(pane, text)
	if wait {
		return awaitDone()
	}
	return exitcode.OK
}

// Report: `report wait <file> [--timeout 30m]` | `report show <file>`.
func Report(args []string, stdout, stderr io.Writer) int {
	const usage = "usage: tagent report wait <file> [--timeout 30m] | report show <file>"
	if len(args) < 2 {
		fmt.Fprintln(stderr, usage)
		return exitcode.Usage
	}
	switch args[0] {
	case "show":
		b, err := os.ReadFile(args[1])
		if err == nil {
			var r report.Report
			if r, err = report.Parse(b); err == nil {
				fmt.Fprintln(stdout, report.Summary(r))
				return exitcode.OK
			}
		}
		fmt.Fprintln(stderr, "report:", err)
		return exitcode.Failure
	case "wait":
		fs := flag.NewFlagSet("report wait", flag.ContinueOnError)
		fs.SetOutput(stderr)
		timeout := fs.Duration("timeout", 30*time.Minute, "give up after this long (exit 124)")
		file := args[1]
		rest := args[2:]
		if strings.HasPrefix(file, "-") {
			file, rest = "", args[1:]
		}
		if err := fs.Parse(rest); err != nil {
			return exitcode.Usage
		}
		if file == "" && fs.NArg() == 1 {
			file = fs.Arg(0)
		}
		if file == "" {
			fmt.Fprintln(stderr, usage)
			return exitcode.Usage
		}
		return waitReport(file, *timeout, stdout, stderr)
	}
	fmt.Fprintln(stderr, usage)
	return exitcode.Usage
}

func waitReport(file string, timeout time.Duration, stdout, stderr io.Writer) int {
	r, err := report.Wait(file, timeout)
	switch {
	case err == nil:
		fmt.Fprintln(stdout, report.Summary(r))
		return exitcode.OK
	case errors.Is(err, report.ErrTimeout):
		fmt.Fprintf(stderr, "report: timed out waiting for %s\n", file)
		return exitcode.Timeout
	}
	fmt.Fprintln(stderr, "report:", err)
	return exitcode.Failure
}

// Queue lists or clears queued messages: `queue [pane]`, `queue clear <pane>`.
func Queue(args []string, stdout, stderr io.Writer) int {
	if len(args) == 2 && args[0] == "clear" {
		fmt.Fprintf(stdout, "dropped %d message(s)\n", queue.Clear(tmux.ResolvePane(args[1])))
		return exitcode.OK
	}
	panes := queue.Panes()
	if len(args) == 1 {
		panes = []string{tmux.ResolvePane(args[0])}
	}
	n := 0
	for _, p := range panes {
		for i, m := range queue.List(p) {
			fmt.Fprintf(stdout, "%s\t#%d\t%s\n", tmux.PaneLabel(p), i+1, firstLineOf(m))
			n++
		}
	}
	if n == 0 {
		fmt.Fprintln(stdout, "no queued messages")
	}
	return exitcode.OK
}

func firstLineOf(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

// Reload makes running instances pick up a rebuilt binary: respawns every
// sidebar pane (same command, so the new binary) and starts a fresh scraper
// (the newest scraper takes over, the old one exits on its next tick).
func Reload(stdout io.Writer) int {
	out, _ := tmux.RunTmux("list-panes", "-a", "-F", "#{pane_id}|#{"+tmux.PaneRole+"}")
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if id, role, _ := strings.Cut(line, "|"); role == "sidebar" {
			tmux.RunTmux("respawn-pane", "-k", "-t", id)
			n++
		}
	}
	if v, _ := tmux.GetOption("@agent_scrape"); v != "off" {
		tmux.RunTmux("run-shell", "-b", `"#{@agent_sidebar_bin}" scrape >/dev/null 2>&1`)
	}
	fmt.Fprintf(stdout, "reloaded %d sidebar(s) and the scraper\n", n)
	return exitcode.OK
}

var (
	WaitPoll  = spawn.WaitPoll
	WaitGrace = 3 * time.Second
)

// WaitReached reports whether status satisfies --until.
func WaitReached(until string, status tmux.PaneStatus) bool {
	switch until {
	case "idle":
		return status == tmux.StatusIdle || status == tmux.StatusError
	case "waiting":
		return status == tmux.StatusWaiting
	}
	// "stopped": the agent no longer needs time — finished, failed, or
	// needs the user.
	return status == tmux.StatusIdle || status == tmux.StatusError || status == tmux.StatusWaiting
}

func Wait(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	fs.SetOutput(stderr)
	until := fs.String("until", "stopped", "stopped | idle | waiting")
	timeout := fs.Duration("timeout", 30*time.Minute, "give up after this long (exit 124)")
	pane, ok := parsePaneArg(fs, args, stderr, "wait <pane> [--until stopped|idle|waiting] [--timeout 30m]")
	if !ok {
		return exitcode.Usage
	}
	switch *until {
	case "stopped", "idle", "waiting":
	default:
		fmt.Fprintf(stderr, "wait: unknown --until %q\n", *until)
		return exitcode.Usage
	}

	start := time.Now()
	label := tmux.PaneLabel(pane) // read now: a pane that is gone has no name
	sawActive := false
	for {
		if _, alive := tmux.PaneSessionName(pane); !alive {
			fmt.Fprintf(stderr, "wait: pane %s is gone\n", label)
			return exitcode.Failure
		}
		status := tmux.ParsePaneStatus(tmux.GetPaneOptionValue(pane, tmux.PaneStatusOpt))
		sawActive = sawActive || status.IsActive() && status != tmux.StatusWaiting
		// Right after `send`, the hook may not have flipped the pane to
		// running yet — an already-idle pane only counts once it has been
		// seen working, or after a short grace period.
		if WaitReached(*until, status) && (sawActive || time.Since(start) > WaitGrace) {
			fmt.Fprintln(stdout, DisplayStatus(status, tmux.GetPaneOptionValue(pane, tmux.PaneUnseen) == "1"))
			return exitcode.OK
		}
		if time.Since(start) > *timeout {
			fmt.Fprintf(stderr, "wait: timed out, %s is %s\n", label, status)
			return exitcode.Timeout
		}
		time.Sleep(WaitPoll)
	}
}

// parsePaneArg accepts the pane target before or after the flags.
func parsePaneArg(fs *flag.FlagSet, args []string, stderr io.Writer, usage string) (string, bool) {
	var pane string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		pane, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return "", false
	}
	if pane == "" && fs.NArg() > 0 {
		pane = fs.Arg(0)
	}
	if pane == "" {
		fmt.Fprintln(stderr, "usage: tagent", usage)
		return "", false
	}
	id, err := tmux.ResolvePaneChecked(pane)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return "", false
	}
	return id, true
}

// selfPane is the pane this command runs in ($TMUX_PANE), "" outside tmux.
func selfPane() string { return os.Getenv("TMUX_PANE") }

func Name(args []string, stderr io.Writer) int {
	var pane, name string
	switch len(args) {
	case 1:
		pane, name = selfPane(), args[0]
	case 2:
		id, err := tmux.ResolvePaneChecked(args[0])
		if err != nil {
			fmt.Fprintln(stderr, "name:", err)
			return exitcode.Failure
		}
		pane, name = id, args[1]
	}
	if pane == "" {
		fmt.Fprintln(stderr, "usage: tagent name [<pane>] <name>   (\"\" resets to a nickname)")
		return exitcode.Usage
	}
	if err := tmux.RenamePane(pane, name); err != nil {
		fmt.Fprintln(stderr, "name:", err)
		return exitcode.Failure
	}
	return exitcode.OK
}

func Ctx(args []string, stdout, stderr io.Writer) int {
	// --global anywhere picks the cross-project board; otherwise the board
	// of the project containing the current directory.
	scope := ""
	var rest []string
	for _, a := range args {
		if a == "--global" {
			scope = sharedctx.Global
		} else {
			rest = append(rest, a)
		}
	}
	if scope == "" {
		wd, _ := os.Getwd()
		scope = sharedctx.Scope(wd)
	}
	sub := "ls"
	if len(rest) > 0 {
		sub, rest = rest[0], rest[1:]
	}
	pane := selfPane()
	author := pane
	if pane != "" {
		if n := tmux.GetPaneOptionValue(pane, tmux.PaneName); n != "" {
			author = n
		}
	}
	if author == "" {
		author = "user"
	}

	switch sub {
	case "ls":
		for _, e := range sharedctx.List(scope) {
			fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\n", e.ID, e.Author, e.Time.Format("01-02 15:04"), e.Text)
		}
		return exitcode.OK
	case "add":
		e, err := sharedctx.Add(scope, author, pane, strings.Join(rest, " "))
		if err != nil {
			fmt.Fprintln(stderr, "ctx add:", err)
			return exitcode.Failure
		}
		fmt.Fprintln(stdout, e.ID)
		return exitcode.OK
	case "rm":
		code := exitcode.OK
		for _, id := range rest {
			if err := sharedctx.Remove(scope, id); err != nil {
				fmt.Fprintln(stderr, "ctx rm:", err)
				code = exitcode.Failure
			}
		}
		return code
	case "clear":
		only := ""
		if len(rest) > 0 && rest[0] == "--mine" {
			only = author
		}
		fmt.Fprintf(stdout, "removed %d\n", sharedctx.Clear(scope, only))
		return exitcode.OK
	case "scope":
		fmt.Fprintln(stdout, sharedctx.Dir(scope))
		return exitcode.OK
	}
	fmt.Fprintln(stderr, "usage: tagent ctx [--global] [ls] | add <text...> | rm <id...> | clear [--mine] | scope")
	return exitcode.Usage
}

// ─── new: spawn an agent in its project session ─────────────────────────────

func New(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	fs.SetOutput(stderr)
	o := spawn.Opts{}
	fs.StringVar(&o.Name, "name", "", "agent name (see `name`); default: the role")
	fs.StringVar(&o.Agent, "agent", "", "harness (default: configured agent, else claude)")
	fs.StringVar(&o.Model, "model", "", "model (default: configured @agent_model)")
	fs.StringVar(&o.Cwd, "cwd", "", "working directory (default: the current directory)")
	fs.StringVar(&o.Role, "role", "", "repo agent defined by the selected harness")
	fs.StringVar(&o.Role, "repo-agent", "", "repo agent defined by the selected harness")
	fs.StringVar(&o.Ticket, "ticket", "", "bind the pane to a ticket (per-ticket chat)")
	fs.BoolVar(&o.Worktree, "worktree", false, "run in its own git worktree on branch agent/<name>")
	fs.BoolVar(&o.Terminal, "terminal", false, "open a plain shell (no agent), kept from idle cleanup")
	noWait := fs.Bool("no-wait", false, "don't wait for the agent to come up")
	if err := fs.Parse(args); err != nil {
		return exitcode.Usage
	}
	o.Args, o.Wait = fs.Args(), !*noWait
	pane, warn, err := spawn.Agent(o)
	if err != nil {
		fmt.Fprintln(stderr, "new:", err)
		return exitcode.Failure
	}
	fmt.Fprintln(stdout, pane)
	if warn != "" {
		fmt.Fprintln(stderr, "new:", warn)
	}
	return exitcode.OK
}

// Kill closes agent panes by name or pane id. Only panes that report an
// agent (@pane_agent) are killed — a typo must not close a shell or an
// editor — and never the caller's own pane. A window left with only
// its sidebar is closed too.
func Kill(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: tagent kill <pane|name>...")
		return exitcode.Usage
	}
	code := exitcode.OK
	for _, target := range args {
		// Checked: tmux may answer an unknown target with the current pane.
		pane, err := tmux.ResolvePaneChecked(target)
		if err != nil {
			fmt.Fprintln(stderr, "kill:", err)
			code = exitcode.Failure
			continue
		}
		id := tmux.DisplayMessage(pane, "#{pane_id}")
		switch {
		case id == "":
			fmt.Fprintf(stderr, "kill: no pane %q\n", target)
			code = exitcode.Failure
		case id == selfPane():
			fmt.Fprintf(stderr, "kill: %s is this pane — refusing\n", target)
			code = exitcode.Failure
		case tmux.GetPaneOptionValue(id, tmux.PaneAgent) == "" && tmux.GetPaneOptionValue(id, tmux.PaneKeep) != "1":
			fmt.Fprintf(stderr, "kill: %s (%s) is not an agent pane — refusing\n", target, id)
			code = exitcode.Failure
		default:
			window := tmux.DisplayMessage(id, "#{window_id}")
			label := tmux.PaneLabel(id)
			if _, err := tmux.RunTmuxCapture("kill-pane", "-t", id); err != nil {
				fmt.Fprintf(stderr, "kill: %s: %v\n", target, err)
				code = exitcode.Failure
				continue
			}
			// kill-pane doesn't fire pane-exited, so close a window left with
			// only its tagent sidebar explicitly.
			if sidebar.AutoClose([]string{window}) != exitcode.OK {
				fmt.Fprintf(stderr, "kill: agent pane closed, but couldn't close window %s\n", window)
				code = exitcode.Failure
			}
			fmt.Fprintf(stdout, "killed %s (%s)\n", label, id)
		}
	}
	return code
}

// Next is the avatar's quick action from anywhere (prefix + a): act on
// the most urgent agent — jump to one that waits on you or failed; for one
// that finished, send @agent_done_prompt if set, else jump to it.
func Next(stdout io.Writer) int {
	alerts := sidebar.Alerts(tmux.QuerySessions())
	if len(alerts) == 0 {
		fmt.Fprintln(stdout, "nothing needs you")
		tmux.RunTmux("display-message", "tagent: nothing needs you")
		return exitcode.OK
	}
	from := selfPane()
	if from == "" {
		out, _ := tmux.RunTmux("display-message", "-p", "#{pane_id}")
		from = strings.TrimSpace(out)
	}
	fmt.Fprintln(stdout, sidebar.Act(alerts[0], sidebar.AvatarConfigFromTmux(), from))
	return exitcode.OK
}

// Answer answers an agent's approval/question prompt from outside its
// pane: the option key (1, 2, … or y/n) must be one of those on screen.
func Answer(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(stderr, "usage: tagent answer <pane> <option>   (see the options with `tagent answer <pane> ?`)")
		return exitcode.Usage
	}
	pane, err := tmux.ResolvePaneChecked(args[0])
	if err != nil {
		fmt.Fprintln(stderr, "answer:", err)
		return exitcode.Failure
	}
	screen, ok := tmux.RunTmux("capture-pane", "-p", "-t", pane)
	if !ok {
		fmt.Fprintf(stderr, "answer: no pane %q\n", args[0])
		return exitcode.Failure
	}
	d, ok := scrape.ParseDialog(screen)
	if !ok {
		fmt.Fprintf(stderr, "answer: %s has no prompt on screen\n", args[0])
		return exitcode.Failure
	}
	for _, o := range d.Options {
		if o.Key == args[1] {
			scrape.Answer(pane, o.Key)
			fmt.Fprintf(stdout, "answered %s: %s\n", args[0], o.Label)
			return exitcode.OK
		}
	}
	fmt.Fprintln(stdout, d.Question)
	for _, o := range d.Options {
		fmt.Fprintf(stdout, "  %s  %s\n", o.Key, o.Label)
	}
	if args[1] != "?" {
		return exitcode.Failure
	}
	return exitcode.OK
}

// Tokens prints each Claude agent's token usage (from its transcript)
// and the total.
func Tokens(stdout io.Writer) int {
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "AGENT\tPANE\tTOKENS")
	var total usage.Tokens
	n := 0
	for _, s := range tmux.QuerySessions() {
		for _, win := range s.Windows {
			for _, p := range win.Panes {
				t, ok := metrics.Usage.Tokens(p.SessionID)
				if !ok {
					continue
				}
				name := p.Name
				if name == "" {
					name = string(p.Agent)
				}
				fmt.Fprintf(w, "%s\t%s\t%s\n", name, p.PaneID, t.Short())
				total.Add(t)
				n++
			}
		}
	}
	if n == 0 {
		fmt.Fprintln(stdout, "no agent with a readable transcript (token usage is read from Claude Code sessions)")
		return exitcode.OK
	}
	fmt.Fprintf(w, "total\t\t%s\n", total.Short())
	w.Flush()
	return exitcode.OK
}
