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
	maxOutputHistory  = 20
	maxRunOutputBytes = 512 * 1024 // 512 KiB cap per run to keep viewport snappy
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
	Visible  bool
	Expanded bool
	Runs     []*CommandRun
	Active   int
	vp       viewport.Model
	width    int
	height   int
}

func NewOutputPanel() OutputPanel {
	vp := viewport.New(viewport.WithWidth(60), viewport.WithHeight(6))
	vp.SoftWrap = true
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
			evicted.Session.Cancel()
		}
		p.Runs = p.Runs[len(p.Runs)-maxOutputHistory:]
	}
	p.Active = len(p.Runs) - 1
	p.Visible = true
	p.syncViewport(true)
}

// ApplyEvent updates the matching run with a streamed output chunk or completion event.
func (p *OutputPanel) ApplyEvent(ev runner.PanelEvent) {
	for idx, run := range p.Runs {
		if run.ID != ev.RunID {
			continue
		}
		wasAtBottom := idx == p.Active && p.vp.AtBottom()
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
			p.syncViewport(wasAtBottom)
		}
		return
	}
}

// CancelActive sends termination signal to the active running command (if any).
func (p *OutputPanel) CancelActive() bool {
	run := p.CurrentRun()
	if run == nil || !run.Running || run.Session == nil {
		return false
	}
	run.Session.Cancel()
	return true
}

// CancelAll terminates every running command across the output panel history.
func (p *OutputPanel) CancelAll() {
	for _, r := range p.Runs {
		if r != nil && r.Running && r.Session != nil {
			r.Session.Cancel()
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
	run := p.CurrentRun()
	if run == nil {
		p.vp.SetContent("Nenhuma execução no painel ainda.\nSelecione um comando em modo [panel] ou use Ctrl+P.")
		return
	}
	p.vp.SetContent(run.Output.String())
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
		case run.Running:
			status = lipgloss.NewStyle().Foreground(colWarn).Bold(true).Render("● rodando")
		case run.ExitCode == 0 && run.Err == nil:
			status = lipgloss.NewStyle().Foreground(colSuccess).Bold(true).Render(fmt.Sprintf("✓ ok (%s)", run.Duration.Round(time.Millisecond)))
		default:
			status = lipgloss.NewStyle().Foreground(colError).Bold(true).Render(fmt.Sprintf("✗ exit %d", run.ExitCode))
		}
		hist := fmt.Sprintf("[%d/%d]", p.Active+1, len(p.Runs))
		controls := "Ctrl+X parar · [/] hist · m tamanho · ` ocultar"
		if !run.Running {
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
