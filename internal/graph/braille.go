package graph

import (
	"math"
	"sort"
	"strings"
)

// RenderPalette supplies styling callbacks so the Braille renderer stays decoupled from UI packages.
type RenderPalette struct {
	EdgeDim        func(string) string
	EdgeHighlight  func(string) string
	NoteNormal     func(string) string
	NoteNeighbor   func(string) string
	ProjectNormal  func(string) string
	ProjectNeigh   func(string) string
	Selected       func(string) string
	LabelDim       func(string) string
	LabelHighlight func(string) string
}

// RenderOptions controls viewport dimensions, camera, focus, and palette for 2D Braille rendering.
type RenderOptions struct {
	Width      int
	Height     int
	SelectedID string
	Zoom       float64
	PanX       float64
	PanY       float64
	ShowLabels bool
	Palette    RenderPalette
}

// brailleBit maps (subY in 0..3, subX in 0..1) to standard Unicode Braille dot masks.
var brailleBit = [4][2]rune{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

type cellOverlay struct {
	ch     rune
	isNode bool
	style  func(string) string
}

type projectedNode struct {
	node     Node
	cx, cy   int
	priority int // 2=selected, 1=neighbor, 0=other
}

// RenderCanvas draws the graph into a Width x Height terminal grid using Unicode Braille edges,
// priority-ordered nodes, and Obsidian-style progressive labels with collision margins.
func RenderCanvas(g *Graph, layout map[string]Point, opts RenderOptions) string {
	w, h := opts.Width, opts.Height
	if w <= 2 || h <= 2 {
		return ""
	}
	if opts.Zoom <= 0 {
		opts.Zoom = 1.0
	}

	pal := normalizePalette(opts.Palette)
	pixW := w * 2
	pixH := h * 4

	dimMask := make([]rune, w*h)
	hiMask := make([]rune, w*h)

	setPix := func(px, py int, highlight bool) {
		if px < 0 || px >= pixW || py < 0 || py >= pixH {
			return
		}
		cx := px / 2
		cy := py / 4
		idx := cy*w + cx
		bit := brailleBit[py%4][px%2]
		if highlight {
			hiMask[idx] |= bit
		} else {
			dimMask[idx] |= bit
		}
	}

	drawLine := func(x0, y0, x1, y1 int, highlight bool) {
		// Skip edges completely outside the extended viewport for performance when zoomed in.
		if (x0 < -pixW && x1 < -pixW) || (x0 > 2*pixW && x1 > 2*pixW) ||
			(y0 < -pixH && y1 < -pixH) || (y0 > 2*pixH && y1 > 2*pixH) {
			return
		}
		dx := absInt(x1 - x0)
		dy := absInt(y1 - y0)
		sx := -1
		if x0 < x1 {
			sx = 1
		}
		sy := -1
		if y0 < y1 {
			sy = 1
		}
		err := dx - dy
		for {
			setPix(x0, y0, highlight)
			if x0 == x1 && y0 == y1 {
				break
			}
			e2 := 2 * err
			if e2 > -dy {
				err -= dy
				x0 += sx
			}
			if e2 < dx {
				err += dx
				y0 += sy
			}
		}
	}

	projectToPixel := func(pt Point) (int, int) {
		sx := (pt.X + opts.PanX) * opts.Zoom
		sy := (pt.Y + opts.PanY) * opts.Zoom
		px := int(math.Round(((sx + 1.0) / 2.0) * float64(pixW-6))) + 3
		py := int(math.Round(((sy + 1.0) / 2.0) * float64(pixH-8))) + 4
		return px, py
	}

	neighbors := g.Neighbors(opts.SelectedID)

	// 1. Draw all edges onto the sub-pixel Braille layers.
	for _, e := range g.Edges() {
		p1, ok1 := layout[e.From]
		p2, ok2 := layout[e.To]
		if !ok1 || !ok2 {
			continue
		}
		x0, y0 := projectToPixel(p1)
		x1, y1 := projectToPixel(p2)
		isHi := opts.SelectedID != "" && (e.From == opts.SelectedID || e.To == opts.SelectedID)
		drawLine(x0, y0, x1, y1, isHi)
	}

	// 2. Project visible nodes and draw ALL node glyphs first so labels never overwrite nodes.
	overlays := make([]cellOverlay, w*h)
	occupied := make([]bool, w*h)

	nodes := g.Nodes()
	var visible []projectedNode
	for _, node := range nodes {
		pt, ok := layout[node.ID]
		if !ok {
			continue
		}
		px, py := projectToPixel(pt)
		cx, cy := px/2, py/4
		if cx < 0 || cx >= w || cy < 0 || cy >= h {
			continue
		}
		prio := 0
		if node.ID == opts.SelectedID {
			prio = 2
		} else if neighbors[node.ID] {
			prio = 1
		}
		visible = append(visible, projectedNode{
			node:     node,
			cx:       cx,
			cy:       cy,
			priority: prio,
		})
	}

	// Draw node glyphs low-to-high priority so selected and neighbor glyphs win cell collisions.
	for pass := 0; pass <= 2; pass++ {
		for _, pn := range visible {
			if pn.priority != pass {
				continue
			}
			glyph, styleFn := nodeGlyphAndStyle(pn.node, opts.SelectedID, pn.priority == 1, pal)
			idx := pn.cy*w + pn.cx
			overlays[idx] = cellOverlay{ch: glyph, isNode: true, style: styleFn}
			occupied[idx] = true
		}
	}

	// 3. Place labels high-to-low priority with Obsidian-style zoom text fade on dense viewports.
	if opts.ShowLabels && len(visible) > 0 {
		// Sort: Selected -> Neighbors -> Projects -> Highest degree -> Label alphabetical.
		sort.SliceStable(visible, func(i, j int) bool {
			a, b := visible[i], visible[j]
			if a.priority != b.priority {
				return a.priority > b.priority
			}
			if (a.node.Kind == NodeProject) != (b.node.Kind == NodeProject) {
				return a.node.Kind == NodeProject
			}
			if a.node.Degree != b.node.Degree {
				return a.node.Degree > b.node.Degree
			}
			return a.node.Label < b.node.Label
		})

		// Progressive text fade: when many nodes are packed into the current viewport,
		// keep selected + neighbors + top hubs labeled; zooming in drops visible count and reveals all labels.
		denseView := len(visible) > 18 && opts.Zoom < 1.8
		otherBudget := len(visible)
		if denseView {
			otherBudget = 6
		}
		otherPlaced := 0

		for _, pn := range visible {
			if pn.priority == 0 {
				if otherPlaced >= otherBudget {
					continue
				}
			}

			maxLen := 16
			labelStyle := pal.LabelDim
			force := false
			switch pn.priority {
			case 2:
				maxLen = 24
				labelStyle = pal.Selected
				force = true
			case 1:
				maxLen = 18
				labelStyle = pal.LabelHighlight
			}

			label := truncateRunes(pn.node.Label, maxLen)
			placed := placeLabel(overlays, occupied, w, h, pn.cx, pn.cy, []rune(label), labelStyle, force)
			if placed && pn.priority == 0 {
				otherPlaced++
			}
		}
	}

	// 4. Compose terminal rows.
	var sb strings.Builder
	sb.Grow(w * h * 2)
	for y := 0; y < h; y++ {
		if y > 0 {
			sb.WriteByte('\n')
		}
		for x := 0; x < w; x++ {
			idx := y*w + x
			if overlays[idx].ch != 0 {
				sb.WriteString(overlays[idx].style(string(overlays[idx].ch)))
				continue
			}
			if hiMask[idx] != 0 {
				r := rune(0x2800) | hiMask[idx] | dimMask[idx]
				sb.WriteString(pal.EdgeHighlight(string(r)))
				continue
			}
			if dimMask[idx] != 0 {
				r := rune(0x2800) | dimMask[idx]
				sb.WriteString(pal.EdgeDim(string(r)))
				continue
			}
			sb.WriteByte(' ')
		}
	}
	return sb.String()
}

func placeLabel(overlays []cellOverlay, occupied []bool, w, h, cx, cy int, runes []rune, style func(string) string, force bool) bool {
	if len(runes) == 0 {
		return false
	}
	// Candidate placements around the node: right, below, above, left.
	candidates := [][2]int{
		{cx + 2, cy},
		{cx - len(runes)/2, cy + 1},
		{cx - len(runes)/2, cy - 1},
		{cx - len(runes) - 2, cy},
	}

	tryPlace := func(allowOverlapLabels bool) bool {
		for _, c := range candidates {
			startX, rowY := c[0], c[1]
			if rowY < 0 || rowY >= h {
				continue
			}
			if startX < 0 {
				startX = 0
			}
			if startX+len(runes) > w {
				startX = w - len(runes)
			}
			if startX < 0 {
				continue
			}

			// Check collision including a 1-column horizontal breathing margin so labels never glue together.
			checkStart := max(0, startX-1)
			checkEnd := min(w, startX+len(runes)+1)
			collision := false
			for x := checkStart; x < checkEnd; x++ {
				idx := rowY*w + x
				if overlays[idx].isNode {
					collision = true
					break
				}
				if !allowOverlapLabels && occupied[idx] {
					collision = true
					break
				}
			}
			if collision {
				continue
			}

			for i, r := range runes {
				idx := rowY*w + startX + i
				if overlays[idx].isNode {
					continue
				}
				overlays[idx] = cellOverlay{ch: r, style: style}
				occupied[idx] = true
			}
			return true
		}
		return false
	}

	if tryPlace(false) {
		return true
	}
	if force {
		return tryPlace(true)
	}
	return false
}

func nodeGlyphAndStyle(node Node, selectedID string, isNeighbor bool, pal RenderPalette) (rune, func(string) string) {
	if node.ID == selectedID {
		if node.Kind == NodeProject {
			return '◈', pal.Selected
		}
		return '◉', pal.Selected
	}
	if node.Kind == NodeProject {
		if isNeighbor {
			return '◆', pal.ProjectNeigh
		}
		return '◇', pal.ProjectNormal
	}
	if isNeighbor {
		return '●', pal.NoteNeighbor
	}
	return '○', pal.NoteNormal
}

func normalizePalette(p RenderPalette) RenderPalette {
	id := func(s string) string { return s }
	if p.EdgeDim == nil {
		p.EdgeDim = id
	}
	if p.EdgeHighlight == nil {
		p.EdgeHighlight = id
	}
	if p.NoteNormal == nil {
		p.NoteNormal = id
	}
	if p.NoteNeighbor == nil {
		p.NoteNeighbor = id
	}
	if p.ProjectNormal == nil {
		p.ProjectNormal = id
	}
	if p.ProjectNeigh == nil {
		p.ProjectNeigh = id
	}
	if p.Selected == nil {
		p.Selected = id
	}
	if p.LabelDim == nil {
		p.LabelDim = id
	}
	if p.LabelHighlight == nil {
		p.LabelHighlight = id
	}
	return p
}

func truncateRunes(s string, maxLen int) string {
	rs := []rune(s)
	if len(rs) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return string(rs[:maxLen])
	}
	return string(rs[:maxLen-1]) + "…"
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
