package projects

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/davisantx/my-manager/internal/domain"
	"github.com/davisantx/my-manager/internal/store"
)

// FileEntry represents a directory or file inside a project's local filesystem.
type FileEntry struct {
	Name  string
	Path  string
	IsDir bool
	Size  int64
}

var defaultHiddenNames = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	"target":       true,
	".venv":        true,
	"__pycache__":  true,
}

// InspectProject gathers lightweight filesystem, stack, and git status metadata for a project.
func InspectProject(p domain.Project) domain.ProjectRuntime {
	expanded := store.CanonicalPath(p.Path)
	rt := domain.ProjectRuntime{
		ProjectID:    p.ID,
		ExpandedPath: expanded,
	}
	info, err := os.Stat(expanded)
	if err != nil || !info.IsDir() {
		rt.Exists = false
		return rt
	}
	rt.Exists = true
	rt.Stack = detectStack(expanded)
	rt.GitBranch, rt.GitDirty = detectGit(expanded)
	return rt
}

func detectStack(dir string) []string {
	checks := []struct {
		file  string
		label string
	}{
		{"go.mod", "Go"},
		{"package.json", "Node"},
		{"Cargo.toml", "Rust"},
		{"pyproject.toml", "Python"},
		{"requirements.txt", "Python"},
		{"pom.xml", "Java"},
		{"build.gradle", "Gradle"},
		{"CMakeLists.txt", "C/C++"},
		{"Makefile", "Make"},
		{"Dockerfile", "Docker"},
		{"flake.nix", "Nix"},
	}
	var stack []string
	seen := map[string]bool{}
	for _, c := range checks {
		if _, err := os.Stat(filepath.Join(dir, c.file)); err == nil {
			if !seen[c.label] {
				stack = append(stack, c.label)
				seen[c.label] = true
			}
		}
	}
	return stack
}

func detectGit(dir string) (branch string, dirty bool) {
	if !hasGitRepo(dir) {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()

	branchOut, err := runGit(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err == nil {
		branch = strings.TrimSpace(string(branchOut))
	}
	statusOut, err := runGit(ctx, dir, "status", "--porcelain")
	if err == nil && len(bytes.TrimSpace(statusOut)) > 0 {
		dirty = true
	}
	return branch, dirty
}

func runGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	fullArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 200 * time.Millisecond
	return cmd.Output()
}

func hasGitRepo(dir string) bool {
	cur := dir
	for i := 0; i < 4; i++ {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return false
}

// ListDir returns sorted directory entries (directories first, then files).
func ListDir(dir string, showHidden bool) ([]FileEntry, error) {
	dir = store.CanonicalPath(dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	result := make([]FileEntry, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if !showHidden {
			if strings.HasPrefix(name, ".") || defaultHiddenNames[name] {
				continue
			}
		}
		var size int64
		if info, err := e.Info(); err == nil {
			size = info.Size()
		}
		result = append(result, FileEntry{
			Name:  name,
			Path:  filepath.Join(dir, name),
			IsDir: e.IsDir(),
			Size:  size,
		})
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].IsDir != result[j].IsDir {
			return result[i].IsDir
		}
		return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name)
	})
	return result, nil
}

// ReadFilePreview safely reads up to maxBytes of a file, flagging binary content.
func ReadFilePreview(path string, maxBytes int) (content string, isBinary bool, truncated bool, err error) {
	if maxBytes <= 0 {
		maxBytes = 64 * 1024
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false, false, err
	}
	defer f.Close()

	buf := make([]byte, maxBytes+1)
	n, readErr := io.ReadFull(f, buf)
	if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		return "", false, false, readErr
	}
	if n > maxBytes {
		truncated = true
		n = maxBytes
	}
	data := buf[:n]

	if looksBinary(data) {
		return "", true, truncated, nil
	}
	return string(data), false, truncated, nil
}

func looksBinary(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) != -1 {
		return true
	}
	if !utf8.Valid(sample) {
		// Allow slight invalid trailing UTF-8 sequence when sample was cut at 8192 bytes.
		if len(sample) > 4 && !utf8.Valid(sample[:len(sample)-4]) {
			return true
		}
	}
	return false
}

// FindReadme locates a README file in the root of dir (case-insensitive preference for README.md).
func FindReadme(dir string) string {
	dir = store.CanonicalPath(dir)
	if dir == "" {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	priorities := []string{"readme.md", "readme.markdown", "readme.txt", "readme"}
	for _, want := range priorities {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if strings.ToLower(e.Name()) == want {
				return filepath.Join(dir, e.Name())
			}
		}
	}
	return ""
}

// FormatSize renders a human-friendly compact byte size string.
func FormatSize(bytes int64) string {
	switch {
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(bytes)/(1<<20))
	case bytes >= 1<<10:
		return fmt.Sprintf("%.1fK", float64(bytes)/(1<<10))
	default:
		return fmt.Sprintf("%dB", bytes)
	}
}
