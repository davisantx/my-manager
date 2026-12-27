package graph

import (
	"math"
	"sort"
)

// Point stores normalized 2D coordinates in [-1, 1].
type Point struct {
	X float64
	Y float64
}

type compBox struct {
	ids  []string
	xs   []float64
	ys   []float64
	w, h float64
}

// ComputeLayout computes a deterministic, overlap-resistant 2D layout.
// Connected components are simulated individually (Fruchterman-Reingold + overlap separation)
// and packed cleanly without colliding, while isolated nodes are arranged in a tidy grid.
func ComputeLayout(g *Graph) map[string]Point {
	nodes := g.Nodes()
	n := len(nodes)
	pos := make(map[string]Point, n)
	if n == 0 {
		return pos
	}
	if n == 1 {
		pos[nodes[0].ID] = Point{X: 0, Y: 0}
		return pos
	}

	// Build undirected adjacency list over deterministic node indices.
	idxByID := make(map[string]int, n)
	for i, nd := range nodes {
		idxByID[nd.ID] = i
	}
	adj := make([][]int, n)
	seenEdge := make(map[[2]int]bool)
	for _, e := range g.Edges() {
		a, okA := idxByID[e.From]
		b, okB := idxByID[e.To]
		if !okA || !okB || a == b {
			continue
		}
		if a > b {
			a, b = b, a
		}
		key := [2]int{a, b}
		if seenEdge[key] {
			continue
		}
		seenEdge[key] = true
		adj[a] = append(adj[a], b)
		adj[b] = append(adj[b], a)
	}

	// Partition into connected components (size >= 2) and isolated nodes (degree == 0).
	visited := make([]bool, n)
	var connectedComps [][]int
	var isolated []int

	for i := 0; i < n; i++ {
		if visited[i] {
			continue
		}
		if len(adj[i]) == 0 {
			visited[i] = true
			isolated = append(isolated, i)
			continue
		}
		var comp []int
		queue := []int{i}
		visited[i] = true
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			comp = append(comp, cur)
			for _, nb := range adj[cur] {
				if !visited[nb] {
					visited[nb] = true
					queue = append(queue, nb)
				}
			}
		}
		sort.Ints(comp)
		connectedComps = append(connectedComps, comp)
	}

	// Sort connected components largest-first for balanced packing.
	sort.Slice(connectedComps, func(i, j int) bool {
		if len(connectedComps[i]) != len(connectedComps[j]) {
			return len(connectedComps[i]) > len(connectedComps[j])
		}
		return connectedComps[i][0] < connectedComps[j][0]
	})

	// Layout each connected component independently.
	boxes := make([]compBox, 0, len(connectedComps))
	totalArea := 0.0
	maxBoxW := 0.0
	for _, comp := range connectedComps {
		box := layoutComponent(nodes, comp, adj)
		boxes = append(boxes, box)
		totalArea += (box.w + 1.4) * (box.h + 1.2)
		if box.w > maxBoxW {
			maxBoxW = box.w
		}
	}

	rawX := make([]float64, n)
	rawY := make([]float64, n)

	// Shelf-pack connected components targeting terminal-friendly ~1.8:1 aspect ratio.
	const padX = 1.6
	const padY = 1.3
	targetW := math.Max(maxBoxW+padX, math.Sqrt(totalArea*1.8))
	cursorX, cursorY, rowH := 0.0, 0.0, 0.0
	maxUsedX := 0.0

	for _, box := range boxes {
		if cursorX > 0 && cursorX+box.w > targetW {
			cursorX = 0
			cursorY += rowH + padY
			rowH = 0
		}
		originX := cursorX + box.w/2
		originY := cursorY + box.h/2
		for i, id := range box.ids {
			idx := idxByID[id]
			rawX[idx] = originX + box.xs[i]
			rawY[idx] = originY + box.ys[i]
		}
		cursorX += box.w + padX
		if cursorX > maxUsedX {
			maxUsedX = cursorX
		}
		if box.h > rowH {
			rowH = box.h
		}
	}

	// Arrange isolated nodes in a clean, evenly spaced rectangular grid below connected clusters.
	if len(isolated) > 0 {
		const cellX = 1.65
		const cellY = 1.25
		cols := int(math.Ceil(math.Sqrt(float64(len(isolated)) * 1.9)))
		if cols < 2 {
			cols = 2
		}
		if cols > len(isolated) {
			cols = len(isolated)
		}
		gridW := float64(cols-1) * cellX
		startY := 0.0
		if len(boxes) > 0 {
			startY = cursorY + rowH + padY*1.3
		}
		centerOffsetX := 0.0
		if maxUsedX > 0 {
			centerOffsetX = (maxUsedX - padX - gridW) / 2
		}
		for k, idx := range isolated {
			row := k / cols
			col := k % cols
			rawX[idx] = centerOffsetX + float64(col)*cellX
			rawY[idx] = startY + float64(row)*cellY
		}
	}

	// Normalize X and Y separately with safe minimum spans so the graph utilizes the
	// wide terminal aspect ratio without squashing vertically or distorting small graphs.
	minX, maxX := rawX[0], rawX[0]
	minY, maxY := rawY[0], rawY[0]
	for i := 1; i < n; i++ {
		if rawX[i] < minX {
			minX = rawX[i]
		}
		if rawX[i] > maxX {
			maxX = rawX[i]
		}
		if rawY[i] < minY {
			minY = rawY[i]
		}
		if rawY[i] > maxY {
			maxY = rawY[i]
		}
	}
	cx := (minX + maxX) / 2
	cy := (minY + maxY) / 2
	spanX := maxX - minX
	spanY := maxY - minY

	// For very small graphs (<= 3 nodes) preserve aspect ratio so collinear pairs look natural.
	if n <= 3 {
		scale := math.Max(spanX, spanY)
		if scale < 0.001 {
			scale = 1
		}
		for i, node := range nodes {
			pos[node.ID] = safePoint(((rawX[i]-cx)/(scale/2))*0.75, ((rawY[i]-cy)/(scale/2))*0.75)
		}
		return pos
	}

	if spanX < 1.0 {
		spanX = 1.0
	}
	if spanY < 1.0 {
		spanY = 1.0
	}

	for i, node := range nodes {
		nx := ((rawX[i] - cx) / (spanX / 2)) * 0.90
		ny := ((rawY[i] - cy) / (spanY / 2)) * 0.88
		pos[node.ID] = safePoint(nx, ny)
	}
	return pos
}

func layoutComponent(allNodes []Node, comp []int, globalAdj [][]int) compBox {
	m := len(comp)
	ids := make([]string, m)
	localIdx := make(map[int]int, m)
	for i, gIdx := range comp {
		ids[i] = allNodes[gIdx].ID
		localIdx[gIdx] = i
	}

	xs := make([]float64, m)
	ys := make([]float64, m)

	if m == 2 {
		xs[0], ys[0] = -0.9, 0
		xs[1], ys[1] = 0.9, 0
		return compBox{ids: ids, xs: xs, ys: ys, w: 1.8, h: 0.8}
	}

	// Deterministic circular seed with wide aspect bias (1.35x wider than tall).
	initR := math.Sqrt(float64(m)) * 0.95
	for i, gIdx := range comp {
		angle := 2 * math.Pi * float64(i) / float64(m)
		r := initR
		if allNodes[gIdx].Kind == NodeProject {
			r *= 0.65
		} else if i%2 == 0 {
			r *= 1.08
		}
		xs[i] = math.Cos(angle) * r * 1.35
		ys[i] = math.Sin(angle) * r
	}

	type edgePair struct{ a, b int }
	seen := make(map[edgePair]bool)
	var pairs []edgePair
	for i, gIdx := range comp {
		for _, nb := range globalAdj[gIdx] {
			j, ok := localIdx[nb]
			if !ok || i == j {
				continue
			}
			a, b := i, j
			if a > b {
				a, b = b, a
			}
			ep := edgePair{a, b}
			if !seen[ep] {
				seen[ep] = true
				pairs = append(pairs, ep)
			}
		}
	}

	k := 1.35
	iterations := 150
	if m > 60 {
		iterations = 100
	}
	temp := math.Max(1.0, initR*0.7)
	cooling := temp / float64(iterations+1)

	dx := make([]float64, m)
	dy := make([]float64, m)

	for iter := 0; iter < iterations; iter++ {
		for i := 0; i < m; i++ {
			dx[i], dy[i] = 0, 0
		}

		for i := 0; i < m; i++ {
			for j := i + 1; j < m; j++ {
				vx := xs[i] - xs[j]
				vy := ys[i] - ys[j]
				dist := math.Hypot(vx, vy)
				if dist < 0.01 {
					vx = 0.01 * float64((i-j)%3+1)
					vy = 0.01 * float64((i+j)%3+1)
					dist = math.Hypot(vx, vy)
				}
				force := (k * k) / dist
				// Extra short-range repulsion prevents dense hubs from collapsing onto one cell.
				if dist < k*0.85 {
					force *= 1.8
				}
				fx := (vx / dist) * force
				fy := (vy / dist) * force
				dx[i] += fx
				dy[i] += fy
				dx[j] -= fx
				dy[j] -= fy
			}
		}

		for _, ep := range pairs {
			vx := xs[ep.a] - xs[ep.b]
			vy := ys[ep.a] - ys[ep.b]
			dist := math.Hypot(vx, vy)
			if dist < 0.01 {
				continue
			}
			force := (dist * dist) / (k * 1.4)
			fx := (vx / dist) * force
			fy := (vy / dist) * force
			dx[ep.a] -= fx
			dy[ep.a] -= fy
			dx[ep.b] += fx
			dy[ep.b] += fy
		}

		// Gentle gravity keeps component centered.
		const gravity = 0.08
		for i := 0; i < m; i++ {
			dx[i] -= xs[i] * gravity
			dy[i] -= ys[i] * gravity
		}

		for i := 0; i < m; i++ {
			disp := math.Hypot(dx[i], dy[i])
			if disp > 0 {
				step := math.Min(disp, temp)
				xs[i] += (dx[i] / disp) * step
				ys[i] += (dy[i] / disp) * step
			}
		}

		temp -= cooling
		if temp < 0.02 {
			temp = 0.02
		}
	}

	// Final deterministic overlap-separation pass ensuring minimum spacing between any two nodes.
	const minDist = 0.95
	for pass := 0; pass < 12; pass++ {
		moved := false
		for i := 0; i < m; i++ {
			for j := i + 1; j < m; j++ {
				vx := xs[i] - xs[j]
				vy := ys[i] - ys[j]
				dist := math.Hypot(vx, vy)
				if dist < minDist {
					if dist < 0.001 {
						vx, vy, dist = 0.01, 0.005, 0.0112
					}
					push := (minDist - dist) * 0.52
					px := (vx / dist) * push
					py := (vy / dist) * push
					xs[i] += px
					ys[i] += py
					xs[j] -= px
					ys[j] -= py
					moved = true
				}
			}
		}
		if !moved {
			break
		}
	}

	minX, maxX := xs[0], xs[0]
	minY, maxY := ys[0], ys[0]
	for i := 1; i < m; i++ {
		if xs[i] < minX {
			minX = xs[i]
		}
		if xs[i] > maxX {
			maxX = xs[i]
		}
		if ys[i] < minY {
			minY = ys[i]
		}
		if ys[i] > maxY {
			maxY = ys[i]
		}
	}
	cx := (minX + maxX) / 2
	cy := (minY + maxY) / 2
	for i := 0; i < m; i++ {
		xs[i] -= cx
		ys[i] -= cy
	}
	return compBox{
		ids: ids,
		xs:  xs,
		ys:  ys,
		w:   math.Max(1.0, maxX-minX),
		h:   math.Max(0.8, maxY-minY),
	}
}

func safePoint(x, y float64) Point {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		x = 0
	}
	if math.IsNaN(y) || math.IsInf(y, 0) {
		y = 0
	}
	return Point{X: x, Y: y}
}
