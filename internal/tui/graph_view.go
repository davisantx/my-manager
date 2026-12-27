package tui

import (
	"fmt"
	"math"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/davisantx/my-manager/internal/graph"
)

// GraphFilter controls which nodes are displayed in the 2D graph.
type GraphFilter int

const (
	GraphFilterAll GraphFilter = iota
	GraphFilterConnected
	GraphFilterNotesOnly
)

// GraphView renders the interactive 2D Braille relation graph (Obsidian-style).
type GraphView struct {
	fullGraph       *graph.Graph
	activeGraph     *graph.Graph
	layout          map[string]graph.Point
	nodes           []graph.Node
	selectedID      string
	localCenterID   string
	localMode       bool
	filter          GraphFilter
	includeProjects bool
	showLabels      bool
	zoom            float64
	panX            float64
	panY            float64
	width           int
	height          int
}

func NewGraphView() GraphView {
	return GraphView{
		filter:          GraphFilterAll,
		includeProjects: true,
		showLabels:      true,
		zoom:            1.0,
	}
}

func (gv *GraphView) SetSize(w, h int) {
	gv.width = w
	gv.height = h
}

func (gv *GraphView) SetGraph(g *graph.Graph, focusID string) {
	gv.fullGraph = g
	if g != nil && focusID != "" {
		if _, ok := g.Node(focusID); ok {
			gv.selectedID = focusID
		}
	}
	gv.rebuildActive()
}

func (gv *GraphView) FocusNode(nodeID string, local bool) {
	if gv.fullGraph == nil {
		return
	}
	if _, ok := gv.fullGraph.Node(nodeID); ok {
		gv.selectedID = nodeID
		gv.localCenterID = nodeID
	}
	gv.localMode = local
	gv.rebuildActive()
	gv.applyComfortableView()
}

// applyComfortableView sets an automatic readable zoom focused on the selected node when a graph is dense.
func (gv *GraphView) applyComfortableView() {
	if len(gv.nodes) > 22 && !gv.localMode {
		gv.zoom = minFloat(3.2, math.Sqrt(float64(len(gv.nodes))/14.0))
		gv.centerOnSelected()
		return
	}
	gv.panX = 0
	gv.panY = 0
	gv.zoom = 1.0
}

func (gv *GraphView) centerOnSelected() {
	if pt, ok := gv.layout[gv.selectedID]; ok {
		gv.panX = -pt.X
		gv.panY = -pt.Y
	}
}

func (gv *GraphView) ensureSelectedVisible() {
	pt, ok := gv.layout[gv.selectedID]
	if !ok {
		return
	}
	sx := (pt.X + gv.panX) * gv.zoom
	sy := (pt.Y + gv.panY) * gv.zoom
	if math.Abs(sx) > 0.72 || math.Abs(sy) > 0.72 {
		gv.panX = -pt.X
		gv.panY = -pt.Y
	}
}

func (gv *GraphView) SelectedNode() (graph.Node, bool) {
	if gv.activeGraph == nil || gv.selectedID == "" {
		return graph.Node{}, false
	}
	return gv.activeGraph.Node(gv.selectedID)
}

func (gv *GraphView) filterLabel() string {
	switch gv.filter {
	case GraphFilterConnected:
		return "Conectados"
	case GraphFilterNotesOnly:
		return "Só Notas"
	default:
		return "Todos"
	}
}

func (gv *GraphView) rebuildActive() {
	if gv.fullGraph == nil {
		gv.activeGraph = nil
		gv.layout = nil
		gv.nodes = nil
		return
	}

	gv.includeProjects = gv.filter != GraphFilterNotesOnly
	includeOrphans := gv.filter != GraphFilterConnected

	if gv.localMode {
		center := gv.localCenterID
		if center == "" {
			center = gv.selectedID
		}
		if _, ok := gv.fullGraph.Node(center); !ok {
			center = gv.selectedID
		}
		gv.localCenterID = center
		if center != "" {
			gv.activeGraph = gv.fullGraph.Subgraph(center, 2, gv.includeProjects)
		} else {
			gv.activeGraph = gv.fullGraph.FilteredWithOptions(gv.includeProjects, includeOrphans)
		}
	} else {
		gv.activeGraph = gv.fullGraph.FilteredWithOptions(gv.includeProjects, includeOrphans)
	}

	gv.nodes = gv.activeGraph.Nodes()
	if len(gv.nodes) == 0 {
		gv.selectedID = ""
		gv.layout = nil
		return
	}
	if _, ok := gv.activeGraph.Node(gv.selectedID); !ok {
		gv.selectedID = gv.nodes[0].ID
	}
	gv.layout = graph.ComputeLayout(gv.activeGraph)
}

// Update handles graph navigation and returns (openSelectedNode).
func (gv *GraphView) Update(msg tea.KeyPressMsg) (openSelected bool) {
	if gv.activeGraph == nil || len(gv.nodes) == 0 {
		return false
	}
	panStep := 0.16 / maxFloat(gv.zoom, 0.4)
	switch msg.String() {
	case "h", "left":
		gv.panX += panStep
	case "l", "right":
		gv.panX -= panStep
	case "k", "up":
		gv.panY += panStep
	case "j", "down":
		gv.panY -= panStep
	case "+", "=":
		gv.zoom = minFloat(gv.zoom*1.25, 8.0)
		gv.ensureSelectedVisible()
	case "-", "_":
		gv.zoom = maxFloat(gv.zoom/1.25, 0.4)
		if gv.zoom <= 1.05 {
			gv.panX, gv.panY = 0, 0
		} else {
			gv.ensureSelectedVisible()
		}
	case "0":
		if gv.localMode && gv.selectedID != "" && gv.localCenterID != gv.selectedID {
			gv.localCenterID = gv.selectedID
			gv.rebuildActive()
		}
		gv.panX = 0
		gv.panY = 0
		gv.zoom = 1.0
	case "m", "M":
		gv.localMode = !gv.localMode
		if gv.localMode {
			gv.localCenterID = gv.selectedID
		}
		gv.rebuildActive()
		gv.applyComfortableView()
	case "f":
		gv.filter = (gv.filter + 1) % 3
		gv.rebuildActive()
		gv.applyComfortableView()
	case "tab":
		gv.cycleNode(1)
	case "shift+tab":
		gv.cycleNode(-1)
	case "enter":
		return gv.selectedID != ""
	}
	return false
}

func (gv *GraphView) cycleNode(delta int) {
	if len(gv.nodes) == 0 {
		return
	}
	cur := 0
	for i, n := range gv.nodes {
		if n.ID == gv.selectedID {
			cur = i
			break
		}
	}
	next := (cur + delta) % len(gv.nodes)
	if next < 0 {
		next += len(gv.nodes)
	}
	gv.selectedID = gv.nodes[next].ID
	gv.ensureSelectedVisible()
}

func (gv *GraphView) selectedIndex() int {
	for i, n := range gv.nodes {
		if n.ID == gv.selectedID {
			return i
		}
	}
	return 0
}

func (gv *GraphView) View(styles Styles, focused bool) string {
	box := styles.Pane
	if focused {
		box = styles.PaneFocused
	}
	if gv.activeGraph == nil || len(gv.nodes) == 0 {
		empty := lipgloss.JoinVertical(lipgloss.Left,
			styles.SectionTitle.Render("Grafo de Conhecimento"),
			"",
			styles.ItemMuted.Render("Nenhuma nota ou projeto indexado ainda."),
			styles.ItemMuted.Render("Adicione projetos ou notas com [a] nas abas [1] ou [2]."),
			styles.ItemMuted.Render("Conecte notas com [[wikilinks]], links Markdown ou [a] Vincular."),
		)
		return box.Width(gv.width).Height(gv.height).Render(empty)
	}

	showInspector := gv.width >= 92
	inspectorW := 30
	canvasBoxW := gv.width
	if showInspector {
		canvasBoxW = gv.width - inspectorW - 1
	}

	modeLabel := "Global"
	if gv.localMode {
		modeLabel = "Local (prof. 2)"
	}
	header := fmt.Sprintf("%s  %s · Filtro: %s · %d nós · %d arestas · zoom %.1fx",
		styles.SectionTitle.Render("Grafo"),
		styles.BadgeNote.Render(modeLabel),
		styles.ItemMuted.Render(gv.filterLabel()),
		len(gv.nodes),
		len(gv.activeGraph.Edges()),
		gv.zoom,
	)
	footer := styles.ItemMuted.Render("Tab nós · Enter abrir · o externo · a vincular · m Local/Global · f filtro · +/-/0 zoom")

	canvasInnerW := max(16, canvasBoxW-4)
	canvasInnerH := max(6, gv.height-4)

	canvas := graph.RenderCanvas(gv.activeGraph, gv.layout, graph.RenderOptions{
		Width:      canvasInnerW,
		Height:     canvasInnerH,
		SelectedID: gv.selectedID,
		Zoom:       gv.zoom,
		PanX:       gv.panX,
		PanY:       gv.panY,
		ShowLabels: gv.showLabels,
		Palette:    GraphPalette(),
	})

	leftContent := Truncate(header, canvasInnerW) + "\n" + canvas + "\n" + Truncate(footer, canvasInnerW)
	leftPane := box.Width(canvasBoxW).Height(gv.height).Render(leftContent)

	if !showInspector {
		return leftPane
	}

	rightPane := styles.Pane.Width(inspectorW).Height(gv.height).Render(gv.renderInspector(styles, inspectorW-4, gv.height-2))
	return lipgloss.JoinHorizontal(lipgloss.Top, leftPane, " ", rightPane)
}

func (gv *GraphView) renderInspector(styles Styles, w, h int) string {
	node, ok := gv.SelectedNode()
	if !ok {
		return styles.ItemMuted.Render("Selecione um nó")
	}

	kindBadge := styles.BadgeNote.Render("● Nota")
	if node.Kind == graph.NodeProject {
		kindBadge = styles.BadgeProject.Render("◈ Projeto")
	}

	posLabel := fmt.Sprintf("Nó %d/%d", gv.selectedIndex()+1, len(gv.nodes))
	lines := []string{
		styles.SectionTitle.Render(posLabel) + "  " + styles.ItemMuted.Render(gv.filterLabel()),
		kindBadge,
		lipgloss.NewStyle().Bold(true).Foreground(colText).Render(Truncate(node.Label, w)),
		styles.ItemMuted.Render(Truncate(node.Subtitle, w)),
	}
	if len(node.Tags) > 0 {
		var tagParts []string
		for _, t := range node.Tags {
			tagParts = append(tagParts, "#"+t)
		}
		lines = append(lines, styles.BadgeTag.Render(Truncate(strings.Join(tagParts, " "), w)))
	}

	if gv.fullGraph != nil {
		orphans := gv.fullGraph.OrphanCount()
		if orphans > 0 && len(gv.fullGraph.Edges()) > 0 {
			if gv.filter == GraphFilterConnected {
				lines = append(lines, styles.ItemMuted.Render(Truncate(fmt.Sprintf("(%d isoladas ocultas)", orphans), w)))
			} else {
				lines = append(lines, styles.ItemMuted.Render(Truncate(fmt.Sprintf("%d sem links · [f] Conectados", orphans), w)))
			}
		}
	}

	lines = append(lines, "", styles.SectionTitle.Render(fmt.Sprintf("Conexões (%d)", node.Degree)))

	out := gv.fullGraph.Outgoing(node.ID)
	if len(out) > 0 {
		lines = append(lines, styles.ItemMuted.Render("→ Saindo:"))
		for _, e := range out {
			if target, ok := gv.fullGraph.Node(e.To); ok {
				prefix := "  • "
				if target.Kind == graph.NodeProject {
					prefix = "  ◈ "
				}
				lines = append(lines, styles.ItemNormal.Render(Truncate(prefix+target.Label, w)))
			}
		}
	}

	in := gv.fullGraph.Incoming(node.ID)
	if len(in) > 0 {
		lines = append(lines, styles.ItemMuted.Render("← Backlinks:"))
		for _, e := range in {
			if src, ok := gv.fullGraph.Node(e.From); ok {
				lines = append(lines, styles.ItemNormal.Render(Truncate("  • "+src.Label, w)))
			}
		}
	}

	if len(out) == 0 && len(in) == 0 {
		lines = append(lines, styles.ItemMuted.Render("  Nó isolado (use [a] para vincular)"))
	}

	lines = append(lines, "", styles.KeyHint.Render("Enter abrir · m Local · +/- zoom"))
	if len(lines) > h && h > 1 {
		lines = lines[:h]
	}
	return strings.Join(lines, "\n")
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
