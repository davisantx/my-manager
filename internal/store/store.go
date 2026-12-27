package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/davisantx/my-manager/internal/domain"
)

const (
	EnvConfigPath  = "MY_MANAGER_CONFIG"
	AppConfigDir   = "my-manager"
	ConfigFileName = "workspace.yaml"
	SchemaVersion  = 1
)

// Store manages reading, mutating, and atomically saving workspace.yaml.
type Store struct {
	Path   string
	Config domain.WorkspaceConfig
}

// DefaultConfigPath resolves the path to workspace.yaml respecting MY_MANAGER_CONFIG and XDG.
func DefaultConfigPath() (string, error) {
	if env := strings.TrimSpace(os.Getenv(EnvConfigPath)); env != "" {
		return ExpandPath(env), nil
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", fmt.Errorf("resolve config dir: %w", err)
		}
		cfgDir = filepath.Join(home, ".config")
	}
	return filepath.Join(cfgDir, AppConfigDir, ConfigFileName), nil
}

// ExpandPath expands a leading "~" and cleans the path.
func ExpandPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Clean(filepath.Join(home, p[2:]))
		}
	}
	return filepath.Clean(p)
}

// ContractHome replaces the user's home directory prefix with "~" for clean display.
func ContractHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	clean := filepath.Clean(p)
	if clean == home {
		return "~"
	}
	prefix := home + string(os.PathSeparator)
	if strings.HasPrefix(clean, prefix) {
		return "~/" + filepath.ToSlash(strings.TrimPrefix(clean, prefix))
	}
	return clean
}

// CanonicalPath returns an expanded, absolute, cleaned path suitable as a map key.
func CanonicalPath(p string) string {
	expanded := ExpandPath(p)
	if expanded == "" {
		return ""
	}
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return expanded
	}
	return filepath.Clean(abs)
}

// DefaultConfig creates a sensible initial workspace configuration.
func DefaultConfig() domain.WorkspaceConfig {
	editor := detectEditor()
	opener := detectOpener()

	cmds := []domain.Command{}
	if editor == "zed" {
		cmds = append(cmds, domain.Command{
			ID:          "open-zed",
			Name:        "Abrir no Zed",
			Run:         "zed --new {{dir}} {{path}}",
			Mode:        domain.CommandModeDetached,
			Scope:       domain.ScopeAny,
			Description: "Abre o diretório e o item selecionado em um workspace próprio no Zed",
		})
	} else if editor != "" {
		cmds = append(cmds, domain.Command{
			ID:          "open-editor",
			Name:        fmt.Sprintf("Abrir no %s", editor),
			Run:         fmt.Sprintf("%s {{path}}", editor),
			Mode:        domain.CommandModeDetached,
			Scope:       domain.ScopeAny,
			Description: "Abre o item selecionado no editor configurado",
		})
	}

	cmds = append(cmds,
		domain.Command{
			ID:          "open-vscode",
			Name:        "Abrir no VS Code",
			Run:         "code {{dir}} {{path}}",
			Mode:        domain.CommandModeDetached,
			Scope:       domain.ScopeAny,
			Description: "Abre o diretório e o item selecionado no VS Code",
		},
		domain.Command{
			ID:          "project-tree",
			Name:        "Árvore de Arquivos (tree -L 3)",
			Run:         "tree -L 3 -I '.git|node_modules|vendor|target|.venv|__pycache__|dist|build' {{dir}}",
			Mode:        domain.CommandModePanel,
			Scope:       domain.ScopeProject,
			Description: "Exibe a árvore de arquivos do projeto com tree -L no painel embutido",
		},
		domain.Command{
			ID:          "git-status",
			Name:        "Git Status",
			Run:         "git status -sb",
			Mode:        domain.CommandModePanel,
			Scope:       domain.ScopeProject,
			Description: "Exibe status resumido do repositório Git no painel embutido",
		},
		domain.Command{
			ID:          "git-log",
			Name:        "Git Log (10)",
			Run:         "git log --oneline --decorate -n 10",
			Mode:        domain.CommandModePanel,
			Scope:       domain.ScopeProject,
			Description: "Últimos 10 commits do projeto",
		},
		domain.Command{
			ID:          "list-dir",
			Name:        "Listar Diretório",
			Run:         "ls -la {{dir}}",
			Mode:        domain.CommandModePanel,
			Scope:       domain.ScopeAny,
			Description: "Lista arquivos do diretório atual no painel embutido",
		},
	)

	return domain.WorkspaceConfig{
		Version: SchemaVersion,
		Settings: domain.Settings{
			Editor: editor,
			Opener: opener,
		},
		Projects:       []domain.Project{},
		NoteSources:    []domain.NoteSource{},
		NoteMeta:       map[string]domain.NoteMeta{},
		GlobalCommands: cmds,
	}
}

func detectEditor() string {
	if _, err := exec.LookPath("zed"); err == nil {
		return "zed"
	}
	if env := strings.TrimSpace(os.Getenv("VISUAL")); env != "" {
		return env
	}
	if env := strings.TrimSpace(os.Getenv("EDITOR")); env != "" {
		return env
	}
	return "zed"
}

func detectOpener() string {
	if runtime.GOOS == "darwin" {
		return "open"
	}
	return "xdg-open"
}

// Load reads workspace.yaml from disk or creates a new Store with default settings if absent.
func Load(path string) (*Store, bool, error) {
	if strings.TrimSpace(path) == "" {
		var err error
		path, err = DefaultConfigPath()
		if err != nil {
			return nil, false, err
		}
	} else {
		path = ExpandPath(path)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s := &Store{
				Path:   path,
				Config: DefaultConfig(),
			}
			if saveErr := s.Save(); saveErr != nil {
				return nil, true, saveErr
			}
			return s, true, nil
		}
		return nil, false, fmt.Errorf("read workspace config %s: %w", path, err)
	}

	var cfg domain.WorkspaceConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, false, fmt.Errorf("parse workspace config %s: %w", path, err)
	}

	normalizeConfig(&cfg)
	return &Store{Path: path, Config: cfg}, false, nil
}

func normalizeConfig(cfg *domain.WorkspaceConfig) {
	if cfg.Version == 0 {
		cfg.Version = SchemaVersion
	}
	if cfg.Settings.Editor == "" {
		cfg.Settings.Editor = detectEditor()
	}
	if cfg.Settings.Opener == "" {
		cfg.Settings.Opener = detectOpener()
	}
	if cfg.NoteMeta == nil {
		cfg.NoteMeta = map[string]domain.NoteMeta{}
	}
	// Normalize NoteMeta keys to canonical paths while preserving entries.
	normalizedMeta := make(map[string]domain.NoteMeta, len(cfg.NoteMeta))
	for k, v := range cfg.NoteMeta {
		ck := CanonicalPath(k)
		if ck == "" {
			continue
		}
		normalizedMeta[ck] = v
	}
	cfg.NoteMeta = normalizedMeta

	usedProjIDs := make(map[string]bool, len(cfg.Projects))
	for i := range cfg.Projects {
		if strings.TrimSpace(cfg.Projects[i].Name) == "" && strings.TrimSpace(cfg.Projects[i].Path) != "" {
			cfg.Projects[i].Name = DefaultNameFromPath(cfg.Projects[i].Path)
		}
		cfg.Projects[i].ID = uniqueNormalizedID(usedProjIDs, cfg.Projects[i].ID, cfg.Projects[i].Name)

		usedCmdIDs := make(map[string]bool, len(cfg.Projects[i].Commands))
		for j := range cfg.Projects[i].Commands {
			cfg.Projects[i].Commands[j].ID = uniqueNormalizedID(usedCmdIDs, cfg.Projects[i].Commands[j].ID, cfg.Projects[i].Commands[j].Name)
			if cfg.Projects[i].Commands[j].Mode == "" {
				cfg.Projects[i].Commands[j].Mode = domain.CommandModePanel
			}
		}
	}
	usedGlobalIDs := make(map[string]bool, len(cfg.GlobalCommands))
	for i := range cfg.GlobalCommands {
		cfg.GlobalCommands[i].ID = uniqueNormalizedID(usedGlobalIDs, cfg.GlobalCommands[i].ID, cfg.GlobalCommands[i].Name)
		if cfg.GlobalCommands[i].Mode == "" {
			cfg.GlobalCommands[i].Mode = domain.CommandModePanel
		}
		if cfg.GlobalCommands[i].Scope == "" {
			cfg.GlobalCommands[i].Scope = domain.ScopeAny
		}
	}
}

func uniqueNormalizedID(used map[string]bool, rawID, fallbackName string) string {
	base := strings.TrimSpace(rawID)
	if base == "" {
		base = domain.Slugify(fallbackName)
	}
	id := base
	for n := 2; used[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	used[id] = true
	return id
}

// Save writes the workspace configuration atomically to disk.
func (s *Store) Save() error {
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config directory %s: %w", dir, err)
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&s.Config); err != nil {
		_ = enc.Close()
		return fmt.Errorf("encode workspace config: %w", err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("close yaml encoder: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".workspace-*.yaml.tmp")
	if err != nil {
		return fmt.Errorf("create temp config file: %w", err)
	}
	tmpName := tmp.Name()

	if _, err := tmp.Write(buf.Bytes()); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("write temp config file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("sync temp config file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close temp config file: %w", err)
	}
	if err := os.Rename(tmpName, s.Path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("replace config file: %w", err)
	}
	return nil
}

// FindProject looks up a project by ID.
func (s *Store) FindProject(id string) (*domain.Project, int) {
	for i := range s.Config.Projects {
		if s.Config.Projects[i].ID == id {
			return &s.Config.Projects[i], i
		}
	}
	return nil, -1
}

// DefaultNameFromPath derives a clean display name from a local directory or file path.
func DefaultNameFromPath(p string) string {
	canon := CanonicalPath(p)
	if canon == "" {
		return ""
	}
	base := filepath.Base(canon)
	if base == "" || base == "." || base == string(os.PathSeparator) {
		return ""
	}
	return base
}

// AddProject registers a new project reference and persists the workspace.
func (s *Store) AddProject(p domain.Project) (domain.Project, error) {
	p.Path = strings.TrimSpace(p.Path)
	if p.Path == "" {
		return p, errors.New("caminho do projeto é obrigatório")
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		p.Name = DefaultNameFromPath(p.Path)
	}
	p.ID = s.uniqueProjectID(p.ID, p.Name)
	p.Tags = domain.DedupeStrings(p.Tags)

	s.Config.Projects = append(s.Config.Projects, p)
	return p, s.Save()
}

func (s *Store) uniqueProjectID(preferred, name string) string {
	base := preferred
	if base == "" {
		base = domain.Slugify(name)
	}
	id := base
	for n := 2; ; n++ {
		if _, idx := s.FindProject(id); idx == -1 {
			return id
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
}

// UpdateProject updates an existing project's editable fields.
func (s *Store) UpdateProject(p domain.Project) error {
	existing, idx := s.FindProject(p.ID)
	if idx == -1 {
		return fmt.Errorf("projeto %q não encontrado", p.ID)
	}
	if strings.TrimSpace(p.Path) != "" {
		existing.Path = strings.TrimSpace(p.Path)
	}
	if name := strings.TrimSpace(p.Name); name != "" {
		existing.Name = name
	} else if derived := DefaultNameFromPath(existing.Path); derived != "" {
		existing.Name = derived
	}
	existing.Description = strings.TrimSpace(p.Description)
	existing.Tags = domain.DedupeStrings(p.Tags)
	return s.Save()
}

// RemoveProject removes a project reference (does NOT delete files on disk).
func (s *Store) RemoveProject(id string) error {
	_, idx := s.FindProject(id)
	if idx == -1 {
		return fmt.Errorf("projeto %q não encontrado", id)
	}
	s.Config.Projects = append(s.Config.Projects[:idx], s.Config.Projects[idx+1:]...)

	// Clean up note_meta references to the removed project ID.
	for notePath, meta := range s.Config.NoteMeta {
		filtered := make([]string, 0, len(meta.ProjectIDs))
		for _, pid := range meta.ProjectIDs {
			if pid != id {
				filtered = append(filtered, pid)
			}
		}
		meta.ProjectIDs = filtered
		s.Config.NoteMeta[notePath] = meta
	}
	return s.Save()
}

// AddNoteSource adds a referenced directory or individual .md file for notes.
func (s *Store) AddNoteSource(src domain.NoteSource) error {
	src.Path = strings.TrimSpace(src.Path)
	if src.Path == "" {
		return errors.New("caminho da fonte de notas é obrigatório")
	}
	targetCanon := CanonicalPath(src.Path)
	for _, existing := range s.Config.NoteSources {
		if CanonicalPath(existing.Path) == targetCanon {
			return nil
		}
	}
	if strings.TrimSpace(src.Name) == "" {
		src.Name = DefaultNameFromPath(src.Path)
	}
	s.Config.NoteSources = append(s.Config.NoteSources, src)
	return s.Save()
}

// CoversNotePath reports whether an existing NoteSource already indexes notePath.
func (s *Store) CoversNotePath(notePath string) bool {
	target := CanonicalPath(notePath)
	if target == "" {
		return false
	}
	for _, src := range s.Config.NoteSources {
		srcCanon := CanonicalPath(src.Path)
		if srcCanon == "" {
			continue
		}
		if srcCanon == target {
			return true
		}
		rel, err := filepath.Rel(srcCanon, target)
		if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			continue
		}
		if src.Recursive || filepath.Dir(target) == srcCanon {
			return true
		}
	}
	return false
}

// RemoveNoteSource removes a note source reference by path.
func (s *Store) RemoveNoteSource(path string) error {
	targetCanon := CanonicalPath(path)
	out := make([]domain.NoteSource, 0, len(s.Config.NoteSources))
	for _, src := range s.Config.NoteSources {
		if CanonicalPath(src.Path) != targetCanon {
			out = append(out, src)
		}
	}
	s.Config.NoteSources = out
	return s.Save()
}

// GetNoteMeta returns the sidecar metadata for a note path.
func (s *Store) GetNoteMeta(notePath string) domain.NoteMeta {
	if s.Config.NoteMeta == nil {
		return domain.NoteMeta{}
	}
	return s.Config.NoteMeta[CanonicalPath(notePath)]
}

func (s *Store) setNoteMeta(notePath string, meta domain.NoteMeta) {
	if s.Config.NoteMeta == nil {
		s.Config.NoteMeta = map[string]domain.NoteMeta{}
	}
	key := CanonicalPath(notePath)
	if len(meta.Links) == 0 && len(meta.Commands) == 0 && len(meta.ProjectIDs) == 0 && len(meta.Related) == 0 && len(meta.Tags) == 0 {
		delete(s.Config.NoteMeta, key)
		return
	}
	s.Config.NoteMeta[key] = meta
}

// AddProjectLink attaches a metadata link to a project.
func (s *Store) AddProjectLink(projectID string, link domain.Link) error {
	p, idx := s.FindProject(projectID)
	if idx == -1 {
		return fmt.Errorf("projeto %q não encontrado", projectID)
	}
	link = cleanLink(link)
	if link.URL == "" {
		return errors.New("URL ou caminho do link é obrigatório")
	}
	p.Links = append(p.Links, link)
	return s.Save()
}

// RemoveProjectLink deletes a project link by index.
func (s *Store) RemoveProjectLink(projectID string, index int) error {
	p, idx := s.FindProject(projectID)
	if idx == -1 {
		return fmt.Errorf("projeto %q não encontrado", projectID)
	}
	if index < 0 || index >= len(p.Links) {
		return errors.New("índice de link inválido")
	}
	p.Links = append(p.Links[:index], p.Links[index+1:]...)
	return s.Save()
}

// AddNoteLink attaches a metadata link to a note via sidecar NoteMeta.
func (s *Store) AddNoteLink(notePath string, link domain.Link) error {
	link = cleanLink(link)
	if link.URL == "" {
		return errors.New("URL ou caminho do link é obrigatório")
	}
	meta := s.GetNoteMeta(notePath)
	meta.Links = append(meta.Links, link)
	s.setNoteMeta(notePath, meta)
	return s.Save()
}

// RemoveNoteLink removes a sidecar link from a note by URL/label match.
// Returns removed=false if the link was not stored in workspace sidecar metadata (e.g. defined in frontmatter).
func (s *Store) RemoveNoteLink(notePath string, link domain.Link) (bool, error) {
	meta := s.GetNoteMeta(notePath)
	out := make([]domain.Link, 0, len(meta.Links))
	removed := false
	for _, existing := range meta.Links {
		if !removed && existing.URL == link.URL && existing.Label == link.Label {
			removed = true
			continue
		}
		out = append(out, existing)
	}
	if !removed {
		return false, nil
	}
	meta.Links = out
	s.setNoteMeta(notePath, meta)
	return true, s.Save()
}

func cleanLink(l domain.Link) domain.Link {
	l.URL = strings.TrimSpace(l.URL)
	l.Label = strings.TrimSpace(l.Label)
	l.Kind = strings.TrimSpace(l.Kind)
	if l.Label == "" {
		l.Label = l.URL
	}
	if l.Kind == "" {
		if strings.HasPrefix(l.URL, "http://") || strings.HasPrefix(l.URL, "https://") {
			l.Kind = "web"
		} else {
			l.Kind = "file"
		}
	}
	return l
}

// AddProjectCommand attaches a custom command to a specific project.
func (s *Store) AddProjectCommand(projectID string, cmd domain.Command) error {
	p, idx := s.FindProject(projectID)
	if idx == -1 {
		return fmt.Errorf("projeto %q não encontrado", projectID)
	}
	cmd, err := prepareCommand(cmd, p.Commands)
	if err != nil {
		return err
	}
	p.Commands = append(p.Commands, cmd)
	return s.Save()
}

// RemoveProjectCommand removes a command from a project by ID.
func (s *Store) RemoveProjectCommand(projectID, cmdID string) error {
	p, idx := s.FindProject(projectID)
	if idx == -1 {
		return fmt.Errorf("projeto %q não encontrado", projectID)
	}
	p.Commands = filterCommands(p.Commands, cmdID)
	return s.Save()
}

// AddNoteCommand attaches a custom command to a specific note.
func (s *Store) AddNoteCommand(notePath string, cmd domain.Command) error {
	meta := s.GetNoteMeta(notePath)
	var err error
	cmd, err = prepareCommand(cmd, meta.Commands)
	if err != nil {
		return err
	}
	meta.Commands = append(meta.Commands, cmd)
	s.setNoteMeta(notePath, meta)
	return s.Save()
}

// RemoveNoteCommand removes a sidecar command from a note by ID.
// Returns removed=false if the command was not stored in workspace sidecar metadata (e.g. defined in frontmatter).
func (s *Store) RemoveNoteCommand(notePath, cmdID string) (bool, error) {
	meta := s.GetNoteMeta(notePath)
	filtered := filterCommands(meta.Commands, cmdID)
	if len(filtered) == len(meta.Commands) {
		return false, nil
	}
	meta.Commands = filtered
	s.setNoteMeta(notePath, meta)
	return true, s.Save()
}

// AddGlobalCommand adds a global command available across matching scopes.
func (s *Store) AddGlobalCommand(cmd domain.Command) error {
	var err error
	cmd, err = prepareCommand(cmd, s.Config.GlobalCommands)
	if err != nil {
		return err
	}
	if cmd.Scope == "" {
		cmd.Scope = domain.ScopeAny
	}
	s.Config.GlobalCommands = append(s.Config.GlobalCommands, cmd)
	return s.Save()
}

// RemoveGlobalCommand removes a global command by ID.
func (s *Store) RemoveGlobalCommand(cmdID string) error {
	s.Config.GlobalCommands = filterCommands(s.Config.GlobalCommands, cmdID)
	return s.Save()
}

func prepareCommand(cmd domain.Command, existing []domain.Command) (domain.Command, error) {
	cmd.Name = strings.TrimSpace(cmd.Name)
	cmd.Run = strings.TrimSpace(cmd.Run)
	cmd.Description = strings.TrimSpace(cmd.Description)
	cmd.WorkDir = strings.TrimSpace(cmd.WorkDir)
	if cmd.Run == "" {
		return cmd, errors.New("comando a executar é obrigatório")
	}
	if cmd.Name == "" {
		cmd.Name = cmd.Run
	}
	if cmd.Mode != domain.CommandModeDetached && cmd.Mode != domain.CommandModePanel {
		cmd.Mode = domain.CommandModePanel
	}
	base := cmd.ID
	if base == "" {
		base = domain.Slugify(cmd.Name)
	}
	id := base
	for n := 2; ; n++ {
		conflict := false
		for _, c := range existing {
			if c.ID == id {
				conflict = true
				break
			}
		}
		if !conflict {
			break
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
	cmd.ID = id
	return cmd, nil
}

func filterCommands(cmds []domain.Command, removeID string) []domain.Command {
	out := make([]domain.Command, 0, len(cmds))
	for _, c := range cmds {
		if c.ID != removeID {
			out = append(out, c)
		}
	}
	return out
}

// LinkNoteToProject explicitly links a note to a project.
func (s *Store) LinkNoteToProject(notePath, projectID string) error {
	p, idx := s.FindProject(projectID)
	if idx == -1 {
		return fmt.Errorf("projeto %q não encontrado", projectID)
	}
	canon := CanonicalPath(notePath)
	meta := s.GetNoteMeta(canon)
	meta.ProjectIDs = domain.DedupeStrings(append(meta.ProjectIDs, projectID))
	s.setNoteMeta(canon, meta)

	// Also ensure project.NotePaths includes it so external notes are discoverable even without a NoteSource.
	has := false
	for _, np := range p.NotePaths {
		if CanonicalPath(np) == canon {
			has = true
			break
		}
	}
	if !has {
		p.NotePaths = append(p.NotePaths, ContractHome(canon))
	}
	return s.Save()
}

// UnlinkNoteFromProject removes an explicit note-project link.
func (s *Store) UnlinkNoteFromProject(notePath, projectID string) error {
	canon := CanonicalPath(notePath)
	meta := s.GetNoteMeta(canon)
	filtered := make([]string, 0, len(meta.ProjectIDs))
	for _, pid := range meta.ProjectIDs {
		if pid != projectID {
			filtered = append(filtered, pid)
		}
	}
	meta.ProjectIDs = filtered
	s.setNoteMeta(canon, meta)

	if p, idx := s.FindProject(projectID); idx != -1 {
		paths := make([]string, 0, len(p.NotePaths))
		for _, np := range p.NotePaths {
			if CanonicalPath(np) != canon {
				paths = append(paths, np)
			}
		}
		p.NotePaths = paths
	}
	return s.Save()
}

// LinkNotes creates an explicit relation between two local notes in NoteMeta.
func (s *Store) LinkNotes(sourceNotePath, targetNotePath string) error {
	srcCanon := CanonicalPath(sourceNotePath)
	dstCanon := CanonicalPath(targetNotePath)
	if srcCanon == "" || dstCanon == "" || srcCanon == dstCanon {
		return errors.New("notas inválidas para vínculo")
	}
	meta := s.GetNoteMeta(srcCanon)
	meta.Related = domain.DedupeStrings(append(meta.Related, dstCanon))
	s.setNoteMeta(srcCanon, meta)
	return s.Save()
}

// UnlinkNotes removes an explicit relation between two local notes.
func (s *Store) UnlinkNotes(sourceNotePath, targetNotePath string) error {
	srcCanon := CanonicalPath(sourceNotePath)
	dstCanon := CanonicalPath(targetNotePath)
	meta := s.GetNoteMeta(srcCanon)
	filtered := make([]string, 0, len(meta.Related))
	for _, rel := range meta.Related {
		if CanonicalPath(rel) != dstCanon {
			filtered = append(filtered, rel)
		}
	}
	meta.Related = filtered
	s.setNoteMeta(srcCanon, meta)
	return s.Save()
}
