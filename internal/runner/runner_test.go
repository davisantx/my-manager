package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
