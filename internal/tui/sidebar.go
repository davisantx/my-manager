package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/davisantx/my-manager/internal/domain"
	"github.com/davisantx/my-manager/internal/graph"
	"github.com/davisantx/my-manager/internal/notes"
)

type noteRowKind int

const (
	rowTreeDir noteRowKind = iota
	rowTreeNote
	rowRelDivider
	rowRelGroup
	rowRelNode
)

type noteSidebarRow struct {
	kind       noteRowKind
	depth      int
	label      string
	key        string // dir path or relation key
	noteID     string
	nodeID     string
	nodeKind   graph.NodeKind
	expandable bool
	expanded   bool
}

// SidebarAction describes a selection event triggered by the user in the sidebar.
type SidebarAction struct {
	SelectProjectID string
	SelectNoteID    string
	OpenGraphNodeID string
}

// Sidebar manages both the Projects list and the Obsidian-style Notes + Relations tree.
type Sidebar struct {
	projects        []domain.Project
	projectRuntimes map[string]domain.ProjectRuntime
	projCursor      int
	projOffset      int

	noteRoots      []*notes.TreeNode
	activeNoteID   string
	graph          *graph.Graph
	expandedDirs   map[string]bool
	expandedRels   map[string]bool
	noteRows       []noteSidebarRow
	noteCursor     int
	noteOffset     int
	showRelations  bool

	width  int
	height int
}

func NewSidebar() Sidebar {
	return Sidebar{
		projectRuntimes: map[string]domain.ProjectRuntime{},
		expandedDirs:    map[string]bool{},
		expandedRels:    map[string]bool{},
		showRelations:   true,
	}
}

func (s *Sidebar) SetSize(w, h int) {
	s.width = w
	s.height = h
}

func (s *Sidebar) SetData(projs []domain.Project, rts map[string]domain.ProjectRuntime, roots []*notes.TreeNode, g *graph.Graph, activeNoteID string) {
	prevProjID := s.SelectedProjectID()
	s.projects = projs
	s.projectRuntimes = rts
	s.noteRoots = roots
	s.graph = g
	s.activeNoteID = activeNoteID

	// Preserve selected project when possible.
	if prevProjID != "" {
		for i, p := range projs {
			if p.ID == prevProjID {
				s.projCursor = i
				break
			}
		}
	}
	if len(projs) == 0 {
		s.projCursor = 0
	} else {
		s.projCursor = clampInt(s.projCursor, 0, len(projs)-1)
	}

	// Auto-expand root folders on first encounter.
	for _, r := range roots {
		if r.IsDir {
			if _, seen := s.expandedDirs[r.Path]; !seen {
				s.expandedDirs[r.Path] = true
			}
		}
	}
	s.rebuildNoteRows()
}

func (s *Sidebar) SetActiveNote(noteID string) {
	s.activeNoteID = noteID
	s.expandAncestors(s.noteRoots, noteID)
	s.rebuildNoteRows()
	for i, row := range s.noteRows {
		if row.kind == rowTreeNote && row.noteID == noteID {
			s.noteCursor = i
			break
		}
	}
}

func (s *Sidebar) expandAncestors(nodes []*notes.TreeNode, noteID string) bool {
	for _, n := range nodes {
		if !n.IsDir && n.NoteID == noteID {
			return true
		}
		if n.IsDir && s.expandAncestors(n.Children, noteID) {
			s.expandedDirs[n.Path] = true
			return true
		}
	}
	return false
}

func stripMarkdownExt(name string) string {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".markdown") {
		return name[:len(name)-len(".markdown")]
	}
	if strings.HasSuffix(lower, ".md") {
		return name[:len(name)-len(".md")]
	}
	return name
}

func (s *Sidebar) SelectProjectByID(id string) {
	for i, p := range s.projects {
		if p.ID == id {
			s.projCursor = i
			return
		}
	}
}

func (s *Sidebar) SelectedProjectID() string {
	if s.projCursor < 0 || s.projCursor >= len(s.projects) {
		return ""
	}
	return s.projects[s.projCursor].ID
}

func (s *Sidebar) rebuildNoteRows() {
	var rows []noteSidebarRow

	var walkTree func(nodes []*notes.TreeNode, depth int)
	walkTree = func(nodes []*notes.TreeNode, depth int) {
		for _, n := range nodes {
			if n.IsDir {
				exp := s.expandedDirs[n.Path]
				rows = append(rows, noteSidebarRow{
					kind:       rowTreeDir,
					depth:      depth,
					label:      n.Name,
					key:        n.Path,
					expandable: len(n.Children) > 0,
					expanded:   exp,
				})
				if exp {
					walkTree(n.Children, depth+1)
				}
			} else {
				rows = append(rows, noteSidebarRow{
					kind:   rowTreeNote,
					depth:  depth,
					label:  stripMarkdownExt(n.Name),
					key:    n.Path,
					noteID: n.NoteID,
					nodeID: graph.NoteNodeID(n.NoteID),
				})
			}
		}
	}
	walkTree(s.noteRoots, 0)

	// Append Obsidian-style Relations Tree for the currently active note.
	if s.showRelations && s.graph != nil && s.activeNoteID != "" {
		relTree := s.graph.RelationTree(graph.NoteNodeID(s.activeNoteID), 3)
		if len(relTree) > 0 {
			rows = append(rows, noteSidebarRow{
				kind:  rowRelDivider,
				label: "Relações da Nota",
			})
			var walkRel func(items []*graph.RelationTreeItem, depth int)
			walkRel = func(items []*graph.RelationTreeItem, depth int) {
				for _, it := range items {
					if it.IsGroup {
						if _, seen := s.expandedRels[it.Key]; !seen {
							s.expandedRels[it.Key] = true
						}
						exp := s.expandedRels[it.Key]
						rows = append(rows, noteSidebarRow{
							kind:       rowRelGroup,
							depth:      depth,
							label:      fmt.Sprintf("%s (%d)", it.Label, len(it.Children)),
							key:        it.Key,
							expandable: len(it.Children) > 0,
							expanded:   exp,
						})
						if exp {
							walkRel(it.Children, depth+1)
						}
					} else {
						exp := s.expandedRels[it.Key]
						rows = append(rows, noteSidebarRow{
							kind:       rowRelNode,
							depth:      depth,
							label:      it.Label,
							key:        it.Key,
							nodeID:     it.NodeID,
							nodeKind:   it.NodeKind,
							expandable: len(it.Children) > 0,
							expanded:   exp,
						})
						if exp && len(it.Children) > 0 {
							walkRel(it.Children, depth+1)
						}
					}
				}
			}
			walkRel(relTree, 0)
		}
	}

	s.noteRows = rows
	if len(s.noteRows) == 0 {
		s.noteCursor = 0
		return
	}
	s.noteCursor = clampInt(s.noteCursor, 0, len(s.noteRows)-1)
	if s.noteRows[s.noteCursor].kind == rowRelDivider {
		s.moveNoteCursor(1)
	}
}

func (s *Sidebar) moveNoteCursor(delta int) {
	if len(s.noteRows) == 0 {
		return
	}
	next := s.noteCursor + delta
	for next >= 0 && next < len(s.noteRows) && s.noteRows[next].kind == rowRelDivider {
		next += delta
	}
	if next >= 0 && next < len(s.noteRows) {
		s.noteCursor = next
	}
}

// Update handles navigation inside the sidebar for the active top-level view.
func (s *Sidebar) Update(mode ViewMode, msg tea.KeyPressMsg) SidebarAction {
	if mode == ViewProjects {
		return s.updateProjects(msg)
	}
	return s.updateNotes(msg)
}

// SelectedNoteSourcePath returns the source root path when the cursor sits on a top-level note source.
func (s *Sidebar) SelectedNoteSourcePath() string {
	if s.noteCursor < 0 || s.noteCursor >= len(s.noteRows) {
		return ""
	}
	row := s.noteRows[s.noteCursor]
	if row.depth != 0 || (row.kind != rowTreeDir && row.kind != rowTreeNote) {
		return ""
	}
	if row.key == "__project_notes__" {
		return ""
	}
	return row.key
}

// SelectedNoteDirPath returns the directory path when the cursor sits on a folder row in the Notes sidebar.
func (s *Sidebar) SelectedNoteDirPath() string {
	if s.noteCursor < 0 || s.noteCursor >= len(s.noteRows) {
		return ""
	}
	row := s.noteRows[s.noteCursor]
	if row.kind != rowTreeDir || row.key == "" || row.key == "__project_notes__" {
		return ""
	}
	return row.key
}

func (s *Sidebar) updateProjects(msg tea.KeyPressMsg) SidebarAction {
	if len(s.projects) == 0 {
		return SidebarAction{}
	}
	switch msg.String() {
	case "j", "down":
		s.projCursor = clampInt(s.projCursor+1, 0, len(s.projects)-1)
		return SidebarAction{SelectProjectID: s.projects[s.projCursor].ID}
	case "k", "up":
		s.projCursor = clampInt(s.projCursor-1, 0, len(s.projects)-1)
		return SidebarAction{SelectProjectID: s.projects[s.projCursor].ID}
	case "enter":
		return SidebarAction{SelectProjectID: s.projects[s.projCursor].ID}
	}
	return SidebarAction{}
}

func (s *Sidebar) updateNotes(msg tea.KeyPressMsg) SidebarAction {
	if len(s.noteRows) == 0 {
		return SidebarAction{}
	}
	switch msg.String() {
	case "j", "down":
		s.moveNoteCursor(1)
		row := s.noteRows[s.noteCursor]
		if row.kind == rowTreeNote {
			return SidebarAction{SelectNoteID: row.noteID}
		}
	case "k", "up":
		s.moveNoteCursor(-1)
		row := s.noteRows[s.noteCursor]
		if row.kind == rowTreeNote {
			return SidebarAction{SelectNoteID: row.noteID}
		}
	case "f":
		s.showRelations = !s.showRelations
		s.rebuildNoteRows()
	case "l", "right", " ":
		row := s.noteRows[s.noteCursor]
		switch row.kind {
		case rowTreeDir:
			s.expandedDirs[row.key] = !s.expandedDirs[row.key]
			s.rebuildNoteRows()
		case rowRelGroup, rowRelNode:
			if row.expandable {
				s.expandedRels[row.key] = !s.expandedRels[row.key]
				s.rebuildNoteRows()
			}
		}
	case "h", "left":
		row := s.noteRows[s.noteCursor]
		switch row.kind {
		case rowTreeDir:
			if s.expandedDirs[row.key] {
				s.expandedDirs[row.key] = false
				s.rebuildNoteRows()
			}
		case rowRelGroup, rowRelNode:
			if s.expandedRels[row.key] {
				s.expandedRels[row.key] = false
				s.rebuildNoteRows()
			}
		}
	case "enter":
		row := s.noteRows[s.noteCursor]
		switch row.kind {
		case rowTreeDir:
			s.expandedDirs[row.key] = !s.expandedDirs[row.key]
			s.rebuildNoteRows()
		case rowTreeNote:
			return SidebarAction{SelectNoteID: row.noteID}
		case rowRelGroup:
			s.expandedRels[row.key] = !s.expandedRels[row.key]
			s.rebuildNoteRows()
		case rowRelNode:
			return SidebarAction{OpenGraphNodeID: row.nodeID}
		}
	}
	return SidebarAction{}
}

func (s *Sidebar) View(mode ViewMode, styles Styles, focused bool) string {
	box := styles.Pane
	if focused {
		box = styles.PaneFocused
	}
	innerW := max(12, s.width-4)
	innerH := max(4, s.height-2)

	var content string
	if mode == ViewProjects {
		content = s.renderProjects(styles, innerW, innerH)
	} else {
		content = s.renderNotes(styles, innerW, innerH)
	}
	return box.Width(s.width).Height(s.height).Render(content)
}

func (s *Sidebar) renderProjects(styles Styles, w, h int) string {
	header := styles.SectionTitle.Render(fmt.Sprintf("Projetos (%d)", len(s.projects)))
	if len(s.projects) == 0 {
		return lipgloss.JoinVertical(lipgloss.Left,
			header,
			"",
			styles.ItemMuted.Render("Nenhum projeto ainda."),
			styles.KeyHint.Render("[a] Adicionar projeto"),
		)
	}

	avail := max(1, h-2)
	maxOff := max(0, len(s.projects)-avail)
	s.projOffset = clampInt(s.projOffset, 0, maxOff)
	if s.projCursor < s.projOffset {
		s.projOffset = s.projCursor
	}
	if s.projCursor >= s.projOffset+avail {
		s.projOffset = s.projCursor - avail + 1
	}

	lines := []string{header}
	end := min(len(s.projects), s.projOffset+avail)
	for i := s.projOffset; i < end; i++ {
		p := s.projects[i]
		rt := s.projectRuntimes[p.ID]

		prefix := "  "
		if i == s.projCursor {
			prefix = "▸ "
		}
		meta := ""
		if rt.GitBranch != "" {
			dirty := ""
			if rt.GitDirty {
				dirty = "*"
			}
			meta = fmt.Sprintf(" (%s%s)", rt.GitBranch, dirty)
		} else if !rt.Exists {
			meta = " [!]"
		}
		noteCount := 0
		if s.graph != nil {
			noteCount = len(s.graph.ProjectNotes(p.ID))
		}
		if noteCount > 0 {
			meta += fmt.Sprintf(" ◧%d", noteCount)
		}

		label := Truncate(prefix+p.Name+meta, w)
		if i == s.projCursor {
			lines = append(lines, styles.ItemSelected.Width(w).Render(label))
		} else {
			lines = append(lines, styles.ItemNormal.Render(label))
		}
	}

	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	lines = append(lines, styles.ItemMuted.Render(Truncate("[a] add  [e] edit  [d] rem  [o] abrir", w)))
	return strings.Join(lines, "\n")
}

func (s *Sidebar) renderNotes(styles Styles, w, h int) string {
	header := styles.SectionTitle.Render("Notas & Árvore")
	if len(s.noteRows) == 0 {
		return lipgloss.JoinVertical(lipgloss.Left,
			header,
			"",
			styles.ItemMuted.Render("Nenhuma nota indexada."),
			styles.KeyHint.Render("[a] Criar nota ou referenciar .md"),
		)
	}

	avail := max(1, h-2)
	maxOff := max(0, len(s.noteRows)-avail)
	s.noteOffset = clampInt(s.noteOffset, 0, maxOff)
	if s.noteCursor < s.noteOffset {
		s.noteOffset = s.noteCursor
	}
	if s.noteCursor >= s.noteOffset+avail {
		s.noteOffset = s.noteCursor - avail + 1
	}

	lines := []string{header}
	end := min(len(s.noteRows), s.noteOffset+avail)
	for i := s.noteOffset; i < end; i++ {
		row := s.noteRows[i]
		if row.kind == rowRelDivider {
			div := "─ " + row.label + " "
			if pad := w - len([]rune(div)); pad > 0 {
				div += strings.Repeat("─", pad)
			}
			lines = append(lines, styles.Divider.Render(Truncate(div, w)))
			continue
		}

		indent := strings.Repeat("  ", row.depth)
		icon := "• "
		switch row.kind {
		case rowTreeDir:
			if row.expanded {
				icon = "▾ "
			} else {
				icon = "▸ "
			}
		case rowTreeNote:
			if row.noteID == s.activeNoteID {
				icon = "◉ "
			} else {
				icon = "· "
			}
		case rowRelGroup:
			if row.expanded {
				icon = "▾ "
			} else {
				icon = "▸ "
			}
		case rowRelNode:
			if row.nodeKind == graph.NodeProject {
				icon = "◈ "
			} else if row.expandable {
				if row.expanded {
					icon = "▾ "
				} else {
					icon = "▸ "
				}
			} else {
				icon = "→ "
			}
		}

		text := Truncate(indent+icon+row.label, w)
		switch {
		case i == s.noteCursor:
			lines = append(lines, styles.ItemSelected.Width(w).Render(text))
		case row.kind == rowTreeNote && row.noteID == s.activeNoteID:
			lines = append(lines, styles.BadgeNote.Render(text))
		case row.kind == rowRelNode && row.nodeKind == graph.NodeProject:
			lines = append(lines, styles.BadgeProject.Render(text))
		case row.kind == rowTreeDir || row.kind == rowRelGroup:
			lines = append(lines, styles.SectionTitle.Render(text))
		default:
			lines = append(lines, styles.ItemNormal.Render(text))
		}
	}

	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	lines = append(lines, styles.ItemMuted.Render(Truncate("[a] add  [f] rels  [d] rem  [o] abrir", w)))
	return strings.Join(lines, "\n")
}
