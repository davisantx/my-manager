package graph

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/davisantx/my-manager/internal/domain"
	"github.com/davisantx/my-manager/internal/store"
)

// NodeKind distinguishes note nodes from project nodes in the unified graph.
type NodeKind string

const (
	NodeNote    NodeKind = "note"
	NodeProject NodeKind = "project"
)

// EdgeKind classifies how two entities are connected.
type EdgeKind string

const (
	EdgeWikilink     EdgeKind = "wikilink"
	EdgeMarkdownLink EdgeKind = "mdlink"
	EdgeManual       EdgeKind = "manual"
	EdgeProject      EdgeKind = "project"
)

// Node represents a note or project vertex in the relation graph.
type Node struct {
	ID         string
	Kind       NodeKind
	Label      string
	Subtitle   string
	EntityID   string // Note.ID (canonical path) or Project.ID
	Tags       []string
	Degree     int
	OutDegree  int
	InDegree   int
}

// Edge represents a directed connection between two nodes.
type Edge struct {
	From string
	To   string
	Kind EdgeKind
}

// RelationTreeItem represents a cycle-safe node in an expandable Obsidian-style relations tree.
type RelationTreeItem struct {
	Key      string
	Label    string
	NodeID   string
	NodeKind NodeKind
	EdgeKind EdgeKind
	IsGroup  bool
	Children []*RelationTreeItem
}

// Graph holds the unified network of notes and projects.
type Graph struct {
	nodes    map[string]Node
	order    []string
	edges    []Edge
	outgoing map[string][]Edge
	incoming map[string][]Edge
}

// NoteNodeID builds the graph node ID for a canonical note path.
func NoteNodeID(notePath string) string {
	return "note:" + store.CanonicalPath(notePath)
}

// ProjectNodeID builds the graph node ID for a project ID.
func ProjectNodeID(projectID string) string {
	return "project:" + projectID
}

// Build constructs a unified graph from indexed projects and notes.
func Build(projects []domain.Project, notes []domain.Note) *Graph {
	g := &Graph{
		nodes:    make(map[string]Node, len(projects)+len(notes)),
		outgoing: make(map[string][]Edge),
		incoming: make(map[string][]Edge),
	}

	// Lookup indices for resolving [[wikilinks]] and relative Markdown links.
	byCanonPath := make(map[string]string, len(notes))
	byRelNoExt := make(map[string]string, len(notes))
	byBaseNoExt := make(map[string]string, len(notes))
	byTitle := make(map[string]string, len(notes))
	bySlug := make(map[string]string, len(notes))

	for _, p := range projects {
		id := ProjectNodeID(p.ID)
		g.nodes[id] = Node{
			ID:       id,
			Kind:     NodeProject,
			Label:    p.Name,
			Subtitle: store.ContractHome(p.Path),
			EntityID: p.ID,
			Tags:     p.Tags,
		}
	}

	for _, n := range notes {
		id := NoteNodeID(n.Path)
		g.nodes[id] = Node{
			ID:       id,
			Kind:     NodeNote,
			Label:    n.Title,
			Subtitle: n.RelPath,
			EntityID: n.ID,
			Tags:     n.Tags,
		}

		canon := store.CanonicalPath(n.Path)
		byCanonPath[canon] = id

		relNoExt := strings.ToLower(stripExt(filepath.ToSlash(n.RelPath)))
		if relNoExt != "" {
			byRelNoExt[relNoExt] = id
		}
		baseNoExt := strings.ToLower(stripExt(filepath.Base(n.Path)))
		if baseNoExt != "" {
			if _, exists := byBaseNoExt[baseNoExt]; !exists {
				byBaseNoExt[baseNoExt] = id
			}
		}
		lowerTitle := strings.ToLower(strings.TrimSpace(n.Title))
		if lowerTitle != "" {
			if _, exists := byTitle[lowerTitle]; !exists {
				byTitle[lowerTitle] = id
			}
		}
		slug := domain.Slugify(n.Title)
		if _, exists := bySlug[slug]; !exists {
			bySlug[slug] = id
		}
	}

	resolveNoteTarget := func(fromNote domain.Note, rawTarget string) (string, bool) {
		rawTarget = strings.TrimSpace(rawTarget)
		if rawTarget == "" {
			return "", false
		}
		// 1. Direct canonical path (e.g. ManualRelated stored as absolute path).
		if filepath.IsAbs(rawTarget) || strings.HasPrefix(rawTarget, "~/") {
			if id, ok := byCanonPath[store.CanonicalPath(rawTarget)]; ok {
				return id, true
			}
		}
		// 2. Relative path from the source note directory.
		relCandidate := store.CanonicalPath(filepath.Join(filepath.Dir(fromNote.Path), rawTarget))
		if id, ok := byCanonPath[relCandidate]; ok {
			return id, true
		}
		if !strings.HasSuffix(strings.ToLower(relCandidate), ".md") {
			if id, ok := byCanonPath[relCandidate+".md"]; ok {
				return id, true
			}
		}
		// 3. Relative path within source without extension.
		cleanSlash := strings.ToLower(stripExt(filepath.ToSlash(strings.TrimPrefix(rawTarget, "./"))))
		if id, ok := byRelNoExt[cleanSlash]; ok {
			return id, true
		}
		// 4. Basename without extension.
		base := strings.ToLower(stripExt(filepath.Base(rawTarget)))
		if id, ok := byBaseNoExt[base]; ok {
			return id, true
		}
		// 5. Exact title or slug match.
		if id, ok := byTitle[strings.ToLower(rawTarget)]; ok {
			return id, true
		}
		if id, ok := bySlug[domain.Slugify(rawTarget)]; ok {
			return id, true
		}
		return "", false
	}

	edgeSeen := make(map[string]struct{})
	addEdge := func(from, to string, kind EdgeKind) {
		if from == "" || to == "" || from == to {
			return
		}
		if _, ok := g.nodes[from]; !ok {
			return
		}
		if _, ok := g.nodes[to]; !ok {
			return
		}
		key := from + "->" + to + ":" + string(kind)
		if _, dup := edgeSeen[key]; dup {
			return
		}
		edgeSeen[key] = struct{}{}
		e := Edge{From: from, To: to, Kind: kind}
		g.edges = append(g.edges, e)
		g.outgoing[from] = append(g.outgoing[from], e)
		g.incoming[to] = append(g.incoming[to], e)
	}

	for _, n := range notes {
		fromID := NoteNodeID(n.Path)

		for _, wl := range n.Wikilinks {
			if targetID, ok := resolveNoteTarget(n, wl.Target); ok {
				addEdge(fromID, targetID, EdgeWikilink)
			}
		}
		for _, mdTarget := range n.MarkdownLinks {
			if targetID, ok := resolveNoteTarget(n, mdTarget); ok {
				addEdge(fromID, targetID, EdgeMarkdownLink)
			}
		}
		for _, rel := range n.ManualRelated {
			if targetID, ok := resolveNoteTarget(n, rel); ok {
				addEdge(fromID, targetID, EdgeManual)
			}
		}
		for _, pid := range n.ProjectIDs {
			projNode := ProjectNodeID(pid)
			addEdge(fromID, projNode, EdgeProject)
		}
	}

	g.finalize()
	return g
}

func (g *Graph) finalize() {
	g.order = make([]string, 0, len(g.nodes))
	for id, node := range g.nodes {
		node.OutDegree = len(g.outgoing[id])
		node.InDegree = len(g.incoming[id])
		node.Degree = node.OutDegree + node.InDegree
		g.nodes[id] = node
		g.order = append(g.order, id)
	}

	sort.Slice(g.order, func(i, j int) bool {
		a, b := g.nodes[g.order[i]], g.nodes[g.order[j]]
		if a.Kind != b.Kind {
			return a.Kind == NodeProject
		}
		la, lb := strings.ToLower(a.Label), strings.ToLower(b.Label)
		if la != lb {
			return la < lb
		}
		return a.ID < b.ID
	})

	sortEdges := func(es []Edge) {
		sort.Slice(es, func(i, j int) bool {
			if es[i].From != es[j].From {
				return es[i].From < es[j].From
			}
			if es[i].To != es[j].To {
				return es[i].To < es[j].To
			}
			return es[i].Kind < es[j].Kind
		})
	}
	sortEdges(g.edges)
	for id := range g.outgoing {
		sortEdges(g.outgoing[id])
	}
	for id := range g.incoming {
		sortEdges(g.incoming[id])
	}
}

// Node looks up a node by ID.
func (g *Graph) Node(id string) (Node, bool) {
	n, ok := g.nodes[id]
	return n, ok
}

// Nodes returns all graph nodes in deterministic display order.
func (g *Graph) Nodes() []Node {
	out := make([]Node, 0, len(g.order))
	for _, id := range g.order {
		out = append(out, g.nodes[id])
	}
	return out
}

// Edges returns all edges in deterministic order.
func (g *Graph) Edges() []Edge {
	out := make([]Edge, len(g.edges))
	copy(out, g.edges)
	return out
}

// Outgoing returns all edges originating at nodeID.
func (g *Graph) Outgoing(nodeID string) []Edge {
	es := g.outgoing[nodeID]
	out := make([]Edge, len(es))
	copy(out, es)
	return out
}

// Incoming returns all edges pointing to nodeID (backlinks).
func (g *Graph) Incoming(nodeID string) []Edge {
	es := g.incoming[nodeID]
	out := make([]Edge, len(es))
	copy(out, es)
	return out
}

// Neighbors returns the set of all directly adjacent node IDs (both directions).
func (g *Graph) Neighbors(nodeID string) map[string]bool {
	res := make(map[string]bool)
	for _, e := range g.outgoing[nodeID] {
		res[e.To] = true
	}
	for _, e := range g.incoming[nodeID] {
		res[e.From] = true
	}
	return res
}

// ProjectNotes returns all note nodes linked to the given project ID.
func (g *Graph) ProjectNotes(projectID string) []Node {
	pid := ProjectNodeID(projectID)
	seen := make(map[string]bool)
	var out []Node
	for _, e := range g.incoming[pid] {
		if !seen[e.From] {
			if n, ok := g.nodes[e.From]; ok && n.Kind == NodeNote {
				seen[e.From] = true
				out = append(out, n)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Label) < strings.ToLower(out[j].Label)
	})
	return out
}

// NoteProjects returns all project nodes linked to the given note canonical path.
func (g *Graph) NoteProjects(notePath string) []Node {
	nid := NoteNodeID(notePath)
	seen := make(map[string]bool)
	var out []Node
	for _, e := range g.outgoing[nid] {
		if e.Kind == EdgeProject && !seen[e.To] {
			if n, ok := g.nodes[e.To]; ok && n.Kind == NodeProject {
				seen[e.To] = true
				out = append(out, n)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Label) < strings.ToLower(out[j].Label)
	})
	return out
}

// Filtered returns a copy of the graph optionally excluding project nodes.
func (g *Graph) Filtered(includeProjects bool) *Graph {
	return g.FilteredWithOptions(includeProjects, true)
}

// FilteredWithOptions returns a copy of the graph filtering projects and/or isolated (orphan) nodes.
// If hiding orphans would leave the graph completely empty, all nodes are kept so the view stays useful.
func (g *Graph) FilteredWithOptions(includeProjects, includeOrphans bool) *Graph {
	if includeProjects && includeOrphans {
		return g
	}
	sub := &Graph{
		nodes:    make(map[string]Node),
		outgoing: make(map[string][]Edge),
		incoming: make(map[string][]Edge),
	}
	for id, n := range g.nodes {
		if !includeProjects && n.Kind == NodeProject {
			continue
		}
		sub.nodes[id] = n
	}
	for _, e := range g.edges {
		if _, ok1 := sub.nodes[e.From]; !ok1 {
			continue
		}
		if _, ok2 := sub.nodes[e.To]; !ok2 {
			continue
		}
		sub.edges = append(sub.edges, e)
		sub.outgoing[e.From] = append(sub.outgoing[e.From], e)
		sub.incoming[e.To] = append(sub.incoming[e.To], e)
	}
	sub.finalize()

	if !includeOrphans && len(sub.edges) > 0 {
		connected := &Graph{
			nodes:    make(map[string]Node),
			outgoing: make(map[string][]Edge),
			incoming: make(map[string][]Edge),
		}
		for id, n := range sub.nodes {
			if n.Degree > 0 {
				connected.nodes[id] = n
			}
		}
		for _, e := range sub.edges {
			if _, ok1 := connected.nodes[e.From]; !ok1 {
				continue
			}
			if _, ok2 := connected.nodes[e.To]; !ok2 {
				continue
			}
			connected.edges = append(connected.edges, e)
			connected.outgoing[e.From] = append(connected.outgoing[e.From], e)
			connected.incoming[e.To] = append(connected.incoming[e.To], e)
		}
		connected.finalize()
		return connected
	}
	return sub
}

// OrphanCount returns how many nodes currently have zero edges.
func (g *Graph) OrphanCount() int {
	count := 0
	for _, n := range g.nodes {
		if n.Degree == 0 {
			count++
		}
	}
	return count
}

// Subgraph extracts the local neighborhood around centerID up to maxDepth hops.
func (g *Graph) Subgraph(centerID string, maxDepth int, includeProjects bool) *Graph {
	base := g.Filtered(includeProjects)
	if _, ok := base.nodes[centerID]; !ok {
		return base
	}
	if maxDepth < 1 {
		maxDepth = 1
	}

	included := map[string]bool{centerID: true}
	frontier := []string{centerID}
	for d := 0; d < maxDepth && len(frontier) > 0; d++ {
		var next []string
		for _, cur := range frontier {
			for nb := range base.Neighbors(cur) {
				if !included[nb] {
					included[nb] = true
					next = append(next, nb)
				}
			}
		}
		frontier = next
	}

	sub := &Graph{
		nodes:    make(map[string]Node, len(included)),
		outgoing: make(map[string][]Edge),
		incoming: make(map[string][]Edge),
	}
	for id := range included {
		sub.nodes[id] = base.nodes[id]
	}
	for _, e := range base.edges {
		if included[e.From] && included[e.To] {
			sub.edges = append(sub.edges, e)
			sub.outgoing[e.From] = append(sub.outgoing[e.From], e)
			sub.incoming[e.To] = append(sub.incoming[e.To], e)
		}
	}
	sub.finalize()
	return sub
}

// RelationTree creates an Obsidian-style grouped and cycle-safe relation tree rooted at rootID.
func (g *Graph) RelationTree(rootID string, maxDepth int) []*RelationTreeItem {
	root, ok := g.nodes[rootID]
	if !ok {
		return nil
	}
	if maxDepth < 1 {
		maxDepth = 2
	}

	var groups []*RelationTreeItem

	if root.Kind == NodeProject {
		var noteChildren []*RelationTreeItem
		for _, e := range g.incoming[rootID] {
			if n, ok := g.nodes[e.From]; ok {
				visited := map[string]bool{rootID: true, n.ID: true}
				noteChildren = append(noteChildren, g.buildBranch("proj", n, e.Kind, 1, maxDepth, visited))
			}
		}
		if len(noteChildren) > 0 {
			groups = append(groups, &RelationTreeItem{
				Key:      "group:proj-notes:" + rootID,
				Label:    "Notas Vinculadas",
				IsGroup:  true,
				Children: noteChildren,
			})
		}
		return groups
	}

	// Note root: group by Outgoing links, Backlinks, and Linked Projects.
	var outChildren, inChildren, projChildren []*RelationTreeItem
	seenOut := map[string]bool{}
	seenProj := map[string]bool{}
	for _, e := range g.outgoing[rootID] {
		n, ok := g.nodes[e.To]
		if !ok {
			continue
		}
		if e.Kind == EdgeProject || n.Kind == NodeProject {
			if !seenProj[n.ID] {
				seenProj[n.ID] = true
				projChildren = append(projChildren, &RelationTreeItem{
					Key:      "proj:" + rootID + ":" + n.ID,
					Label:    n.Label,
					NodeID:   n.ID,
					NodeKind: n.Kind,
					EdgeKind: e.Kind,
				})
			}
			continue
		}
		if !seenOut[n.ID] {
			seenOut[n.ID] = true
			visited := map[string]bool{rootID: true, n.ID: true}
			outChildren = append(outChildren, g.buildBranch("out", n, e.Kind, 1, maxDepth, visited))
		}
	}

	seenIn := map[string]bool{}
	for _, e := range g.incoming[rootID] {
		n, ok := g.nodes[e.From]
		if !ok || seenIn[n.ID] {
			continue
		}
		seenIn[n.ID] = true
		visited := map[string]bool{rootID: true, n.ID: true}
		inChildren = append(inChildren, g.buildBranch("in", n, e.Kind, 1, maxDepth, visited))
	}

	if len(outChildren) > 0 {
		groups = append(groups, &RelationTreeItem{
			Key:      "group:out:" + rootID,
			Label:    "Links (Outgoing)",
			IsGroup:  true,
			Children: outChildren,
		})
	}
	if len(inChildren) > 0 {
		groups = append(groups, &RelationTreeItem{
			Key:      "group:in:" + rootID,
			Label:    "Backlinks",
			IsGroup:  true,
			Children: inChildren,
		})
	}
	if len(projChildren) > 0 {
		groups = append(groups, &RelationTreeItem{
			Key:      "group:projects:" + rootID,
			Label:    "Projetos",
			IsGroup:  true,
			Children: projChildren,
		})
	}
	return groups
}

func (g *Graph) buildBranch(prefix string, node Node, edgeKind EdgeKind, depth, maxDepth int, visited map[string]bool) *RelationTreeItem {
	item := &RelationTreeItem{
		Key:      prefix + ":" + node.ID,
		Label:    node.Label,
		NodeID:   node.ID,
		NodeKind: node.Kind,
		EdgeKind: edgeKind,
	}
	if depth >= maxDepth {
		return item
	}

	seenChild := map[string]bool{}
	addNeighbor := func(nbID string, ek EdgeKind) {
		if visited[nbID] || seenChild[nbID] {
			return
		}
		nb, ok := g.nodes[nbID]
		if !ok {
			return
		}
		seenChild[nbID] = true
		nextVisited := make(map[string]bool, len(visited)+1)
		for k, v := range visited {
			nextVisited[k] = v
		}
		nextVisited[nbID] = true
		item.Children = append(item.Children, g.buildBranch(prefix+"/"+node.ID, nb, ek, depth+1, maxDepth, nextVisited))
	}

	for _, e := range g.outgoing[node.ID] {
		addNeighbor(e.To, e.Kind)
	}
	for _, e := range g.incoming[node.ID] {
		addNeighbor(e.From, e.Kind)
	}
	return item
}

func stripExt(p string) string {
	ext := filepath.Ext(p)
	if ext == "" {
		return p
	}
	return strings.TrimSuffix(p, ext)
}
