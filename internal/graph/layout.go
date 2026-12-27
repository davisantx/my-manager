package graph

import (
	"math"
)

// Point stores normalized 2D coordinates in [-1, 1].
type Point struct {
	X float64
	Y float64
}

// ComputeLayout computes a deterministic 2D force-directed layout (Fruchterman-Reingold).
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

	idxByID := make(map[string]int, n)
	xs := make([]float64, n)
	ys := make([]float64, n)

	// Deterministic circular initialization with slight golden-angle radius jitter to break symmetry.
	for i, node := range nodes {
		idxByID[node.ID] = i
		angle := 2 * math.Pi * float64(i) / float64(n)
		radius := 0.85
		if node.Kind == NodeProject {
			radius = 0.55
		} else if i%2 == 0 {
			radius = 1.0
		}
		xs[i] = math.Cos(angle) * radius
		ys[i] = math.Sin(angle) * radius
	}

	// Build undirected deduplicated edge index list for layout stability.
	type pair struct{ a, b int }
	edgeSeen := make(map[pair]bool)
	var pairs []pair
	for _, e := range g.Edges() {
		a, okA := idxByID[e.From]
		b, okB := idxByID[e.To]
		if !okA || !okB || a == b {
			continue
		}
		if a > b {
			a, b = b, a
		}
		p := pair{a, b}
		if !edgeSeen[p] {
			edgeSeen[p] = true
			pairs = append(pairs, p)
		}
	}

	area := 4.0
	k := math.Sqrt(area / float64(n))
	if k < 0.25 {
		k = 0.25
	}

	iterations := 140
	if n > 80 {
		iterations = 90
	}
	temp := 0.6
	cooling := temp / float64(iterations+1)

	dx := make([]float64, n)
	dy := make([]float64, n)

	for iter := 0; iter < iterations; iter++ {
		for i := 0; i < n; i++ {
			dx[i] = 0
			dy[i] = 0
		}

		// Repulsive forces between all node pairs.
		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				vx := xs[i] - xs[j]
				vy := ys[i] - ys[j]
				dist := math.Hypot(vx, vy)
				if dist < 0.001 {
					// Deterministic tiny nudge.
					vx = 0.001 * float64((i-j)%3+1)
					vy = 0.001 * float64((i+j)%3+1)
					dist = math.Hypot(vx, vy)
				}
				force := (k * k) / dist
				fx := (vx / dist) * force
				fy := (vy / dist) * force
				dx[i] += fx
				dy[i] += fy
				dx[j] -= fx
				dy[j] -= fy
			}
		}

		// Attractive forces along edges.
		for _, p := range pairs {
			vx := xs[p.a] - xs[p.b]
			vy := ys[p.a] - ys[p.b]
			dist := math.Hypot(vx, vy)
			if dist < 0.001 {
				continue
			}
			force := (dist * dist) / k
			fx := (vx / dist) * force
			fy := (vy / dist) * force
			dx[p.a] -= fx
			dy[p.a] -= fy
			dx[p.b] += fx
			dy[p.b] += fy
		}

		// Mild central gravity keeps disconnected components tidy.
		const gravity = 0.14
		for i := 0; i < n; i++ {
			dx[i] -= xs[i] * gravity
			dy[i] -= ys[i] * gravity
		}

		// Apply capped displacements.
		for i := 0; i < n; i++ {
			disp := math.Hypot(dx[i], dy[i])
			if disp > 0 {
				step := math.Min(disp, temp)
				xs[i] += (dx[i] / disp) * step
				ys[i] += (dy[i] / disp) * step
			}
		}

		temp -= cooling
		if temp < 0.01 {
			temp = 0.01
		}
	}

	// Normalize coordinates into [-0.9, 0.9] preserving aspect ratio.
	minX, maxX := xs[0], xs[0]
	minY, maxY := ys[0], ys[0]
	for i := 1; i < n; i++ {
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
	spanX := maxX - minX
	spanY := maxY - minY
	scale := math.Max(spanX, spanY)
	if scale < 0.001 {
		scale = 1
	}

	for i, node := range nodes {
		nx := ((xs[i] - cx) / (scale / 2)) * 0.88
		ny := ((ys[i] - cy) / (scale / 2)) * 0.88
		if math.IsNaN(nx) || math.IsInf(nx, 0) {
			nx = 0
		}
		if math.IsNaN(ny) || math.IsInf(ny, 0) {
			ny = 0
		}
		pos[node.ID] = Point{X: nx, Y: ny}
	}

	return pos
}
