package graph

import (
	"math"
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
	ch    rune
	style func(string) string
}

// RenderCanvas draws the graph into a Width x Height terminal grid using Unicode Braille edges and styled nodes.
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
		// Leave margin for node labels near borders.
		sx := (pt.X + opts.PanX) * opts.Zoom
		sy := (pt.Y + opts.PanY) * opts.Zoom
		px := int(math.Round(((sx + 1.0) / 2.0) * float64(pixW-4))) + 2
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

	// 2. Overlay node glyphs and collision-avoided labels.
	overlays := make([]cellOverlay, w*h)
	occupied := make([]bool, w*h)

	nodes := g.Nodes()
	// Draw non-selected nodes first, then neighbors, then selected node last so focus always wins.
	priority := func(id string) int {
		if id == opts.SelectedID {
			return 2
		}
		if neighbors[id] {
			return 1
		}
		return 0
	}

	for pass := 0; pass <= 2; pass++ {
		for _, node := range nodes {
			if priority(node.ID) != pass {
				continue
			}
			pt, ok := layout[node.ID]
			if !ok {
				continue
			}
			px, py := projectToPixel(pt)
			cx, cy := px/2, py/4
			if cx < 0 || cx >= w || cy < 0 || cy >= h {
				continue
			}

			glyph, styleFn := nodeGlyphAndStyle(node, opts.SelectedID, neighbors[node.ID], pal)
			idx := cy*w + cx
			overlays[idx] = cellOverlay{ch: glyph, style: styleFn}
			occupied[idx] = true

			if opts.ShowLabels {
				label := truncateRunes(node.Label, 18)
				labelRunes := []rune(label)
				labelStyle := pal.LabelDim
				if node.ID == opts.SelectedID {
					labelStyle = pal.Selected
				} else if neighbors[node.ID] {
					labelStyle = pal.LabelHighlight
				}
				placeLabel(overlays, occupied, w, h, cx, cy, labelRunes, labelStyle, node.ID == opts.SelectedID)
			}
		}
	}

	// 3. Compose terminal rows.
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

func placeLabel(overlays []cellOverlay, occupied []bool, w, h, cx, cy int, runes []rune, style func(string) string, force bool) {
	if len(runes) == 0 {
		return
	}
	// Try right of node, then below centered, then above centered.
	candidates := [][2]int{
		{cx + 2, cy},
		{cx - len(runes)/2, cy + 1},
		{cx - len(runes)/2, cy - 1},
	}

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

		collision := false
		for i := range runes {
			if occupied[rowY*w+startX+i] {
				collision = true
				break
			}
		}
		if collision && !force {
			continue
		}

		for i, r := range runes {
			idx := rowY*w + startX + i
			if occupied[idx] && overlays[idx].ch != 0 && (overlays[idx].ch == '◉' || overlays[idx].ch == '◆' || overlays[idx].ch == '●' || overlays[idx].ch == '○') {
				continue
			}
			overlays[idx] = cellOverlay{ch: r, style: style}
			occupied[idx] = true
		}
		return
	}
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

func truncateRunes(s string, max int) string {
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	if max <= 1 {
		return string(rs[:max])
	}
	return string(rs[:max-1]) + "…"
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
