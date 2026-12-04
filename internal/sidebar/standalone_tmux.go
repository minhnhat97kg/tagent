package sidebar

import (
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tagent/internal/tasks"
	"tagent/internal/tmux"
)

type paneShotMsg struct {
	id, text string
	cx, cy   int
	cursorOn bool
}

type shotTickMsg struct{}

// openShell reuses an empty pane of the cwd's project session or starts a plain shell.
func openShell(cwd string) tea.Cmd {
	return func() tea.Msg {
		session, spare, err := tmux.ProjectSession(tasks.MainRoot(cwd))
		if err != nil {
			return shellMsg{}
		}
		target := session + ":"
		if spare != "" { // fresh session: its first window is the shell
			id, _ := tmux.RunTmuxCapture("display-message", "-p", "-t", spare, "#{pane_id}")
			return shellMsg{id: strings.TrimSpace(id)}
		}
		panes, _ := tmux.RunTmux("list-panes", "-s", "-t", session, "-F", "#{pane_id} #{@pane_agent}")
		for _, line := range strings.Split(panes, "\n") {
			if fields := strings.Fields(line); len(fields) == 1 {
				return shellMsg{id: fields[0]}
			}
		}
		id, _ := tmux.RunTmuxCapture("new-window", "-d", "-t", target, "-c", cwd, "-P", "-F", "#{pane_id}")
		return shellMsg{id: strings.TrimSpace(id)}
	}
}

// shotTick polls the agent's screen: fast while typing into it, slower when
// only watching.
func shotTick(typing bool) tea.Cmd {
	d := 150 * time.Millisecond
	if typing {
		d = 40 * time.Millisecond
	}
	return tea.Tick(d, func(time.Time) tea.Msg { return shotTickMsg{} })
}

type shotNowMsg struct{}

// capture grabs the pane's screen and cursor in one tmux call.
func capture(id string) tea.Cmd {
	return func() tea.Msg {
		out, _ := tmux.RunTmux("capture-pane", "-e", "-p", "-t", id, ";",
			"display-message", "-p", "-t", id, "#{cursor_x} #{cursor_y} #{cursor_flag}")
		out = strings.TrimRight(out, "\n")
		msg := paneShotMsg{id: id}
		i := strings.LastIndexByte(out, '\n')
		if f := strings.Fields(out[i+1:]); len(f) == 3 {
			msg.cx, _ = strconv.Atoi(f[0])
			msg.cy, _ = strconv.Atoi(f[1])
			msg.cursorOn = f[2] == "1"
			out = out[:max(i, 0)]
		}
		msg.text = out
		return msg
	}
}

type fittedMsg struct{ borrowed string }

// fitPane makes the agent's pane exactly w×h by zooming it in its window.
// A window of the user's own sessions is borrowed even while a client shows
// it (that client sees it zoomed meanwhile) and handed back (restoreWindow)
// when we move on or quit.
func fitPane(id string, w, h int) tea.Msg {
	if id == "" {
		return nil
	}
	f := strings.Fields(tmux.DisplayMessage(id, "#{@agent_hidden} #{window_id} #{window_zoomed_flag}"))
	if len(f) != 3 {
		return nil
	}
	win, wasZoomed := f[1], f[2] == "1"
	active := tmux.DisplayMessage(win, "#{pane_id}") // window's active pane, given back later
	tmux.RunTmux("resize-window", "-t", win, "-x", strconv.Itoa(w), "-y", strconv.Itoa(h))
	tmux.RunTmux("select-pane", "-t", id)
	if tmux.DisplayMessage(id, "#{window_zoomed_flag}") != "1" {
		tmux.RunTmux("resize-pane", "-Z", "-t", id)
	}
	if f[0] == "1" {
		return nil
	}
	if wasZoomed {
		active = "" // the user had it zoomed: give it back zoomed
	}
	return fittedMsg{borrowed: win + " " + active}
}

// restoreWindow undoes fitPane on a window of the user's own session
// ("<window> <pane active before>", no pane when it was zoomed already):
// unzoom, reselect that pane and let tmux size the window to its clients.
func restoreWindow(borrowed string) {
	win, active, _ := strings.Cut(borrowed, " ")
	if win == "" {
		return
	}
	if active != "" {
		if tmux.DisplayMessage(win, "#{window_zoomed_flag}") == "1" {
			tmux.RunTmux("resize-pane", "-Z", "-t", win)
		}
		tmux.RunTmux("select-pane", "-t", active)
	}
	tmux.RunTmux("set-option", "-wu", "-t", win, "window-size")
}

// keyQueue serializes keys typed into the agent: one goroutine runs the
// send-keys calls in order (tea.Cmds run concurrently and would reorder them).
var keyQueue = func() chan func() {
	q := make(chan func(), 512)
	go func() {
		for f := range q {
			f()
		}
	}()
	return q
}()

// forwardKey types a key press into the agent's pane.
func forwardKey(id string, k tea.KeyMsg) tea.Cmd {
	key, literal := tmuxKey(k)
	if id == "" || key == "" {
		return nil
	}
	keyQueue <- func() {
		if literal {
			tmux.RunTmux("send-keys", "-t", id, "-l", key)
		} else {
			tmux.RunTmux("send-keys", "-t", id, key)
		}
	}
	return nil
}

// forwardMouse passes a mouse event to the agent as an SGR report, but only
// when the agent asked for mouse input (x, y are 0-based inside its screen).
func forwardMouse(id string, e tea.MouseMsg, x, y int) {
	if id == "" || x < 0 {
		return
	}
	var code int
	switch e.Button {
	case tea.MouseButtonLeft:
		code = 0
	case tea.MouseButtonMiddle:
		code = 1
	case tea.MouseButtonRight:
		code = 2
	case tea.MouseButtonWheelUp:
		code = 64
	case tea.MouseButtonWheelDown:
		code = 65
	default:
		return
	}
	end := "M"
	if e.Action == tea.MouseActionRelease {
		end = "m"
	} else if e.Action == tea.MouseActionMotion {
		code += 32
	}
	seq := "\x1b[<" + strconv.Itoa(code) + ";" + strconv.Itoa(x+1) + ";" + strconv.Itoa(y+1) + end
	keyQueue <- func() {
		if tmux.DisplayMessage(id, "#{mouse_any_flag}") == "1" {
			tmux.RunTmux("send-keys", "-t", id, "-l", seq)
		}
	}
}

var specialKeys = map[string]string{
	"enter": "Enter", "tab": "Tab", "backspace": "BSpace", "esc": "Escape",
	"up": "Up", "down": "Down", "left": "Left", "right": "Right", "delete": "DC", "insert": "IC",
	"home": "Home", "end": "End", "pgup": "PPage", "pgdown": "NPage", " ": "Space",
}

// tmuxKey maps a Bubble Tea key to a `send-keys` argument; literal means
// send-keys -l (plain text). Modifiers (ctrl+, alt+, shift+) combine with a
// named key, an F-key or a single character.
func tmuxKey(k tea.KeyMsg) (key string, literal bool) {
	if k.Type == tea.KeyRunes && !k.Alt {
		return string(k.Runes), true
	}
	s := k.String()
	if s == "shift+tab" {
		return "BTab", false
	}
	mods := ""
	for {
		switch {
		case strings.HasPrefix(s, "ctrl+") && len(s) > 5:
			mods, s = mods+"C-", s[5:]
			continue
		case strings.HasPrefix(s, "alt+") && len(s) > 4:
			mods, s = mods+"M-", s[4:]
			continue
		case strings.HasPrefix(s, "shift+") && len(s) > 6:
			mods, s = mods+"S-", s[6:]
			continue
		}
		break
	}
	if name, ok := specialKeys[s]; ok {
		return mods + name, false
	}
	if len(s) >= 2 && s[0] == 'f' {
		if n, err := strconv.Atoi(s[1:]); err == nil && n >= 1 && n <= 20 {
			return mods + "F" + s[1:], false
		}
	}
	if len([]rune(s)) == 1 && mods != "" {
		return mods + s, false
	}
	return "", false
}
