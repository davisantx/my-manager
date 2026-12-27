package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/davisantx/my-manager/internal/runner"
)

const (
	maxOutputHistory     = 20
	maxRunOutputBytes    = 512 * 1024 // 512 KiB cap per run to keep viewport snappy
	viewportSyncInterval = 60 * time.Millisecond
)

// CommandRun stores state and captured output for one embedded-panel command execution.
type CommandRun struct {
	ID        string
	Name      string
	Command   string
	WorkDir   string
	Output    strings.Builder
	Truncated bool
	Running   bool
	ExitCode  int
	Err       error
	StartedAt time.Time
	Duration  time.Duration
	Session   *runner.PanelSession
}

// OutputPanel is the collapsible bottom drawer displaying live stdout/stderr from panel commands.
type OutputPanel struct {
	Visible           bool
	Expanded          bool
	Runs              []*CommandRun
	Active            int
	vp                viewport.Model
	width             int
	height            int
	dirty             bool
	pendingGotoBottom bool
	flushScheduled    bool
	lastSync          time.Time
}

func NewOutputPanel() OutputPanel {
	vp := viewport.New(viewport.WithWidth(60), viewport.WithHeight(6))
	vp.SoftWrap = false
	return OutputPanel{
		vp:     vp,
		Active: -1,
	}
}

func (p *OutputPanel) SetSize(w, h int) {
	p.width = w
	p.height = h
	innerW := max(10, w-4)
	innerH := max(2, h-3)
	p.vp.SetWidth(innerW)
	p.vp.SetHeight(innerH)
	p.syncViewport(false)
}

// StartRun registers a newly launched PanelSession and opens the drawer.
func (p *OutputPanel) StartRun(name string, sess *runner.PanelSession) {
	run := &CommandRun{
		ID:        sess.RunID,
		Name:      name,
		Command:   sess.Command,
		WorkDir:   sess.WorkDir,
		Running:   true,
		StartedAt: sess.Started,
		Session:   sess,
	}
	run.Output.WriteString(fmt.Sprintf("$ %s\n", sess.Command))
	if sess.WorkDir != "" {
		run.Output.WriteString(fmt.Sprintf("cwd: %s\n\n", sess.WorkDir))
	}

	p.Runs = append(p.Runs, run)
	if len(p.Runs) > maxOutputHistory {
		evicted := p.Runs[0]
		if evicted != nil && evicted.Running && evicted.Session != nil {
			evicted.Session.Stop()
		}
		p.Runs = p.Runs[len(p.Runs)-maxOutputHistory:]
	}
	p.Active = len(p.Runs) - 1
	p.Visible = true
	p.syncViewport(true)
}

// ApplyEvent updates the matching run with a streamed output chunk or completion event.
// Returns true when the caller should schedule a coalesced Flush tick to avoid O(N^2) re-wrapping.
func (p *OutputPanel) ApplyEvent(ev runner.PanelEvent) (scheduleFlush bool) {
	for idx, run := range p.Runs {
		if run.ID != ev.RunID {
			continue
		}
		wasAtBottom := idx == p.Active && (p.vp.AtBottom() || p.pendingGotoBottom)
		if ev.Chunk != "" && !run.Truncated {
			remaining := maxRunOutputBytes - run.Output.Len()
			if remaining <= 0 {
				run.Truncated = true
				run.Output.WriteString("\n[... output truncado em 512KB ...]\n")
			} else if len(ev.Chunk) > remaining {
				run.Output.WriteString(ev.Chunk[:remaining])
				run.Truncated = true
				run.Output.WriteString("\n[... output truncado em 512KB ...]\n")
			} else {
				run.Output.WriteString(ev.Chunk)
			}
		}
		if ev.Done {
			run.Running = false
			run.ExitCode = ev.ExitCode
			run.Err = ev.Err
			run.Duration = ev.Duration
			if ev.Err != nil {
				run.Output.WriteString(fmt.Sprintf("\n[finalizado com código %d em %s]\n", ev.ExitCode, ev.Duration.Round(time.Millisecond)))
			} else {
				run.Output.WriteString(fmt.Sprintf("\n[ok em %s]\n", ev.Duration.Round(time.Millisecond)))
			}
		}
		if idx == p.Active {
			if ev.Done || p.lastSync.IsZero() || time.Since(p.lastSync) >= viewportSyncInterval {
				p.syncViewport(wasAtBottom)
				return false
			}
			p.dirty = true
			if wasAtBottom {
				p.pendingGotoBottom = true
			}
			if !p.flushScheduled {
				p.flushScheduled = true
				return true
			}
		}
		return false
	}
	return false
}

// Flush applies any coalesced output updates to the viewport.
func (p *OutputPanel) Flush() {
	p.flushScheduled = false
	if !p.dirty {
		return
	}
	p.syncViewport(p.pendingGotoBottom)
}

// CancelActive stops the active running command — or, if the active run already finished,
// switches to and stops the most recent running command in history.
// Pressing Ctrl+X a second time on a stopping command escalates immediately to SIGKILL.
func (p *OutputPanel) CancelActive() (name string, forced bool, ok bool) {
	run := p.CurrentRun()
	if run == nil || !run.Running || run.Session == nil {
		// Fall back to the most recent running command so "● cmd" is always stoppable with Ctrl+X.
		for i := len(p.Runs) - 1; i >= 0; i-- {
			r := p.Runs[i]
			if r != nil && r.Running && r.Session != nil {
				p.Active = i
				p.Visible = true
				p.syncViewport(true)
				run = r
				break
			}
		}
	}
	if run == nil || !run.Running || run.Session == nil {
		return "", false, false
	}
	if run.Session.Stopping() {
		run.Session.ForceKill()
		return run.Name, true, true
	}
	run.Session.Stop()
	return run.Name, false, true
}

// CancelAll requests termination for every running command across the output panel history.
func (p *OutputPanel) CancelAll() {
	for _, r := range p.Runs {
		if r != nil && r.Running && r.Session != nil {
			r.Session.Stop()
		}
	}
}

// Shutdown terminates every running panel command and synchronously waits (up to timeout)
// for process groups to exit, escalating to SIGKILL if needed so no orphans survive app exit.
func (p *OutputPanel) Shutdown(timeout time.Duration) {
	var running []*runner.PanelSession
	for _, r := range p.Runs {
		if r != nil && r.Running && r.Session != nil {
			r.Session.Stop()
			running = append(running, r.Session)
		}
	}
	if len(running) == 0 {
		return
	}
	if timeout <= 0 {
		timeout = 1200 * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	for _, sess := range running {
		rem := time.Until(deadline)
		if rem <= 0 {
			sess.ForceKill()
			sess.Wait(150 * time.Millisecond)
			continue
		}
		if !sess.Wait(rem) {
			sess.ForceKill()
			sess.Wait(150 * time.Millisecond)
		}
	}
}

// HasRunning reports whether any panel command is currently executing.
func (p *OutputPanel) HasRunning() bool {
	for _, r := range p.Runs {
		if r.Running {
			return true
		}
	}
	return false
}

// CurrentRun returns the currently displayed command execution.
func (p *OutputPanel) CurrentRun() *CommandRun {
	if p.Active < 0 || p.Active >= len(p.Runs) {
		return nil
	}
	return p.Runs[p.Active]
}

// NextRun / PrevRun cycles through recent command executions.
func (p *OutputPanel) PrevRun() {
	if len(p.Runs) == 0 {
		return
	}
	p.Active = clampInt(p.Active-1, 0, len(p.Runs)-1)
	p.syncViewport(true)
}

func (p *OutputPanel) NextRun() {
	if len(p.Runs) == 0 {
		return
	}
	p.Active = clampInt(p.Active+1, 0, len(p.Runs)-1)
	p.syncViewport(true)
}

func (p *OutputPanel) Update(msg tea.KeyPressMsg) {
	if p.dirty {
		p.Flush()
	}
	switch msg.String() {
	case "j", "down":
		p.vp.ScrollDown(1)
	case "k", "up":
		p.vp.ScrollUp(1)
	case "pgdown", "ctrl+d":
		p.vp.HalfPageDown()
	case "pgup", "ctrl+u":
		p.vp.HalfPageUp()
	case "G", "end":
		p.vp.GotoBottom()
	case "g", "home":
		p.vp.GotoTop()
	case "[":
		p.PrevRun()
	case "]":
		p.NextRun()
	case "m", "M":
		p.Expanded = !p.Expanded
	}
}

func (p *OutputPanel) syncViewport(gotoBottom bool) {
	p.dirty = false
	p.pendingGotoBottom = false
	p.flushScheduled = false
	p.lastSync = time.Now()
	run := p.CurrentRun()
	if run == nil {
		p.vp.SetContent("Nenhuma execução no painel ainda.\nSelecione um comando em modo [panel] ou use Ctrl+P.")
		return
	}
	p.vp.SetContent(WrapLinear(run.Output.String(), p.vp.Width()))
	if gotoBottom {
		p.vp.GotoBottom()
	}
}

func (p *OutputPanel) View(styles Styles, focused bool) string {
	box := styles.Pane
	if focused {
		box = styles.PaneFocused
	}
	innerW := max(10, p.width-4)

	var header string
	run := p.CurrentRun()
	if run == nil {
		header = styles.SectionTitle.Render("Output Panel") + "  " + styles.ItemMuted.Render("[` ocultar]")
	} else {
		var status string
		switch {
		case run.Running && run.Session != nil && run.Session.Stopping():
			status = lipgloss.NewStyle().Foreground(colError).Bold(true).Render("● parando...")
		case run.Running:
			status = lipgloss.NewStyle().Foreground(colWarn).Bold(true).Render("● rodando")
		case run.ExitCode == 0 && run.Err == nil:
			status = lipgloss.NewStyle().Foreground(colSuccess).Bold(true).Render(fmt.Sprintf("✓ ok (%s)", run.Duration.Round(time.Millisecond)))
		default:
			status = lipgloss.NewStyle().Foreground(colError).Bold(true).Render(fmt.Sprintf("✗ exit %d", run.ExitCode))
		}
		hist := fmt.Sprintf("[%d/%d]", p.Active+1, len(p.Runs))
		controls := "Ctrl+X parar · [/] hist · m tamanho · ` ocultar"
		if run.Running && run.Session != nil && run.Session.Stopping() {
			controls = "Ctrl+X forçar SIGKILL · ` ocultar"
		} else if !run.Running {
			controls = "[/] hist · m tamanho · j/k rolar · ` ocultar"
		}
		left := fmt.Sprintf("%s %s %s", status, styles.SectionTitle.Render(Truncate(run.Name, 26)), styles.ItemMuted.Render(hist))
		right := styles.ItemMuted.Render(controls)
		gap := innerW - lipgloss.Width(left) - lipgloss.Width(right)
		if gap < 1 {
			header = Truncate(left, innerW)
		} else {
			header = left + strings.Repeat(" ", gap) + right
		}
	}

	body := header + "\n" + p.vp.View()
	return box.Width(p.width).Height(p.height).Render(body)
}
