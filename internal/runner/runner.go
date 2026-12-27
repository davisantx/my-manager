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
	"syscall"
	"time"

	"github.com/davisantx/my-manager/internal/domain"
	"github.com/davisantx/my-manager/internal/store"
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
	RunID    string
	Command  string
	WorkDir  string
	Events   <-chan PanelEvent
	Cancel   context.CancelFunc
	Started  time.Time
}

// RunDetached starts an external GUI/background command completely detached from the TUI's TTY.
func RunDetached(spec domain.Command, vars ContextVars) error {
	expanded := strings.TrimSpace(ExpandCommand(spec.Run, vars))
	if expanded == "" {
		return errors.New("comando vazio")
	}

	cmd := exec.Command("sh", "-c", expanded)
	cmd.Dir = resolveWorkDir(spec.WorkDir, vars)
	cmd.Env = append(os.Environ(), vars.EnvVars()...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err == nil {
		cmd.Stdin = devNull
		cmd.Stdout = devNull
		cmd.Stderr = devNull
	}

	if err := cmd.Start(); err != nil {
		if devNull != nil {
			_ = devNull.Close()
		}
		return fmt.Errorf("falha ao iniciar comando %q: %w", spec.Name, err)
	}
	if devNull != nil {
		_ = devNull.Close()
	}

	// Reap the detached process asynchronously to avoid zombies.
	go func() {
		_ = cmd.Wait()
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
func StartPanel(parent context.Context, runID string, spec domain.Command, vars ContextVars) (*PanelSession, error) {
	expanded := strings.TrimSpace(ExpandCommand(spec.Run, vars))
	if expanded == "" {
		return nil, errors.New("comando vazio")
	}
	workDir := resolveWorkDir(spec.WorkDir, vars)

	ctx, cancel := context.WithCancel(parent)
	cmd := exec.Command("sh", "-c", expanded)
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(), vars.EnvVars()...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	pr, pw, err := os.Pipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("create output pipe: %w", err)
	}
	cmd.Stdout = pw
	cmd.Stderr = pw

	if devNull, nerr := os.Open(os.DevNull); nerr == nil {
		cmd.Stdin = devNull
		defer devNull.Close()
	}

	started := time.Now()
	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		cancel()
		return nil, fmt.Errorf("falha ao iniciar %q: %w", expanded, err)
	}
	// Close parent's write end so pr receives EOF once command (and children) exit.
	_ = pw.Close()

	events := make(chan PanelEvent, 64)

	// Cancellation watcher kills the entire process group cleanly.
	doneWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			if cmd.Process != nil {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
				select {
				case <-doneWatch:
				case <-time.After(400 * time.Millisecond):
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				}
			}
		case <-doneWatch:
		}
	}()

	go func() {
		defer close(events)
		defer close(doneWatch)
		defer pr.Close()
		defer cancel()

		buf := make([]byte, 4096)
		for {
			n, rerr := pr.Read(buf)
			if n > 0 {
				chunk := strings.ReplaceAll(string(buf[:n]), "\r\n", "\n")
				events <- PanelEvent{
					RunID: runID,
					Chunk: chunk,
				}
			}
			if rerr != nil {
				if rerr != io.EOF {
					events <- PanelEvent{
						RunID: runID,
						Chunk: fmt.Sprintf("\n[erro de leitura: %v]\n", rerr),
					}
				}
				break
			}
		}

		waitErr := cmd.Wait()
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

		events <- PanelEvent{
			RunID:    runID,
			Done:     true,
			ExitCode: exitCode,
			Err:      waitErr,
			Duration: time.Since(started),
		}
	}()

	return &PanelSession{
		RunID:   runID,
		Command: expanded,
		WorkDir: workDir,
		Events:  events,
		Cancel:  cancel,
		Started: started,
	}, nil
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
