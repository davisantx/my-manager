package notes

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/davisantx/my-manager/internal/domain"
	"github.com/davisantx/my-manager/internal/logging"
	"github.com/davisantx/my-manager/internal/store"
)

// TreeNode represents a folder or note file inside the Obsidian-style file tree.
type TreeNode struct {
	Name     string
	Path     string // canonical path for notes, or folder key for dirs
	IsDir    bool
	NoteID   string
	Children []*TreeNode
}

var ignoredDirs = map[string]bool{
	".git":         true,
	".obsidian":    true,
	".trash":       true,
	"node_modules": true,
	"vendor":       true,
	"target":       true,
	".venv":        true,
	"venv":         true,
	"dist":         true,
	"build":        true,
}

// ScanWorkspace indexes all Markdown notes referenced by NoteSources and Project.NotePaths.
func ScanWorkspace(cfg domain.WorkspaceConfig) ([]domain.Note, []*TreeNode, error) {
	seen := make(map[string]struct{})
	var notes []domain.Note
	var roots []*TreeNode

	// Index project lookup maps for resolving frontmatter project references and containment.
	projectByID := make(map[string]domain.Project, len(cfg.Projects))
	projectByName := make(map[string]string, len(cfg.Projects))
	projectDirs := make(map[string]string, len(cfg.Projects))
	explicitProjectNotes := make(map[string][]string)

	for _, p := range cfg.Projects {
		projectByID[p.ID] = p
		projectByName[strings.ToLower(strings.TrimSpace(p.Name))] = p.ID
		projectByName[strings.ToLower(strings.TrimSpace(p.ID))] = p.ID
		if pDir := store.CanonicalPath(p.Path); pDir != "" {
			projectDirs[p.ID] = pDir
		}
		for _, np := range p.NotePaths {
			canon := store.CanonicalPath(np)
			if canon != "" {
				explicitProjectNotes[canon] = append(explicitProjectNotes[canon], p.ID)
			}
		}
	}

	addNoteFile := func(filePath, relPath, sourceName, sourceRoot string) *domain.Note {
		canon := store.CanonicalPath(filePath)
		if canon == "" {
			return nil
		}
		if _, exists := seen[canon]; exists {
			return nil
		}
		info, err := os.Stat(canon)
		if err != nil || info.IsDir() {
			if err != nil {
				logging.Warn("failed to stat note file", "path", canon, "err", err)
			}
			return nil
		}
		raw, err := os.ReadFile(canon)
		if err != nil {
			logging.Warn("failed to read note file", "path", canon, "err", err)
			return nil
		}

		note := Parse(canon, relPath, sourceName, sourceRoot, string(raw), info.ModTime())
		mergeNoteMetadata(&note, cfg, projectByID, projectByName, projectDirs, explicitProjectNotes)

		seen[canon] = struct{}{}
		notes = append(notes, note)
		return &notes[len(notes)-1]
	}

	for _, src := range cfg.NoteSources {
		srcPath := store.CanonicalPath(src.Path)
		if srcPath == "" {
			continue
		}
		info, err := os.Stat(srcPath)
		if err != nil {
			logging.Warn("note source path not accessible", "path", srcPath, "err", err)
			continue
		}
		srcName := strings.TrimSpace(src.Name)
		if srcName == "" {
			srcName = filepath.Base(srcPath)
		}

		if !info.IsDir() {
			if isMarkdownFile(srcPath) {
				if n := addNoteFile(srcPath, filepath.Base(srcPath), srcName, filepath.Dir(srcPath)); n != nil {
					roots = append(roots, &TreeNode{
						Name:   filepath.Base(srcPath),
						Path:   n.Path,
						IsDir:  false,
						NoteID: n.ID,
					})
				}
			}
			continue
		}

		rootNode := &TreeNode{
			Name:  srcName,
			Path:  srcPath,
			IsDir: true,
		}
		dirNodes := map[string]*TreeNode{
			".": rootNode,
		}

		ensureDirNode := func(relDir string) *TreeNode {
			relDir = filepath.ToSlash(filepath.Clean(relDir))
			if relDir == "" || relDir == "." {
				return rootNode
			}
			if existing, ok := dirNodes[relDir]; ok {
				return existing
			}
			parts := strings.Split(relDir, "/")
			curRel := ""
			parent := rootNode
			for _, part := range parts {
				if curRel == "" {
					curRel = part
				} else {
					curRel = curRel + "/" + part
				}
				if existing, ok := dirNodes[curRel]; ok {
					parent = existing
					continue
				}
				node := &TreeNode{
					Name:  part,
					Path:  filepath.Join(srcPath, filepath.FromSlash(curRel)),
					IsDir: true,
				}
				parent.Children = append(parent.Children, node)
				dirNodes[curRel] = node
				parent = node
			}
			return parent
		}

		_ = filepath.WalkDir(srcPath, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.IsDir() {
				if p == srcPath {
					return nil
				}
				name := d.Name()
				if ignoredDirs[name] || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				if !src.Recursive {
					return filepath.SkipDir
				}
				return nil
			}
			if !isMarkdownFile(p) {
				return nil
			}
			rel, err := filepath.Rel(srcPath, p)
			if err != nil {
				rel = filepath.Base(p)
			}
			if n := addNoteFile(p, rel, srcName, srcPath); n != nil {
				parentDir := ensureDirNode(filepath.Dir(rel))
				parentDir.Children = append(parentDir.Children, &TreeNode{
					Name:   filepath.Base(p),
					Path:   n.Path,
					IsDir:  false,
					NoteID: n.ID,
				})
			}
			return nil
		})

		sortTree(rootNode)
		roots = append(roots, rootNode)
	}

	// Index standalone notes explicitly linked to projects that are outside NoteSources.
	var projectOnlyNodes []*TreeNode
	for _, p := range cfg.Projects {
		for _, np := range p.NotePaths {
			canon := store.CanonicalPath(np)
			if canon == "" {
				continue
			}
			if _, ok := seen[canon]; ok {
				continue
			}
			if n := addNoteFile(canon, filepath.Base(canon), "Projetos", filepath.Dir(canon)); n != nil {
				projectOnlyNodes = append(projectOnlyNodes, &TreeNode{
					Name:   filepath.Base(canon),
					Path:   n.Path,
					IsDir:  false,
					NoteID: n.ID,
				})
			}
		}
	}
	if len(projectOnlyNodes) > 0 {
		extraRoot := &TreeNode{
			Name:     "Vinculadas a Projetos",
			Path:     "__project_notes__",
			IsDir:    true,
			Children: projectOnlyNodes,
		}
		sortTree(extraRoot)
		roots = append(roots, extraRoot)
	}

	sort.Slice(notes, func(i, j int) bool {
		if notes[i].SourceName != notes[j].SourceName {
			return notes[i].SourceName < notes[j].SourceName
		}
		return strings.ToLower(notes[i].RelPath) < strings.ToLower(notes[j].RelPath)
	})

	return notes, roots, nil
}

func mergeNoteMetadata(
	note *domain.Note,
	cfg domain.WorkspaceConfig,
	projectByID map[string]domain.Project,
	projectByName map[string]string,
	projectDirs map[string]string,
	explicitProjectNotes map[string][]string,
) {
	meta := cfg.NoteMeta[note.Path]

	// Merge tags.
	note.Tags = domain.DedupeStrings(append(note.Tags, meta.Tags...))

	// Merge links without duplicating exact URL+Label pairs.
	seenLinks := make(map[string]struct{}, len(note.Links))
	for _, l := range note.Links {
		seenLinks[l.Label+"|"+l.URL] = struct{}{}
	}
	for _, l := range meta.Links {
		key := l.Label + "|" + l.URL
		if _, ok := seenLinks[key]; !ok {
			note.Links = append(note.Links, l)
			seenLinks[key] = struct{}{}
		}
	}

	// Merge commands without duplicating by ID.
	seenCmds := make(map[string]struct{}, len(note.Commands))
	for _, c := range note.Commands {
		seenCmds[c.ID] = struct{}{}
	}
	for _, c := range meta.Commands {
		if _, ok := seenCmds[c.ID]; !ok {
			note.Commands = append(note.Commands, c)
			seenCmds[c.ID] = struct{}{}
		}
	}

	// Merge manual relations.
	note.ManualRelated = domain.DedupeStrings(append(note.ManualRelated, meta.Related...))

	// Resolve and merge project IDs.
	var resolvedProjects []string
	for _, rawRef := range note.ProjectIDs {
		if _, ok := projectByID[rawRef]; ok {
			resolvedProjects = append(resolvedProjects, rawRef)
		} else if pid, ok := projectByName[strings.ToLower(strings.TrimSpace(rawRef))]; ok {
			resolvedProjects = append(resolvedProjects, pid)
		}
	}
	for _, pid := range meta.ProjectIDs {
		if _, ok := projectByID[pid]; ok {
			resolvedProjects = append(resolvedProjects, pid)
		}
	}
	for _, pid := range explicitProjectNotes[note.Path] {
		resolvedProjects = append(resolvedProjects, pid)
	}
	// Automatic containment detection: if note lives inside a referenced project directory.
	for pid, pDir := range projectDirs {
		prefix := pDir + string(os.PathSeparator)
		if strings.HasPrefix(note.Path, prefix) {
			resolvedProjects = append(resolvedProjects, pid)
		}
	}
	note.ProjectIDs = domain.DedupeStrings(resolvedProjects)
}

func isMarkdownFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".md" || ext == ".markdown"
}

func sortTree(node *TreeNode) {
	sort.Slice(node.Children, func(i, j int) bool {
		if node.Children[i].IsDir != node.Children[j].IsDir {
			return node.Children[i].IsDir
		}
		return strings.ToLower(node.Children[i].Name) < strings.ToLower(node.Children[j].Name)
	})
	for _, ch := range node.Children {
		if ch.IsDir {
			sortTree(ch)
		}
	}
}
