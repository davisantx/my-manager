package runner

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/davisantx/my-manager/internal/domain"
	"github.com/davisantx/my-manager/internal/logging"
)

func TestExpandCommandQuotesSpaces(t *testing.T) {
	got := ExpandCommand("zed {{path}} && echo {{name}}", ContextVars{
		Path: "/home/user/meus projetos/app",
		Name: "App 'Teste'",
	})
	want := "zed '/home/user/meus projetos/app' && echo 'App '\\''Teste'\\'''"
	if got != want {
		t.Fatalf("ExpandCommand mismatch:\ngot:  %s\nwant: %s", got, want)
	}
}

func TestStartPanelStreamsOutputAndExitCode(t *testing.T) {
	tmp := t.TempDir()
	sess, err := StartPanel(context.Background(), "run-1", domain.Command{
		Name: "Echo",
		Run:  "echo hello && echo errline >&2",
		Mode: domain.CommandModePanel,
	}, ContextVars{Dir: tmp, Path: tmp})
	if err != nil {
		t.Fatalf("StartPanel failed: %v", err)
	}

	var out strings.Builder
	var done PanelEvent
	for ev := range sess.Events {
		if ev.Chunk != "" {
			out.WriteString(ev.Chunk)
		}
		if ev.Done {
			done = ev
		}
	}
	if !done.Done || done.ExitCode != 0 {
		t.Fatalf("expected clean exit 0, got %+v", done)
	}
	if !strings.Contains(out.String(), "hello") || !strings.Contains(out.String(), "errline") {
		t.Fatalf("unexpected streamed output: %q", out.String())
	}
}

func TestStartPanelCancelStopsProcessGroup(t *testing.T) {
	sess, err := StartPanel(context.Background(), "run-cancel", domain.Command{
		Name: "Sleep",
		Run:  "sleep 10",
		Mode: domain.CommandModePanel,
	}, ContextVars{Dir: t.TempDir()})
	if err != nil {
		t.Fatalf("StartPanel failed: %v", err)
	}

	go func() {
		time.Sleep(100 * time.Millisecond)
		sess.Cancel()
	}()

	start := time.Now()
	var done PanelEvent
	for ev := range sess.Events {
		if ev.Done {
			done = ev
		}
	}
	if !done.Done {
		t.Fatalf("expected done event after cancel")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("cancellation took too long: %v", time.Since(start))
	}
}

func TestRunDetachedLogsFailureStderr(t *testing.T) {
	tmp := t.TempDir()
	logPath := filepath.Join(tmp, "logs.txt")
	if _, err := logging.Init(logPath, false); err != nil {
		t.Fatal(err)
	}
	defer logging.Close()

	err := RunDetached(domain.Command{
		Name: "Fail Cmd",
		Run:  "echo boom-err >&2; exit 2",
		Mode: domain.CommandModeDetached,
	}, ContextVars{Dir: tmp})
	if err != nil {
		t.Fatalf("RunDetached start failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		raw, _ := os.ReadFile(logPath)
		if strings.Contains(string(raw), "boom-err") {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	raw, _ := os.ReadFile(logPath)
	t.Fatalf("expected detached failure stderr in logs.txt, got:\n%s", string(raw))
}

func TestStartPanelKillsSigtermIgnoringProcessAndChildren(t *testing.T) {
	tmp := t.TempDir()
	pidFile := filepath.Join(tmp, "child.pid")

	// Parent traps SIGTERM and spawns a child that also traps SIGTERM.
	script := "trap '' TERM; (trap '' TERM; sleep 30) & echo $! > " + pidFile + "; wait"
	sess, err := StartPanel(context.Background(), "run-stubborn", domain.Command{
		Name: "Stubborn",
		Run:  script,
		Mode: domain.CommandModePanel,
	}, ContextVars{Dir: tmp})
	if err != nil {
		t.Fatalf("StartPanel failed: %v", err)
	}

	// Wait until child PID is written.
	var childPID int
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if b, rerr := os.ReadFile(pidFile); rerr == nil {
			if p, perr := strconv.Atoi(strings.TrimSpace(string(b))); perr == nil && p > 0 {
				childPID = p
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if childPID == 0 {
		sess.ForceKill()
		t.Fatalf("child pid was never written")
	}

	start := time.Now()
	sess.Stop()
	if !sess.Wait(2 * time.Second) {
		t.Fatalf("stubborn SIGTERM-ignoring process failed to terminate within 2s")
	}
	if time.Since(start) > 1500*time.Millisecond {
		t.Fatalf("escalation to SIGKILL took too long: %v", time.Since(start))
	}

	// Verify grandchild is NOT left behind as an orphan.
	time.Sleep(40 * time.Millisecond)
	if err := syscall.Kill(childPID, 0); err == nil {
		_ = syscall.Kill(childPID, syscall.SIGKILL)
		t.Fatalf("grandchild PID %d survived as an orphan process!", childPID)
	}
}

func TestStartPanelForceKillImmediate(t *testing.T) {
	sess, err := StartPanel(context.Background(), "run-force", domain.Command{
		Name: "ForceKillTest",
		Run:  "trap '' TERM; sleep 30",
		Mode: domain.CommandModePanel,
	}, ContextVars{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	time.Sleep(60 * time.Millisecond)
	start := time.Now()
	sess.Stop()
	sess.ForceKill()
	if !sess.Wait(1 * time.Second) {
		t.Fatalf("ForceKill did not terminate process")
	}
	if time.Since(start) > 350*time.Millisecond {
		t.Fatalf("ForceKill should bypass graceful timeout, took %v", time.Since(start))
	}
}

func TestStartPanelDoesNotHangWhenBackgroundChildHoldsPipeOpen(t *testing.T) {
	start := time.Now()
	// Spawns a detached background sleeper inheriting stdout/stderr while shell exits immediately.
	sess, err := StartPanel(context.Background(), "run-pipe-leak", domain.Command{
		Name: "PipeLeak",
		Run:  "echo done; (setsid sleep 3 >/dev/null 2>&1 || sleep 3) &",
		Mode: domain.CommandModePanel,
	}, ContextVars{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	for range sess.Events {
	}
	if !sess.Wait(1 * time.Second) {
		t.Fatalf("session hung waiting for background child holding pipe open")
	}
	if time.Since(start) > 1200*time.Millisecond {
		t.Fatalf("session waited for background child instead of closing pipe after drain timeout: %v", time.Since(start))
	}
}

func TestStartPanelNoDeadlockWhenEventsUnread(t *testing.T) {
	before := runtime.NumGoroutine()

	// Emits far more than the 64-event channel buffer without anyone reading sess.Events.
	sess, err := StartPanel(context.Background(), "run-noisy", domain.Command{
		Name: "Noisy",
		Run:  "i=0; while [ $i -lt 400 ]; do echo noisy-line-$i; i=$((i+1)); done; sleep 10",
		Mode: domain.CommandModePanel,
	}, ContextVars{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	time.Sleep(80 * time.Millisecond)
	sess.Stop()
	if !sess.Wait(2 * time.Second) {
		sess.ForceKill()
		t.Fatalf("StartPanel deadlocked when Events channel was unread")
	}

	// Verify helper goroutines exited without leaking.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutine leak detected after Stop+Wait: before=%d after=%d", before, after)
	}
}
