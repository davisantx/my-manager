package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/davisantx/my-manager/internal/domain"
	"github.com/davisantx/my-manager/internal/logging"
	"github.com/davisantx/my-manager/internal/store"
)

const (
	gracefulKillTimeout = 400 * time.Millisecond
	pipeDrainTimeout    = 200 * time.Millisecond
)

// PanelEvent streams output chunks and completion status from an embedded panel command.
type PanelEvent struct {
	RunID    string
	Chunk    string
	Done     bool
	ExitCode int
	Err      error
	Duration time.Duration
}

// PanelSession manages a running embedded-panel command and its live output stream.
type PanelSession struct {
	RunID   string
	Command string
	WorkDir string
	Events  <-chan PanelEvent
	Cancel  context.CancelFunc
	Started time.Time

	pgid      int
	killMu    sync.Mutex
	reaped    bool
	stopping  atomic.Bool
	forceCh   chan struct{}
	forceOnce sync.Once
	doneCh    chan struct{}
	closePipe func()
}

// Stopping reports whether cancellation has already been requested for this session.
func (s *PanelSession) Stopping() bool {
	if s == nil {
		return false
	}
	return s.stopping.Load()
}

// Stop requests a graceful termination (SIGTERM -> SIGKILL escalation after gracefulKillTimeout).
func (s *PanelSession) Stop() {
	if s == nil {
		return
	}
	s.stopping.Store(true)
	if s.Cancel != nil {
		s.Cancel()
	}
}

// ForceKill immediately sends SIGKILL to the entire process group and breaks any stuck stdout/stderr read.
func (s *PanelSession) ForceKill() {
	if s == nil {
		return
	}
	s.stopping.Store(true)
	s.killGroup(syscall.SIGKILL)
	if s.closePipe != nil {
		s.closePipe()
	}
	s.forceOnce.Do(func() {
		if s.forceCh != nil {
			close(s.forceCh)
		}
	})
	if s.Cancel != nil {
		s.Cancel()
	}
}

// Wait blocks until the command process has been reaped or timeout expires.
func (s *PanelSession) Wait(timeout time.Duration) bool {
	if s == nil || s.doneCh == nil {
		return true
	}
	if timeout <= 0 {
		<-s.doneCh
		return true
	}
	select {
	case <-s.doneCh:
		return true
	case <-time.After(timeout):
		return false
	}
}

func (s *PanelSession) killGroup(sig syscall.Signal) {
	s.killMu.Lock()
	defer s.killMu.Unlock()
	if s.reaped || s.pgid <= 0 {
		return
	}
	// Negative PID targets the entire process group; also signal the leader directly as fallback.
	_ = syscall.Kill(-s.pgid, sig)
	_ = syscall.Kill(s.pgid, sig)
}

func (s *PanelSession) markReaped() {
	s.killMu.Lock()
	s.reaped = true
	s.killMu.Unlock()
}

// ensureGroupDead waits briefly for lingering children in -pgid after the leader exits on cancel,
// escalating to SIGKILL if any process in the group survives SIGTERM.
func (s *PanelSession) ensureGroupDead() {
	s.killMu.Lock()
	pgid := s.pgid
	reaped := s.reaped
	s.killMu.Unlock()
	if reaped || pgid <= 0 {
		return
	}
	// Check if any process still exists in the process group.
	if syscall.Kill(-pgid, 0) != nil {
		return
	}
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	deadline := time.Now().Add(gracefulKillTimeout)
	for time.Now().Before(deadline) {
		if syscall.Kill(-pgid, 0) != nil {
			return
		}
		select {
		case <-s.forceCh:
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			return
		case <-time.After(25 * time.Millisecond):
		}
	}
	if syscall.Kill(-pgid, 0) == nil {
		logging.Warn("killing surviving children in process group", "run_id", s.RunID, "pgid", pgid)
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
}

// RunDetached starts an external GUI/background command completely detached from the TUI's TTY.
// Stderr is routed to a short-lived temp file rather than a pipe so GUI apps never suffer SIGPIPE
// if my-manager exits while they are still running.
func RunDetached(spec domain.Command, vars ContextVars) error {
	expanded := strings.TrimSpace(ExpandCommand(spec.Run, vars))
	if expanded == "" {
		return errors.New("comando vazio")
	}

	workDir := resolveWorkDir(spec.WorkDir, vars)
	logging.Info("running detached command", "name", spec.Name, "cmd", expanded, "dir", workDir)

	cmd := exec.Command("sh", "-c", expanded)
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(), vars.EnvVars()...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err == nil {
		cmd.Stdin = devNull
		cmd.Stdout = devNull
	}

	errFile, tempErr := os.CreateTemp("", "my-manager-detached-*.err")
	var errFilePath string
	if tempErr == nil {
		errFilePath = errFile.Name()
		cmd.Stderr = errFile
	} else if devNull != nil {
		cmd.Stderr = devNull
	}

	if err := cmd.Start(); err != nil {
		if devNull != nil {
			_ = devNull.Close()
		}
		if errFile != nil {
			_ = errFile.Close()
			_ = os.Remove(errFilePath)
		}
		logging.Error("failed to start detached command", "name", spec.Name, "cmd", expanded, "dir", workDir, "err", err)
		return fmt.Errorf("falha ao iniciar comando %q: %w", spec.Name, err)
	}
	if devNull != nil {
		_ = devNull.Close()
	}
	if errFile != nil {
		_ = errFile.Close()
	}

	// Reap the launcher process asynchronously and log stderr on failure without keeping a pipe open.
	go func() {
		waitErr := cmd.Wait()
		var stderrText string
		if errFilePath != "" {
			if f, oerr := os.Open(errFilePath); oerr == nil {
				const maxStderr = 16 * 1024
				data, _ := io.ReadAll(io.LimitReader(f, maxStderr))
				_ = f.Close()
				stderrText = strings.TrimSpace(string(data))
			}
			_ = os.Remove(errFilePath)
		}
		if waitErr != nil {
			logging.Error("detached command exited with error", "name", spec.Name, "cmd", expanded, "dir", workDir, "err", waitErr, "stderr", stderrText)
		} else if stderrText != "" && logging.IsDebug() {
			logging.Debug("detached command stderr", "name", spec.Name, "cmd", expanded, "stderr", stderrText)
		}
	}()
	return nil
}

// OpenExternal opens a URL or local path using the configured opener (e.g. xdg-open / open).
func OpenExternal(target, opener string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return errors.New("destino vazio")
	}
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") && !strings.HasPrefix(target, "mailto:") {
		target = store.ExpandPath(target)
	}
	opener = strings.TrimSpace(opener)
	if opener == "" {
		if runtime.GOOS == "darwin" {
			opener = "open"
		} else {
			opener = "xdg-open"
		}
	}
	return RunDetached(domain.Command{
		Name: "Abrir " + target,
		Run:  opener + " {{url}}",
		Mode: domain.CommandModeDetached,
	}, ContextVars{URL: target})
}

// StartPanel executes a command asynchronously and streams combined stdout/stderr into Events.
// It uses a dedicated process group (+ Pdeathsig on Linux on a locked OS thread), escalates
// SIGTERM -> SIGKILL cleanly, prevents pipe deadlocks from grandchild processes, and never blocks
// shutdown on unread event channels.
func StartPanel(parent context.Context, runID string, spec domain.Command, vars ContextVars) (*PanelSession, error) {
	expanded := strings.TrimSpace(ExpandCommand(spec.Run, vars))
	if expanded == "" {
		return nil, errors.New("comando vazio")
	}
	workDir := resolveWorkDir(spec.WorkDir, vars)

	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("create output pipe: %w", err)
	}

	var closePipeOnce sync.Once
	closeReadPipe := func() {
		closePipeOnce.Do(func() {
			_ = pr.SetReadDeadline(time.Now())
			_ = pr.Close()
		})
	}

	ctx, cancel := context.WithCancel(parent)
	events := make(chan PanelEvent, 64)
	doneCh := make(chan struct{})
	forceCh := make(chan struct{})
	started := time.Now()

	sess := &PanelSession{
		RunID:     runID,
		Command:   expanded,
		WorkDir:   workDir,
		Events:    events,
		Cancel:    cancel,
		Started:   started,
		forceCh:   forceCh,
		doneCh:    doneCh,
		closePipe: closeReadPipe,
	}

	type startResult struct {
		pid int
		err error
	}
	startCh := make(chan startResult, 1)

	// Start and Wait on the same locked OS thread so Linux Pdeathsig is bound to the exact
	// OS thread lifecycle and never fires prematurely during Go goroutine migration.
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		cmd := exec.Command("sh", "-c", expanded)
		cmd.Dir = workDir
		cmd.Env = append(os.Environ(), vars.EnvVars()...)
		cmd.SysProcAttr = panelSysProcAttr()
		cmd.Stdout = pw
		cmd.Stderr = pw

		var devNull *os.File
		if dn, nerr := os.Open(os.DevNull); nerr == nil {
			devNull = dn
			cmd.Stdin = devNull
		}

		logging.Info("starting panel command", "run_id", runID, "name", spec.Name, "cmd", expanded, "dir", workDir)
		if serr := cmd.Start(); serr != nil {
			if devNull != nil {
				_ = devNull.Close()
			}
			_ = pw.Close()
			closeReadPipe()
			cancel()
			close(doneCh)
			close(events)
			logging.Error("failed to start panel command", "run_id", runID, "name", spec.Name, "cmd", expanded, "err", serr)
			startCh <- startResult{err: fmt.Errorf("falha ao iniciar %q: %w", expanded, serr)}
			return
		}
		if devNull != nil {
			_ = devNull.Close()
		}
		// Close parent's write end immediately so pr receives EOF once children finish.
		_ = pw.Close()

		sess.killMu.Lock()
		sess.pgid = cmd.Process.Pid
		sess.killMu.Unlock()
		startCh <- startResult{pid: cmd.Process.Pid}

		// Spawn pipe reader concurrently so cmd.Wait() is never blocked by grandchildren holding pw open.
		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			defer closeReadPipe()

			buf := make([]byte, 4096)
			for {
				n, rerr := pr.Read(buf)
				if n > 0 {
					chunk := strings.ReplaceAll(string(buf[:n]), "\r\n", "\n")
					chunk = strings.ReplaceAll(chunk, "\r", "\n")
					ev := PanelEvent{RunID: runID, Chunk: chunk}
					select {
					case events <- ev:
					case <-ctx.Done():
						// Drop unread chunks if caller already stopped draining after cancel/shutdown.
						select {
						case events <- ev:
						default:
						}
					}
				}
				if rerr != nil {
					if rerr != io.EOF && !errors.Is(rerr, os.ErrClosed) && ctx.Err() == nil {
						select {
						case events <- PanelEvent{
							RunID: runID,
							Chunk: fmt.Sprintf("\n[erro de leitura: %v]\n", rerr),
						}:
						default:
						}
					}
					break
				}
			}
		}()

		// Cancellation watcher escalates SIGTERM -> SIGKILL and forcibly closes pipe if grandchildren linger.
		procDone := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				sess.stopping.Store(true)
				sess.killGroup(syscall.SIGTERM)
				select {
				case <-procDone:
					return
				case <-forceCh:
					sess.killGroup(syscall.SIGKILL)
					closeReadPipe()
					return
				case <-time.After(gracefulKillTimeout):
					logging.Warn("escalating panel command to SIGKILL", "run_id", runID, "name", spec.Name, "pgid", sess.pgid)
					sess.killGroup(syscall.SIGKILL)
					select {
					case <-procDone:
					case <-time.After(pipeDrainTimeout):
						closeReadPipe()
					}
				}
			case <-procDone:
			}
		}()

		waitErr := cmd.Wait()
		close(procDone)

		// If cancellation was requested and the shell leader exited quickly while a grandchild in the
		// same process group ignored SIGTERM, ensure the remaining group members are terminated too.
		if ctx.Err() != nil || sess.stopping.Load() {
			sess.ensureGroupDead()
		}
		sess.markReaped()

		// Give pipe reader a short grace period to flush remaining output, then force-close
		// the read end so detached grandchildren inheriting stdout/stderr can never hang the UI.
		select {
		case <-readDone:
		case <-time.After(pipeDrainTimeout):
			logging.Warn("closing panel output pipe held open by background child", "run_id", runID, "name", spec.Name)
			closeReadPipe()
			<-readDone
		}

		exitCode := 0
		if waitErr != nil {
			var ee *exec.ExitError
			if errors.As(waitErr, &ee) {
				exitCode = ee.ExitCode()
			} else {
				exitCode = -1
			}
		}
		if ctx.Err() != nil && waitErr != nil {
			waitErr = context.Canceled
		}

		dur := time.Since(started)
		if waitErr != nil {
			logging.Warn("panel command finished with error", "run_id", runID, "name", spec.Name, "exit_code", exitCode, "duration", dur.Round(time.Millisecond), "err", waitErr)
		} else {
			logging.Info("panel command finished", "run_id", runID, "name", spec.Name, "exit_code", exitCode, "duration", dur.Round(time.Millisecond))
		}

		// Deliver Done event without blocking forever if the caller already exited.
		doneEv := PanelEvent{
			RunID:    runID,
			Done:     true,
			ExitCode: exitCode,
			Err:      waitErr,
			Duration: dur,
		}
		select {
		case events <- doneEv:
		case <-time.After(50 * time.Millisecond):
		}

		close(events)
		cancel()
		close(doneCh)
	}()

	res := <-startCh
	if res.err != nil {
		return nil, res.err
	}
	return sess, nil
}

func resolveWorkDir(specWorkDir string, vars ContextVars) string {
	candidate := strings.TrimSpace(specWorkDir)
	if candidate != "" {
		candidate = store.ExpandPath(ExpandPlain(candidate, vars))
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
	}
	if vars.Dir != "" {
		dir := store.ExpandPath(vars.Dir)
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	return ""
}
