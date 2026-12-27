package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitWritesAndRotatesLogFile(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "logs.txt")

	gotPath, err := Init(path, false)
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	if gotPath != path || Path() != path {
		t.Fatalf("unexpected log path: got=%q Path()=%q", gotPath, Path())
	}

	Info("app started", "version", "0.1.0")
	Error("something failed", "err", "boom")
	Debug("hidden debug message")
	Close()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	txt := string(raw)
	if !strings.Contains(txt, "app started") || !strings.Contains(txt, "something failed") {
		t.Fatalf("missing expected log lines: %s", txt)
	}
	if strings.Contains(txt, "hidden debug message") {
		t.Fatalf("debug line should not be logged when debug=false")
	}

	// Simulate oversized file to verify rotation on next Init.
	big := make([]byte, MaxLogBytes+16)
	for i := range big {
		big[i] = 'a'
	}
	if err := os.WriteFile(path, big, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(path, true); err != nil {
		t.Fatalf("Init after oversize failed: %v", err)
	}
	Debug("visible debug line")
	Close()

	if _, err := os.Stat(path + ".old"); err != nil {
		t.Fatalf("expected rotated log file %s.old: %v", path, err)
	}
	newRaw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(newRaw), "visible debug line") {
		t.Fatalf("expected debug line after rotation, got: %s", string(newRaw))
	}
}
