package projects

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/davisantx/my-manager/internal/domain"
)

func TestInspectProjectListDirAndPreview(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".env"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "bin.dat"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmp, "cmd"), 0o755); err != nil {
		t.Fatal(err)
	}

	rt := InspectProject(domain.Project{ID: "demo", Name: "Demo", Path: tmp})
	if !rt.Exists {
		t.Fatalf("expected Exists=true")
	}
	if len(rt.Stack) != 1 || rt.Stack[0] != "Go" {
		t.Fatalf("expected stack [Go], got %v", rt.Stack)
	}

	entries, err := ListDir(tmp, false)
	if err != nil {
		t.Fatalf("ListDir failed: %v", err)
	}
	if len(entries) != 4 || !entries[0].IsDir || entries[0].Name != "cmd" {
		t.Fatalf("expected directory first and hidden filtered, got %+v", entries)
	}

	withHidden, err := ListDir(tmp, true)
	if err != nil {
		t.Fatalf("ListDir(showHidden=true) failed: %v", err)
	}
	if len(withHidden) != 5 {
		t.Fatalf("expected 5 entries with hidden, got %d", len(withHidden))
	}

	txt, isBin, trunc, err := ReadFilePreview(filepath.Join(tmp, "README.md"), 1024)
	if err != nil || isBin || trunc || txt != "# Demo\n" {
		t.Fatalf("unexpected text preview: txt=%q bin=%v trunc=%v err=%v", txt, isBin, trunc, err)
	}

	_, isBin2, _, err := ReadFilePreview(filepath.Join(tmp, "bin.dat"), 1024)
	if err != nil || !isBin2 {
		t.Fatalf("expected binary file detection, bin=%v err=%v", isBin2, err)
	}

	readmePath := FindReadme(tmp)
	if readmePath != filepath.Join(tmp, "README.md") {
		t.Fatalf("expected README.md path, got %q", readmePath)
	}
}
