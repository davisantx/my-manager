package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
)

const (
	EnvLogPath  = "MY_MANAGER_LOG"
	LogFileName = "logs.txt"
	MaxLogBytes = 2 * 1024 * 1024 // 2 MiB before rotating to logs.txt.old
)

var (
	mu          sync.RWMutex
	logger      = slog.New(slog.NewTextHandler(io.Discard, nil))
	logFile     *os.File
	logPath     string
	debugActive bool
)

// DefaultLogPath resolves the log file location (~/.config/my-manager/logs.txt by default).
func DefaultLogPath(configPath string) string {
	if env := strings.TrimSpace(os.Getenv(EnvLogPath)); env != "" {
		return expandHome(env)
	}
	if strings.TrimSpace(configPath) != "" {
		return filepath.Join(filepath.Dir(expandHome(configPath)), LogFileName)
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		if home, herr := os.UserHomeDir(); herr == nil {
			cfgDir = filepath.Join(home, ".config")
		} else {
			return LogFileName
		}
	}
	return filepath.Join(cfgDir, "my-manager", LogFileName)
}

// Init opens (and rotates if needed) the log file and configures the global slog logger.
func Init(path string, debug bool) (string, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultLogPath("")
	} else {
		path = expandHome(path)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return path, fmt.Errorf("create log directory %s: %w", dir, err)
	}

	// Rotate logs.txt -> logs.txt.old if file exceeds MaxLogBytes.
	if info, err := os.Stat(path); err == nil && info.Size() >= MaxLogBytes {
		_ = os.Rename(path, path+".old")
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return path, fmt.Errorf("open log file %s: %w", path, err)
	}

	lvl := slog.LevelInfo
	if debug {
		lvl = slog.LevelDebug
	}
	handler := slog.NewTextHandler(f, &slog.HandlerOptions{Level: lvl})

	mu.Lock()
	if logFile != nil {
		_ = logFile.Close()
	}
	logFile = f
	logPath = path
	debugActive = debug
	logger = slog.New(handler)
	mu.Unlock()

	return path, nil
}

// Close flushes and closes the active log file, resetting the logger to discard.
func Close() {
	mu.Lock()
	defer mu.Unlock()
	if logFile != nil {
		_ = logFile.Sync()
		_ = logFile.Close()
		logFile = nil
	}
	logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	debugActive = false
}

// Path returns the active log file path (or default path if not explicitly initialized).
func Path() string {
	mu.RLock()
	p := logPath
	mu.RUnlock()
	if p != "" {
		return p
	}
	return DefaultLogPath("")
}

// IsDebug reports whether debug logging is enabled.
func IsDebug() bool {
	mu.RLock()
	defer mu.RUnlock()
	return debugActive
}

func Debug(msg string, args ...any) {
	mu.RLock()
	l := logger
	mu.RUnlock()
	l.Debug(msg, args...)
}

func Info(msg string, args ...any) {
	mu.RLock()
	l := logger
	mu.RUnlock()
	l.Info(msg, args...)
}

func Warn(msg string, args ...any) {
	mu.RLock()
	l := logger
	mu.RUnlock()
	l.Warn(msg, args...)
}

func Error(msg string, args ...any) {
	mu.RLock()
	l := logger
	mu.RUnlock()
	l.Error(msg, args...)
}

// LogPanic records an unexpected panic and its stack trace before crashing.
func LogPanic(recovered any) {
	Error("unhandled panic", "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
}

func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Clean(filepath.Join(home, p[2:]))
		}
	}
	return filepath.Clean(p)
}
