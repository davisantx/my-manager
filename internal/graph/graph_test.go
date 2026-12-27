package graph

import (
	"fmt"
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

func TestDenseGraphLayoutSeparationAndOrphanFilter(t *testing.T) {
	projs := []domain.Project{
		{ID: "p1", Name: "Projeto 1", Path: "/tmp/p1"},
		{ID: "p2", Name: "Projeto 2", Path: "/tmp/p2"},
	}
	var notes []domain.Note
	// 30 connected notes across two clusters + 50 isolated orphan notes.
	for i := 0; i < 15; i++ {
		next := (i + 1) % 15
		notes = append(notes, domain.Note{
			ID:         fmt.Sprintf("/tmp/notes/c1-%02d.md", i),
			Path:       fmt.Sprintf("/tmp/notes/c1-%02d.md", i),
			RelPath:    fmt.Sprintf("c1-%02d.md", i),
			Title:      fmt.Sprintf("Cluster1-%02d", i),
			Wikilinks:  []domain.WikiLink{{Target: fmt.Sprintf("c1-%02d", next)}},
			ProjectIDs: []string{"p1"},
		})
	}
	for i := 0; i < 15; i++ {
		next := (i + 1) % 15
		notes = append(notes, domain.Note{
			ID:         fmt.Sprintf("/tmp/notes/c2-%02d.md", i),
			Path:       fmt.Sprintf("/tmp/notes/c2-%02d.md", i),
			RelPath:    fmt.Sprintf("c2-%02d.md", i),
			Title:      fmt.Sprintf("Cluster2-%02d", i),
			Wikilinks:  []domain.WikiLink{{Target: fmt.Sprintf("c2-%02d", next)}},
			ProjectIDs: []string{"p2"},
		})
	}
	for i := 0; i < 50; i++ {
		notes = append(notes, domain.Note{
			ID:      fmt.Sprintf("/tmp/notes/orphan-%02d.md", i),
			Path:    fmt.Sprintf("/tmp/notes/orphan-%02d.md", i),
			RelPath: fmt.Sprintf("orphan-%02d.md", i),
			Title:   fmt.Sprintf("Orphan-%02d", i),
		})
	}

	g := Build(projs, notes)
	if g.OrphanCount() != 50 {
		t.Fatalf("expected 50 orphans, got %d", g.OrphanCount())
	}

	connectedOnly := g.FilteredWithOptions(true, false)
	if len(connectedOnly.Nodes()) != 32 {
		t.Fatalf("expected 32 connected nodes (30 notes + 2 projects), got %d", len(connectedOnly.Nodes()))
	}

	// Ensure layout spreads all 82 nodes with no coincident points.
	layout := ComputeLayout(g)
	pts := make([]Point, 0, len(layout))
	for _, pt := range layout {
		pts = append(pts, pt)
	}
	overlaps := 0
	for i := 0; i < len(pts); i++ {
		for j := i + 1; j < len(pts); j++ {
			if math.Hypot(pts[i].X-pts[j].X, pts[i].Y-pts[j].Y) < 0.02 {
				overlaps++
			}
		}
	}
	if overlaps > 0 {
		t.Fatalf("expected zero coincident nodes in 82-node layout, found %d overlapping pairs", overlaps)
	}

	selectedID := NoteNodeID("/tmp/notes/c1-00.md")
	rendered := RenderCanvas(g, layout, RenderOptions{
		Width:      80,
		Height:     24,
		SelectedID: selectedID,
		Zoom:       2.2,
		PanX:       -layout[selectedID].X,
		PanY:       -layout[selectedID].Y,
		ShowLabels: true,
	})
	if len(strings.Split(rendered, "\n")) != 24 {
		t.Fatalf("expected exact 24 rows in rendered dense graph")
	}
	if !strings.ContainsRune(rendered, '◉') || !strings.Contains(rendered, "Cluster1-00") {
		t.Fatalf("expected selected node glyph and label clearly visible in zoomed dense graph")
	}
}
