package sidebar

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"tagent/internal/config"
	"tagent/internal/metrics"
	"tagent/internal/quota"
	"tagent/internal/tasks"
)

type metricMsg struct {
	Scope string
	State metrics.State
}

func (m Model) metricRefreshCmd() tea.Cmd {
	scope := m.notesScope
	if scope == "" {
		if id, ok := paneIDAt(m.rows, m.cursor); ok {
			if p, found := paneInfoByID(m.sessions, id); found && p.Path != "" {
				scope = tasks.Scope(p.Path)
			}
		}
	}
	sessions := m.sessions
	return func() tea.Msg {
		if scope == "" {
			return metricMsg{}
		}
		state := metrics.Usage.Refresh(scope, sessions)
		return metricMsg{Scope: scope, State: state}
	}
}

// meterLine renders "5h ▰▰▱▱▱ 42%" like the web Meter: green <70, amber >=70, red >=90, muted when unknown.
func (m Model) meter(label string, used *float64) string {
	const cells = 5
	muted := lipgloss.NewStyle().Foreground(m.theme.TextMuted)
	if used == nil {
		return muted.Render(label + " " + strings.Repeat("▱", cells) + " –")
	}
	v := max(0, min(100, *used))
	color := m.theme.StatusRunning
	if v >= 90 {
		color = m.theme.StatusError
	} else if v >= 70 {
		color = m.theme.StatusWaiting
	}
	n := int(v*cells/100 + 0.5)
	bar := lipgloss.NewStyle().Foreground(color).Render(strings.Repeat("▰", n)) +
		lipgloss.NewStyle().Foreground(m.theme.Border).Render(strings.Repeat("▱", cells-n))
	return muted.Render(label+" ") + bar + lipgloss.NewStyle().Foreground(m.theme.TextPrimary).Render(fmt.Sprintf(" %.0f%%", v))
}

// quotaCell is "● 88%": a dot colored like the web Meter (green <70, amber >=70, red >=90, muted when unknown).
func (m Model) quotaCell(used *float64) string {
	if used == nil {
		return lipgloss.NewStyle().Foreground(m.theme.TextMuted).Render("○  –")
	}
	v := max(0, min(100, *used))
	color := m.theme.StatusRunning
	if v >= 90 {
		color = m.theme.StatusError
	} else if v >= 70 {
		color = m.theme.StatusWaiting
	}
	return lipgloss.NewStyle().Foreground(color).Render("●") + lipgloss.NewStyle().Foreground(m.theme.TextPrimary).Render(fmt.Sprintf(" %3.0f%%", v))
}

// quotaGrid is the provider quotas as a grid: a 5h/7d header over one row per provider.
func (m Model) quotaGrid(ps map[string]quota.Provider) []string {
	dim := lipgloss.NewStyle().Foreground(m.theme.TextMuted)
	out := []string{dim.Render(fmt.Sprintf("%-7s %-7s %s", "", "5h", "7d"))}
	for _, name := range []string{"Claude", "Codex"} {
		if !config.UsageShown(name) {
			continue
		}
		p := ps[name]
		row := lipgloss.NewStyle().Foreground(m.theme.TextPrimary).Bold(true).Render(fmt.Sprintf("%-7s", name)) + " " + m.quotaCell(p.Five.Used) + "  " + m.quotaCell(p.Week.Used)
		if p.Stale {
			row += dim.Render(" stale")
		}
		out = append(out, row)
	}
	return out
}

func (m Model) chartDaysOrDefault() int {
	if m.chartDays == 0 {
		return 7
	}
	return m.chartDays
}

// chartLine is the sparkline row: the last day (today) is bright, earlier days muted.
func (m Model) chartLine(width int) string {
	window := metrics.TokenWindow(m.metricState, time.Now(), m.chartDaysOrDefault())
	runes := []rune(window.Sparkline)
	spark := ""
	if n := len(runes); n > 0 {
		spark = lipgloss.NewStyle().Foreground(m.theme.TextDim).Render(string(runes[:n-1])) +
			lipgloss.NewStyle().Foreground(m.theme.TextPrimary).Render(string(runes[n-1:]))
	}
	if width < 28 {
		return " " + spark
	}
	return " " + spark + lipgloss.NewStyle().Foreground(m.theme.TextMuted).Render("  "+compactTokens(window.Total)+" in "+fmt.Sprintf("%dd", m.chartDaysOrDefault()))
}

func compactTokens(n int64) string {
	if n >= 1000000 {
		return fmt.Sprintf("%.1fM", float64(n)/1000000)
	}
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprint(n)
}

// quotaGet reads the provider quotas; tests stub it so the golden does not depend on this machine.
var quotaGet = func() quota.Snapshot { return metrics.Usage.Quota() }

// usageLines is the Usage card body for rows body rows: what runs now, then the
// provider quotas, tokens today and the sparkline. Now and tokens always show;
// the sparkline comes next if one row is left, then the quota grid if its three
// rows and width fit too.
func (m Model) usageLines(width, rows int) []string {
	dim := lipgloss.NewStyle().Foreground(m.theme.TextMuted)
	_, now := metrics.OverviewFacts(m.scopePanes(""), m.notes, m.metricState)
	var out []string
	if len(now) > 0 {
		out = append(out, lipgloss.NewStyle().Foreground(m.theme.StatusRunning).Render(fitLine("Now  "+strings.Join(now, " · "), width)))
	}
	left := rows - len(out) - 1 // the tokens row
	chart := left >= 1
	left -= b2i(chart)
	if left >= 3 && (config.UsageShown("Claude") || config.UsageShown("Codex")) {
		q := quotaGet()
		grid := m.quotaGrid(map[string]quota.Provider{"Claude": q.Claude, "Codex": q.Codex})
		fits := true
		for _, l := range grid {
			fits = fits && ansi.StringWidth(l) <= width
		}
		if fits {
			out = append(out, grid...)
		}
	}
	today := metrics.TokenWindow(m.metricState, time.Now(), 7).Today
	out = append(out, dim.Render("Tokens today ")+lipgloss.NewStyle().Foreground(m.theme.TextPrimary).Bold(true).Render(compactTokens(today)))
	if chart {
		out = append(out, m.chartLine(width))
	}
	return out
}
