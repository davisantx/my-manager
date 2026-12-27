package domain

import (
	"strings"
	"time"
	"unicode"
)

// CommandMode defines how a custom command is executed from the TUI.
type CommandMode string

const (
	CommandModeDetached CommandMode = "detached"
	CommandModePanel    CommandMode = "panel"
)

// CommandScope defines which entity types a global command applies to.
type CommandScope string

const (
	ScopeAny     CommandScope = "any"
	ScopeProject CommandScope = "project"
	ScopeNote    CommandScope = "note"
	ScopeFile    CommandScope = "file"
)

// Command represents a user-defined command attached globally, to a project, or to a note.
type Command struct {
	ID          string       `yaml:"id"`
	Name        string       `yaml:"name"`
	Run         string       `yaml:"run"`
	Mode        CommandMode  `yaml:"mode"`
	Scope       CommandScope `yaml:"scope,omitempty"`
	WorkDir     string       `yaml:"workdir,omitempty"`
	Description string       `yaml:"description,omitempty"`
}

// AppliesTo reports whether the command can run for the given entity scope.
func (c Command) AppliesTo(scope CommandScope) bool {
	if c.Scope == "" || c.Scope == ScopeAny || scope == ScopeAny {
		return true
	}
	return c.Scope == scope
}

// Link represents a metadata hyperlink (URL or local file/directory reference).
type Link struct {
	Label string `yaml:"label"`
	URL   string `yaml:"url"`
	Kind  string `yaml:"kind,omitempty"`
}

// Project represents a local programming project referenced by path.
type Project struct {
	ID          string    `yaml:"id"`
	Name        string    `yaml:"name"`
	Path        string    `yaml:"path"`
	Description string    `yaml:"description,omitempty"`
	Tags        []string  `yaml:"tags,omitempty"`
	Links       []Link    `yaml:"links,omitempty"`
	Commands    []Command `yaml:"commands,omitempty"`
	NotePaths   []string  `yaml:"note_paths,omitempty"`
}

// NoteSource references a local directory or individual Markdown file containing notes.
type NoteSource struct {
	Name      string `yaml:"name,omitempty"`
	Path      string `yaml:"path"`
	Recursive bool   `yaml:"recursive"`
}

// NoteMeta stores sidecar metadata for a local note without mutating the .md file.
type NoteMeta struct {
	Links      []Link    `yaml:"links,omitempty"`
	Commands   []Command `yaml:"commands,omitempty"`
	ProjectIDs []string  `yaml:"project_ids,omitempty"`
	Related    []string  `yaml:"related,omitempty"`
	Tags       []string  `yaml:"tags,omitempty"`
}

// Settings holds user preferences for external tools and UI behavior.
type Settings struct {
	Editor     string `yaml:"editor,omitempty"`
	Opener     string `yaml:"opener,omitempty"`
	ShowHidden bool   `yaml:"show_hidden,omitempty"`
}

// WorkspaceConfig is the root YAML schema saved under ~/.config/my-manager/workspace.yaml.
type WorkspaceConfig struct {
	Version        int                 `yaml:"version"`
	Settings       Settings            `yaml:"settings"`
	Projects       []Project           `yaml:"projects"`
	NoteSources    []NoteSource        `yaml:"note_sources"`
	NoteMeta       map[string]NoteMeta `yaml:"note_meta,omitempty"`
	GlobalCommands []Command           `yaml:"global_commands"`
}

// Clone returns a deep copy of WorkspaceConfig safe to pass across goroutines.
func (w WorkspaceConfig) Clone() WorkspaceConfig {
	out := WorkspaceConfig{
		Version:  w.Version,
		Settings: w.Settings,
	}
	if len(w.Projects) > 0 {
		out.Projects = make([]Project, len(w.Projects))
		for i, p := range w.Projects {
			cp := p
			cp.Tags = append([]string(nil), p.Tags...)
			cp.Links = append([]Link(nil), p.Links...)
			cp.Commands = append([]Command(nil), p.Commands...)
			cp.NotePaths = append([]string(nil), p.NotePaths...)
			out.Projects[i] = cp
		}
	}
	if len(w.NoteSources) > 0 {
		out.NoteSources = append([]NoteSource(nil), w.NoteSources...)
	}
	if len(w.NoteMeta) > 0 {
		out.NoteMeta = make(map[string]NoteMeta, len(w.NoteMeta))
		for k, m := range w.NoteMeta {
			out.NoteMeta[k] = NoteMeta{
				Links:      append([]Link(nil), m.Links...),
				Commands:   append([]Command(nil), m.Commands...),
				ProjectIDs: append([]string(nil), m.ProjectIDs...),
				Related:    append([]string(nil), m.Related...),
				Tags:       append([]string(nil), m.Tags...),
			}
		}
	} else {
		out.NoteMeta = map[string]NoteMeta{}
	}
	if len(w.GlobalCommands) > 0 {
		out.GlobalCommands = append([]Command(nil), w.GlobalCommands...)
	}
	return out
}

// WikiLink represents an Obsidian-style [[target|alias]] or [[target#heading]] reference.
type WikiLink struct {
	Raw     string
	Target  string
	Heading string
	Alias   string
}

// Note is the runtime representation of an indexed local Markdown note.
type Note struct {
	ID             string
	Path           string // canonical absolute path
	RelPath        string // path relative to its NoteSource root
	SourceName     string
	SourcePath     string
	Title          string
	Content        string // raw file contents
	Body           string // markdown body without YAML frontmatter
	Tags           []string
	Links          []Link
	Commands       []Command
	Wikilinks      []WikiLink
	MarkdownLinks  []string // resolved or relative .md targets from [text](path.md)
	ProjectIDs     []string // linked project IDs (from frontmatter, note_meta, project.note_paths, or containment)
	ManualRelated  []string // explicit note-to-note references from frontmatter / note_meta
	ModTime        time.Time
	HasFrontmatter bool
}

// ProjectRuntime stores live filesystem/git information for a Project.
type ProjectRuntime struct {
	ProjectID    string
	ExpandedPath string
	Exists       bool
	GitBranch    string
	GitDirty     bool
	Stack        []string
}

// Slugify converts arbitrary text into a lowercase URL/ID-safe slug.
func Slugify(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "item"
	}
	return out
}

// DedupeStrings returns a slice with duplicate non-empty strings removed while preserving order.
func DedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
