package graph

import (
	"math"
	"strings"
	"testing"

	"github.com/davisantx/my-manager/internal/domain"
)

func TestGraphBuildRelationsCyclesLayoutAndBraille(t *testing.T) {
	projs := []domain.Project{
		{ID: "my-manager", Name: "my-manager", Path: "/tmp/my-manager"},
	}
	notes := []domain.Note{
		{
			ID:         "/tmp/notes/a.md",
			Path:       "/tmp/notes/a.md",
			RelPath:    "a.md",
			Title:      "Nota A",
			Wikilinks:  []domain.WikiLink{{Target: "Nota B"}},
			ProjectIDs: []string{"my-manager"},
		},
		{
			ID:            "/tmp/notes/b.md",
			Path:          "/tmp/notes/b.md",
			RelPath:       "b.md",
			Title:         "Nota B",
			MarkdownLinks: []string{"./c.md"},
		},
		{
			ID:        "/tmp/notes/c.md",
			Path:      "/tmp/notes/c.md",
			RelPath:   "c.md",
			Title:     "Nota C",
			Wikilinks: []domain.WikiLink{{Target: "a"}}, // creates cycle A -> B -> C -> A
		},
	}

	g := Build(projs, notes)
	if len(g.Nodes()) != 4 {
		t.Fatalf("expected 4 nodes, got %d", len(g.Nodes()))
	}
	if len(g.Edges()) != 4 {
		t.Fatalf("expected 4 edges (3 note links + 1 project link), got %d", len(g.Edges()))
	}

	aID := NoteNodeID("/tmp/notes/a.md")
	bID := NoteNodeID("/tmp/notes/b.md")
	if len(g.Incoming(bID)) != 1 {
		t.Fatalf("expected 1 backlink on B, got %d", len(g.Incoming(bID)))
	}
	if len(g.ProjectNotes("my-manager")) != 1 {
		t.Fatalf("expected 1 note linked to project, got %d", len(g.ProjectNotes("my-manager")))
	}

	// Cycle-safe RelationTree must terminate cleanly and build grouped children.
	tree := g.RelationTree(aID, 3)
	if len(tree) != 3 {
		t.Fatalf("expected 3 relation groups (Outgoing, Backlinks, Projetos), got %d", len(tree))
	}

	// Local subgraph of depth 1 around B should include A, B, C (not project).
	local := g.Subgraph(bID, 1, true)
	if len(local.Nodes()) != 3 {
		t.Fatalf("expected 3 nodes in local depth-1 subgraph of B, got %d", len(local.Nodes()))
	}

	// Layout must converge with finite normalized coordinates.
	layout := ComputeLayout(g)
	if len(layout) != 4 {
		t.Fatalf("expected 4 layout points, got %d", len(layout))
	}
	for id, pt := range layout {
		if math.IsNaN(pt.X) || math.IsNaN(pt.Y) || math.Abs(pt.X) > 1.1 || math.Abs(pt.Y) > 1.1 {
			t.Fatalf("invalid point for %s: %+v", id, pt)
		}
	}

	// Braille render must produce expected lines and contain node glyphs and Braille edges.
	rendered := RenderCanvas(g, layout, RenderOptions{
		Width:      60,
		Height:     20,
		SelectedID: aID,
		Zoom:       1.0,
		ShowLabels: true,
	})
	lines := strings.Split(rendered, "\n")
	if len(lines) != 20 {
		t.Fatalf("expected 20 rows, got %d", len(lines))
	}
	if !strings.ContainsRune(rendered, '◉') {
		t.Fatalf("expected selected note glyph ◉ in rendered canvas")
	}
	hasBraille := false
	for _, r := range rendered {
		if r >= 0x2801 && r <= 0x28FF {
			hasBraille = true
			break
		}
	}
	if !hasBraille {
		t.Fatalf("expected Braille edge characters in rendered canvas")
	}
}
