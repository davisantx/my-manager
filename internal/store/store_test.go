package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/davisantx/my-manager/internal/domain"
)

func TestLoadCreatesDefaultAndRoundTrips(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "workspace.yaml")

	s, created, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !created {
		t.Fatalf("expected created=true on first load")
	}
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("expected config file to exist: %v", err)
	}
	if len(s.Config.GlobalCommands) == 0 {
		t.Fatalf("expected default global commands")
	}
	var hasVSCode, hasTree bool
	for _, c := range s.Config.GlobalCommands {
		if c.ID == "open-vscode" {
			hasVSCode = true
		}
		if c.ID == "project-tree" {
			hasTree = true
		}
	}
	if !hasVSCode || !hasTree {
		t.Fatalf("expected default global commands open-vscode (%v) and project-tree (%v)", hasVSCode, hasTree)
	}

	proj, err := s.AddProject(domain.Project{
		Name:        "My Manager",
		Path:        tmp,
		Description: "TUI em Go",
		Tags:        []string{"go", "tui", "go"},
	})
	if err != nil {
		t.Fatalf("AddProject failed: %v", err)
	}
	if proj.ID != "my-manager" {
		t.Fatalf("unexpected project ID: %q", proj.ID)
	}
	if len(proj.Tags) != 2 {
		t.Fatalf("expected deduplicated tags, got %v", proj.Tags)
	}

	if err := s.AddProjectLink(proj.ID, domain.Link{Label: "Repo", URL: "https://example.com/repo"}); err != nil {
		t.Fatalf("AddProjectLink failed: %v", err)
	}
	if err := s.AddProjectCommand(proj.ID, domain.Command{
		Name: "Testes",
		Run:  "go test ./...",
		Mode: domain.CommandModePanel,
	}); err != nil {
		t.Fatalf("AddProjectCommand failed: %v", err)
	}

	noteA := filepath.Join(tmp, "notes", "a.md")
	noteB := filepath.Join(tmp, "notes", "b.md")
	if err := s.AddNoteSource(domain.NoteSource{Path: filepath.Join(tmp, "notes"), Recursive: true}); err != nil {
		t.Fatalf("AddNoteSource failed: %v", err)
	}
	if err := s.AddNoteLink(noteA, domain.Link{Label: "Spec", URL: "https://example.com/spec"}); err != nil {
		t.Fatalf("AddNoteLink failed: %v", err)
	}
	if err := s.LinkNoteToProject(noteA, proj.ID); err != nil {
		t.Fatalf("LinkNoteToProject failed: %v", err)
	}
	if err := s.LinkNotes(noteA, noteB); err != nil {
		t.Fatalf("LinkNotes failed: %v", err)
	}

	// Reload from disk and verify persistence.
	reloaded, created2, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if created2 {
		t.Fatalf("expected created=false on reload")
	}
	p, idx := reloaded.FindProject("my-manager")
	if idx == -1 || p == nil {
		t.Fatalf("project not found after reload")
	}
	if len(p.Links) != 1 || p.Links[0].Label != "Repo" {
		t.Fatalf("project links mismatch: %+v", p.Links)
	}
	if len(p.Commands) != 1 || p.Commands[0].Run != "go test ./..." {
		t.Fatalf("project commands mismatch: %+v", p.Commands)
	}
	meta := reloaded.GetNoteMeta(noteA)
	if len(meta.Links) != 1 || len(meta.ProjectIDs) != 1 || len(meta.Related) != 1 {
		t.Fatalf("unexpected reloaded note meta: %+v", meta)
	}
}

func TestUniqueProjectIDAndRemoveCleansMeta(t *testing.T) {
	tmp := t.TempDir()
	s, _, err := Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	p1, err := s.AddProject(domain.Project{Name: "App", Path: tmp})
	if err != nil {
		t.Fatalf("AddProject 1 failed: %v", err)
	}
	p2, err := s.AddProject(domain.Project{Name: "App", Path: tmp})
	if err != nil {
		t.Fatalf("AddProject 2 failed: %v", err)
	}
	if p1.ID == p2.ID {
		t.Fatalf("expected unique IDs, got both %q", p1.ID)
	}

	note := filepath.Join(tmp, "idea.md")
	if err := s.LinkNoteToProject(note, p1.ID); err != nil {
		t.Fatalf("LinkNoteToProject failed: %v", err)
	}
	if err := s.RemoveProject(p1.ID); err != nil {
		t.Fatalf("RemoveProject failed: %v", err)
	}
	meta := s.GetNoteMeta(note)
	if len(meta.ProjectIDs) != 0 {
		t.Fatalf("expected project ID removed from note meta, got %v", meta.ProjectIDs)
	}
}

func TestAutoNameFromDirectoryWhenEmpty(t *testing.T) {
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "meu-projeto-go")
	notesDir := filepath.Join(tmp, "minhas-notas")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(notesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	s, _, err := Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	p, err := s.AddProject(domain.Project{Path: projDir + "/"})
	if err != nil {
		t.Fatalf("AddProject failed: %v", err)
	}
	if p.Name != "meu-projeto-go" {
		t.Fatalf("expected auto project name %q, got %q", "meu-projeto-go", p.Name)
	}

	// Updating project with empty name should re-derive from updated path.
	renamedDir := filepath.Join(tmp, "novo-nome")
	if err := s.UpdateProject(domain.Project{ID: p.ID, Path: renamedDir, Name: ""}); err != nil {
		t.Fatalf("UpdateProject failed: %v", err)
	}
	updated, _ := s.FindProject(p.ID)
	if updated.Name != "novo-nome" {
		t.Fatalf("expected re-derived name %q, got %q", "novo-nome", updated.Name)
	}

	if err := s.AddNoteSource(domain.NoteSource{Path: notesDir + "/", Recursive: true}); err != nil {
		t.Fatalf("AddNoteSource failed: %v", err)
	}
	if len(s.Config.NoteSources) != 1 || s.Config.NoteSources[0].Name != "minhas-notas" {
		t.Fatalf("expected auto note source name %q, got %+v", "minhas-notas", s.Config.NoteSources)
	}
}

func TestNormalizeConfigDeduplicatesManualDuplicateIDs(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "workspace.yaml")
	rawYAML := `version: 1
projects:
  - name: Meu App
    path: /tmp/app-1
  - name: Meu App
    path: /tmp/app-2
  - id: custom
    name: Outro
    path: /tmp/app-3
  - id: custom
    name: Outro 2
    path: /tmp/app-4
global_commands:
  - id: build
    name: Build 1
    run: echo 1
  - id: build
    name: Build 2
    run: echo 2
`
	if err := os.WriteFile(cfgPath, []byte(rawYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	s, _, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	seenProj := map[string]bool{}
	for _, p := range s.Config.Projects {
		if seenProj[p.ID] {
			t.Fatalf("duplicate project ID %q after normalizeConfig: %+v", p.ID, s.Config.Projects)
		}
		seenProj[p.ID] = true
		if found, idx := s.FindProject(p.ID); idx == -1 || found.Path != p.Path {
			t.Fatalf("FindProject(%q) returned wrong project: %+v", p.ID, found)
		}
	}
	if s.Config.GlobalCommands[0].ID == s.Config.GlobalCommands[1].ID {
		t.Fatalf("expected unique global command IDs, got %+v", s.Config.GlobalCommands)
	}
}
