package notes

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/davisantx/my-manager/internal/domain"
	"github.com/davisantx/my-manager/internal/store"
)

func TestParseFrontmatterWikilinksAndIgnoresCodeBlocks(t *testing.T) {
	content := `---
title: Arquitetura TUI
tags: [go, bubbletea]
project: my-manager
links:
  - label: Charm v2
    url: https://charm.land
  - https://go.dev
---

# Ignorado pelo frontmatter

Veja [[Grafo Braille|Canvas 2D]] e [[Notas#Parser]].
Link relativo: [Ideias](./ideias.md#topo) e externo [Go](https://go.dev).
Tag inline: #arquitetura e ignorar ` + "`[[nao-e-link]]`" + `.

` + "```markdown" + `
[[tambem-ignorado]]
[ignorado](./fake.md)
#tag-ignorada
` + "```" + `

Embed imagem ignorado: ![[diagrama.png]]
`

	n := Parse("/tmp/notes/arch.md", "arch.md", "notes", "/tmp/notes", content, time.Now())
	if !n.HasFrontmatter {
		t.Fatalf("expected HasFrontmatter=true")
	}
	if n.Title != "Arquitetura TUI" {
		t.Fatalf("unexpected title: %q", n.Title)
	}
	if len(n.Wikilinks) != 2 {
		t.Fatalf("expected 2 wikilinks, got %+v", n.Wikilinks)
	}
	if n.Wikilinks[0].Target != "Grafo Braille" || n.Wikilinks[0].Alias != "Canvas 2D" {
		t.Fatalf("unexpected first wikilink: %+v", n.Wikilinks[0])
	}
	if n.Wikilinks[1].Target != "Notas" || n.Wikilinks[1].Heading != "Parser" {
		t.Fatalf("unexpected second wikilink: %+v", n.Wikilinks[1])
	}
	if len(n.MarkdownLinks) != 1 || n.MarkdownLinks[0] != "./ideias.md" {
		t.Fatalf("unexpected markdown links: %+v", n.MarkdownLinks)
	}
	if len(n.Links) != 2 {
		t.Fatalf("expected 2 metadata links, got %+v", n.Links)
	}
	// Tags should include frontmatter + inline #arquitetura, but not #tag-ignorada.
	tagSet := map[string]bool{}
	for _, tg := range n.Tags {
		tagSet[tg] = true
	}
	if !tagSet["go"] || !tagSet["bubbletea"] || !tagSet["arquitetura"] || tagSet["tag-ignorada"] {
		t.Fatalf("unexpected tags: %v", n.Tags)
	}
}

func TestScanWorkspaceAndCreateSaveNote(t *testing.T) {
	tmp := t.TempDir()
	notesDir := filepath.Join(tmp, "notes")
	projDir := filepath.Join(tmp, "code", "app")
	if err := os.MkdirAll(filepath.Join(notesDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	createdPath, err := CreateNote(notesDir, "index", "Índice Geral")
	if err != nil {
		t.Fatalf("CreateNote failed: %v", err)
	}
	if err := SaveNote(createdPath, "# Índice Geral\n\nConecta com [[sub/detalhes]].\n"); err != nil {
		t.Fatalf("SaveNote failed: %v", err)
	}
	if _, err := CreateNote(filepath.Join(notesDir, "sub"), "detalhes.md", "Detalhes"); err != nil {
		t.Fatalf("CreateNote nested failed: %v", err)
	}
	projNote, err := CreateNote(projDir, "DESIGN.md", "Design do App")
	if err != nil {
		t.Fatalf("CreateNote in project failed: %v", err)
	}

	cfg := domain.WorkspaceConfig{
		Projects: []domain.Project{
			{ID: "app", Name: "App", Path: projDir, NotePaths: []string{projNote}},
		},
		NoteSources: []domain.NoteSource{
			{Name: "Minhas Notas", Path: notesDir, Recursive: true},
		},
		NoteMeta: map[string]domain.NoteMeta{
			store.CanonicalPath(createdPath): {
				ProjectIDs: []string{"app"},
				Links:      []domain.Link{{Label: "Docs", URL: "https://example.com"}},
			},
		},
	}

	scanned, tree, err := ScanWorkspace(cfg)
	if err != nil {
		t.Fatalf("ScanWorkspace failed: %v", err)
	}
	if len(scanned) != 3 {
		t.Fatalf("expected 3 scanned notes, got %d", len(scanned))
	}
	if len(tree) == 0 {
		t.Fatalf("expected non-empty tree")
	}

	// Verify metadata merge and containment project linkage.
	var foundIndex, foundProjNote bool
	for _, n := range scanned {
		if n.Path == store.CanonicalPath(createdPath) {
			foundIndex = true
			if len(n.Links) != 1 || len(n.ProjectIDs) != 1 || n.ProjectIDs[0] != "app" {
				t.Fatalf("expected merged meta on index note, got links=%v projects=%v", n.Links, n.ProjectIDs)
			}
		}
		if n.Path == store.CanonicalPath(projNote) {
			foundProjNote = true
			if len(n.ProjectIDs) != 1 || n.ProjectIDs[0] != "app" {
				t.Fatalf("expected project linkage on project note, got %v", n.ProjectIDs)
			}
		}
	}
	if !foundIndex || !foundProjNote {
		t.Fatalf("missing expected notes in scan result")
	}
}

func TestCreateNoteBlocksPathTraversal(t *testing.T) {
	tmp := t.TempDir()
	notesDir := filepath.Join(tmp, "vault", "notes")
	if err := os.MkdirAll(notesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	badNames := []string{
		"../../escaped.md",
		"sub/../../escaped.md",
		"../sibling.md",
		"/tmp/abs-escaped.md",
		"~/home-escaped.md",
	}
	for _, bad := range badNames {
		if p, err := CreateNote(notesDir, bad, "Bad"); err == nil {
			t.Fatalf("expected error for traversal filename %q, but created %q", bad, p)
		}
	}
	if _, err := os.Stat(filepath.Join(tmp, "escaped.md")); err == nil {
		t.Fatalf("escaped file must not exist outside notesDir")
	}

	// Legitimate nested subdirectory inside notesDir must still work.
	okPath, err := CreateNote(notesDir, "sub/valid.md", "Valid")
	if err != nil {
		t.Fatalf("expected nested relative note to succeed, got error: %v", err)
	}
	if _, err := os.Stat(okPath); err != nil {
		t.Fatalf("expected created nested note to exist: %v", err)
	}
}
