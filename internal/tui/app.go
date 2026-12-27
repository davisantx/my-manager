package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/davisantx/my-manager/internal/domain"
	"github.com/davisantx/my-manager/internal/graph"
	"github.com/davisantx/my-manager/internal/logging"
	"github.com/davisantx/my-manager/internal/notes"
	"github.com/davisantx/my-manager/internal/projects"
	"github.com/davisantx/my-manager/internal/runner"
	"github.com/davisantx/my-manager/internal/store"
)

type navEntry struct {
	mode      ViewMode
	projectID string
	noteID    string
}

type workspaceLoadedMsg struct {
	notes    []domain.Note
	tree     []*notes.TreeNode
	runtimes map[string]domain.ProjectRuntime
	graph    *graph.Graph
	err      error
}

type panelEventMsg struct {
	event   runner.PanelEvent
	session *runner.PanelSession
}

type toastClearMsg struct {
	seq int
}

type outputFlushMsg struct{}

// AppModel is the root Bubble Tea v2 model for my-manager.
type AppModel struct {
	store  *store.Store
	styles Styles

	mode  ViewMode
	focus FocusPane

	// Indexed runtime workspace state
	notesList       []domain.Note
	notesByID       map[string]domain.Note
	noteTree        []*notes.TreeNode
	projectRuntimes map[string]domain.ProjectRuntime
	graph           *graph.Graph

	activeProjectID string
	activeNoteID    string

	// Back / forward navigation history
	history []navEntry
	histIdx int

	// UI sub-components
	sidebar     Sidebar
	projectView ProjectView
	noteView    NoteView
	graphView   GraphView
	outputPanel OutputPanel
	modal       Modal

	// Toast feedback
	toastText string
	toastErr  bool
	toastSeq  int

	// Command runner tracking
	runSeq int

	width  int
	height int
}

// NewApp creates the root TUI model bound to an initialized workspace Store.
func NewApp(st *store.Store) *AppModel {
	app := &AppModel{
		store:           st,
		styles:          DefaultStyles(),
		mode:            ViewProjects,
		focus:           FocusSidebar,
		notesByID:       map[string]domain.Note{},
		projectRuntimes: map[string]domain.ProjectRuntime{},
		histIdx:         -1,
		sidebar:         NewSidebar(),
		projectView:     NewProjectView(),
		noteView:        NewNoteView(),
		graphView:       NewGraphView(),
		outputPanel:     NewOutputPanel(),
		modal:           NewModal(),
		width:           120,
		height:          36,
	}
	app.applyLoadedData(app.scanWorkspace())
	app.pushHistory(navEntry{mode: app.mode, projectID: app.activeProjectID, noteID: app.activeNoteID})
	app.resize()
	return app
}

func (a *AppModel) Init() tea.Cmd {
	return nil
}

// Shutdown gracefully stops and reaps all running embedded panel commands before process exit.
func (a *AppModel) Shutdown() {
	a.outputPanel.Shutdown(1200 * time.Millisecond)
}

func (a *AppModel) scanWorkspace() workspaceLoadedMsg {
	scanned, tree, err := notes.ScanWorkspace(a.store.Config)
	runtimes := make(map[string]domain.ProjectRuntime, len(a.store.Config.Projects))
	for _, p := range a.store.Config.Projects {
		runtimes[p.ID] = projects.InspectProject(p)
	}
	g := graph.Build(a.store.Config.Projects, scanned)
	return workspaceLoadedMsg{
		notes:    scanned,
		tree:     tree,
		runtimes: runtimes,
		graph:    g,
		err:      err,
	}
}

func (a *AppModel) reloadWorkspaceCmd() tea.Cmd {
	// Deep-copy config so the background scan never races with UI mutations on NoteMeta/Projects.
	cfg := a.store.Config.Clone()
	return func() tea.Msg {
		scanned, tree, err := notes.ScanWorkspace(cfg)
		runtimes := make(map[string]domain.ProjectRuntime, len(cfg.Projects))
		for _, p := range cfg.Projects {
			runtimes[p.ID] = projects.InspectProject(p)
		}
		g := graph.Build(cfg.Projects, scanned)
		return workspaceLoadedMsg{
			notes:    scanned,
			tree:     tree,
			runtimes: runtimes,
			graph:    g,
			err:      err,
		}
	}
}

func (a *AppModel) applyLoadedData(msg workspaceLoadedMsg) {
	a.notesList = msg.notes
	a.noteTree = msg.tree
	a.projectRuntimes = msg.runtimes
	a.graph = msg.graph

	a.notesByID = make(map[string]domain.Note, len(msg.notes))
	for _, n := range msg.notes {
		a.notesByID[n.ID] = n
	}

	if a.activeProjectID == "" || func() bool { _, idx := a.store.FindProject(a.activeProjectID); return idx == -1 }() {
		if len(a.store.Config.Projects) > 0 {
			a.activeProjectID = a.store.Config.Projects[0].ID
		} else {
			a.activeProjectID = ""
		}
	}
	if a.activeNoteID == "" {
		if len(a.notesList) > 0 {
			a.activeNoteID = a.notesList[0].ID
		}
	} else if _, ok := a.notesByID[a.activeNoteID]; !ok {
		if len(a.notesList) > 0 {
			a.activeNoteID = a.notesList[0].ID
		} else {
			a.activeNoteID = ""
		}
	}

	a.syncSubViews()
}

func (a *AppModel) syncSubViews() {
	a.sidebar.SetData(a.store.Config.Projects, a.projectRuntimes, a.noteTree, a.graph, a.activeNoteID)
	if a.activeProjectID != "" {
		a.sidebar.SelectProjectByID(a.activeProjectID)
	}

	if proj, idx := a.store.FindProject(a.activeProjectID); idx != -1 {
		var linked []graph.Node
		if a.graph != nil {
			linked = a.graph.ProjectNotes(proj.ID)
		}
		a.projectView.SetProject(proj, a.projectRuntimes[proj.ID], a.store.Config.GlobalCommands, linked, a.store.Config.Settings.ShowHidden)
	} else {
		a.projectView.SetProject(nil, domain.ProjectRuntime{}, a.store.Config.GlobalCommands, nil, a.store.Config.Settings.ShowHidden)
	}

	if n, ok := a.notesByID[a.activeNoteID]; ok {
		noteCopy := n
		a.noteView.SetNote(&noteCopy, a.store.Config.GlobalCommands, a.graph)
	} else {
		a.noteView.SetNote(nil, a.store.Config.GlobalCommands, a.graph)
	}

	focusGraphID := ""
	if a.mode == ViewNotes && a.activeNoteID != "" {
		focusGraphID = graph.NoteNodeID(a.activeNoteID)
	} else if a.mode == ViewProjects && a.activeProjectID != "" {
		focusGraphID = graph.ProjectNodeID(a.activeProjectID)
	}
	a.graphView.SetGraph(a.graph, focusGraphID)
}

func (a *AppModel) resize() {
	if a.width < 20 {
		a.width = 80
	}
	if a.height < 12 {
		a.height = 24
	}

	topH := 1
	statusH := 1
	availH := max(8, a.height-topH-statusH)

	outputH := 0
	if a.outputPanel.Visible {
		if a.outputPanel.Expanded {
			outputH = clampInt(availH/2, 8, availH-6)
		} else {
			outputH = clampInt(availH*3/10, 6, 14)
		}
		availH = max(6, availH-outputH)
		a.outputPanel.SetSize(a.width, outputH)
	}

	sidebarW := clampInt(a.width*28/100, 24, 36)
	mainW := max(30, a.width-sidebarW-1)

	a.sidebar.SetSize(sidebarW, availH)
	a.projectView.SetSize(mainW, availH)
	a.noteView.SetSize(mainW, availH)
	a.graphView.SetSize(a.width, availH)
}

func (a *AppModel) setToast(msg string, isErr bool) tea.Cmd {
	if isErr {
		logging.Error("ui error", "msg", msg)
	}
	a.toastText = msg
	a.toastErr = isErr
	a.toastSeq++
	seq := a.toastSeq
	return tea.Tick(4*time.Second, func(time.Time) tea.Msg {
		return toastClearMsg{seq: seq}
	})
}

func (a *AppModel) pushHistory(e navEntry) {
	if a.histIdx >= 0 && a.histIdx < len(a.history) && a.history[a.histIdx] == e {
		return
	}
	if a.histIdx < len(a.history)-1 {
		a.history = a.history[:a.histIdx+1]
	}
	a.history = append(a.history, e)
	if len(a.history) > 50 {
		a.history = a.history[len(a.history)-50:]
	}
	a.histIdx = len(a.history) - 1
}

func (a *AppModel) goHistory(delta int) {
	if delta == 0 || len(a.history) == 0 {
		return
	}
	next := a.histIdx + delta
	for next >= 0 && next < len(a.history) {
		e := a.history[next]
		valid := true
		if e.mode == ViewProjects && e.projectID != "" {
			if _, idx := a.store.FindProject(e.projectID); idx == -1 {
				valid = false
			}
		}
		if e.mode == ViewNotes && e.noteID != "" {
			if _, ok := a.notesByID[e.noteID]; !ok {
				valid = false
			}
		}
		if valid {
			a.histIdx = next
			a.mode = e.mode
			if e.projectID != "" {
				if _, idx := a.store.FindProject(e.projectID); idx != -1 {
					a.activeProjectID = e.projectID
				}
			}
			if e.noteID != "" {
				if _, ok := a.notesByID[e.noteID]; ok {
					a.activeNoteID = e.noteID
					a.sidebar.SetActiveNote(e.noteID)
				}
			}
			a.syncSubViews()
			return
		}
		next += delta
	}
}

func (a *AppModel) openGraphNode(nodeID string) {
	if a.graph == nil {
		return
	}
	node, ok := a.graph.Node(nodeID)
	if !ok {
		return
	}
	if node.Kind == graph.NodeProject {
		a.mode = ViewProjects
		a.activeProjectID = node.EntityID
		a.focus = FocusMain
		a.pushHistory(navEntry{mode: ViewProjects, projectID: node.EntityID})
	} else {
		a.mode = ViewNotes
		a.activeNoteID = node.EntityID
		a.focus = FocusMain
		a.sidebar.SetActiveNote(node.EntityID)
		a.pushHistory(navEntry{mode: ViewNotes, noteID: node.EntityID})
	}
	a.syncSubViews()
}

func (a *AppModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = msg.Width
		a.height = msg.Height
		a.resize()
		return a, nil

	case workspaceLoadedMsg:
		a.applyLoadedData(msg)
		if msg.err != nil {
			return a, a.setToast("Erro ao escanear: "+msg.err.Error(), true)
		}
		return a, nil

	case panelEventMsg:
		needsFlush := a.outputPanel.ApplyEvent(msg.event)
		var cmds []tea.Cmd
		if !msg.event.Done && msg.session != nil {
			cmds = append(cmds, waitPanelEventCmd(msg.session))
		}
		if needsFlush {
			cmds = append(cmds, tea.Tick(viewportSyncInterval, func(time.Time) tea.Msg {
				return outputFlushMsg{}
			}))
		}
		return a, tea.Batch(cmds...)

	case outputFlushMsg:
		a.outputPanel.Flush()
		return a, nil

	case toastClearMsg:
		if msg.seq == a.toastSeq {
			a.toastText = ""
		}
		return a, nil
	}

	// Always allow Ctrl+C to quit cleanly and Ctrl+X to stop running commands even inside modals.
	if kp, ok := msg.(tea.KeyPressMsg); ok {
		switch kp.String() {
		case "ctrl+c":
			if !a.noteView.IsEditing() {
				a.outputPanel.CancelAll()
				return a, tea.Quit
			}
		case "ctrl+x":
			if !a.noteView.IsEditing() {
				if name, forced, stopped := a.outputPanel.CancelActive(); stopped {
					a.resize()
					if forced {
						return a, a.setToast(fmt.Sprintf("Forçando encerramento de %s (SIGKILL).", name), false)
					}
					return a, a.setToast(fmt.Sprintf("Parando %s... (Ctrl+X novamente força SIGKILL)", name), false)
				}
			}
		}
	}

	// 1. Active modal has exclusive input priority.
	if a.modal.Active() {
		res, cmd := a.modal.Update(msg)
		if res.Submitted {
			handleCmd := a.handleModalSubmit(res)
			return a, tea.Batch(cmd, handleCmd)
		}
		return a, cmd
	}

	// 2. Embedded note editor captures all keys while active.
	if a.mode == ViewNotes && a.noteView.IsEditing() {
		act, cmd := a.noteView.Update(msg)
		actCmd := a.handleNoteAction(act)
		return a, tea.Batch(cmd, actCmd)
	}

	kp, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return a, nil
	}

	// 3. Minimal universal global keybindings.
	switch kp.String() {
	case "ctrl+c", "q":
		a.outputPanel.CancelAll()
		return a, tea.Quit
	case "1":
		a.mode = ViewProjects
		if a.focus == FocusOutput {
			a.focus = FocusSidebar
		}
		a.pushHistory(navEntry{mode: ViewProjects, projectID: a.activeProjectID})
		a.syncSubViews()
		return a, nil
	case "2":
		a.mode = ViewNotes
		if a.focus == FocusOutput {
			a.focus = FocusSidebar
		}
		a.pushHistory(navEntry{mode: ViewNotes, noteID: a.activeNoteID})
		a.syncSubViews()
		return a, nil
	case "3":
		focusID := ""
		if a.mode == ViewNotes && a.activeNoteID != "" {
			focusID = graph.NoteNodeID(a.activeNoteID)
		} else if a.mode == ViewProjects && a.activeProjectID != "" {
			focusID = graph.ProjectNodeID(a.activeProjectID)
		} else if a.activeNoteID != "" {
			focusID = graph.NoteNodeID(a.activeNoteID)
		}
		a.mode = ViewGraph
		a.focus = FocusMain
		a.syncSubViews()
		a.graphView.FocusNode(focusID, false)
		return a, nil
	case "`":
		a.outputPanel.Visible = !a.outputPanel.Visible
		if !a.outputPanel.Visible && a.focus == FocusOutput {
			a.focus = FocusMain
		}
		a.resize()
		return a, nil
	case "ctrl+x":
		if name, forced, stopped := a.outputPanel.CancelActive(); stopped {
			a.resize()
			if forced {
				return a, a.setToast(fmt.Sprintf("Forçando encerramento de %s (SIGKILL).", name), false)
			}
			return a, a.setToast(fmt.Sprintf("Parando %s... (Ctrl+X novamente força SIGKILL)", name), false)
		}
		return a, nil
	case "?":
		a.modal.OpenHelp()
		return a, nil
	case "ctrl+p":
		return a, a.openCommandPalette()
	case "/":
		return a, a.openGlobalSearch()
	case "r":
		return a, tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Workspace reescaneado.", false))
	case "[":
		if a.focus != FocusOutput {
			a.goHistory(-1)
			return a, nil
		}
	case "]":
		if a.focus != FocusOutput {
			a.goHistory(1)
			return a, nil
		}
	case "tab":
		if a.mode != ViewGraph {
			a.cycleFocus()
			return a, nil
		}
	}

	// 4. Route to focused pane using the unified context verbs (a, d, e, o, m, f).
	if a.focus == FocusOutput && a.outputPanel.Visible {
		if kp.String() == "esc" {
			a.focus = FocusMain
			return a, nil
		}
		a.outputPanel.Update(kp)
		a.resize()
		return a, nil
	}

	if a.mode == ViewGraph {
		switch kp.String() {
		case "o":
			return a, a.openSelectedGraphNodeExternal()
		case "a":
			return a, a.openLinkRelationFromGraph()
		}
		if a.graphView.Update(kp) {
			if node, ok := a.graphView.SelectedNode(); ok {
				a.openGraphNode(node.ID)
			}
		}
		return a, nil
	}

	if a.focus == FocusSidebar {
		switch kp.String() {
		case "a":
			if a.mode == ViewProjects {
				return a, a.openAddProjectModal()
			}
			return a, a.openContextAddMenu(false)
		case "d":
			if a.mode == ViewProjects && a.activeProjectID != "" {
				if p, idx := a.store.FindProject(a.activeProjectID); idx != -1 {
					a.modal.OpenConfirm(
						"Remover referência do projeto?",
						fmt.Sprintf("Projeto: %s (%s)\nNenhum arquivo será apagado do disco.", p.Name, store.ContractHome(p.Path)),
						"remove-project",
						p.ID,
					)
					return a, nil
				}
			}
			if a.mode == ViewNotes {
				if srcPath := a.sidebar.SelectedNoteSourcePath(); srcPath != "" {
					a.modal.OpenConfirm(
						"Remover referência da fonte de notas?",
						fmt.Sprintf("Caminho: %s\nNenhum arquivo .md será apagado do disco.", store.ContractHome(srcPath)),
						"remove-note-source",
						srcPath,
					)
					return a, nil
				}
			}
		case "e":
			if a.mode == ViewProjects && a.activeProjectID != "" {
				return a, a.openEditProjectModal()
			}
			if a.mode == ViewNotes && a.activeNoteID != "" {
				a.focus = FocusMain
				return a, a.noteView.StartEditing()
			}
		case "o":
			return a, a.runQuickEditor("")
		case "m":
			if a.mode == ViewProjects {
				a.projectView.CycleTab(1)
			} else {
				a.noteView.ToggleMode()
			}
			return a, nil
		case "M":
			if a.mode == ViewProjects {
				a.projectView.CycleTab(-1)
			} else {
				a.noteView.ToggleMode()
			}
			return a, nil
		}

		act := a.sidebar.Update(a.mode, kp)
		if act.SelectProjectID != "" {
			a.activeProjectID = act.SelectProjectID
			a.pushHistory(navEntry{mode: ViewProjects, projectID: act.SelectProjectID})
			a.syncSubViews()
			if kp.String() == "enter" {
				a.focus = FocusMain
			}
		}
		if act.SelectNoteID != "" {
			a.activeNoteID = act.SelectNoteID
			a.pushHistory(navEntry{mode: ViewNotes, noteID: act.SelectNoteID})
			a.syncSubViews()
			if kp.String() == "enter" {
				a.focus = FocusMain
			}
		}
		if act.OpenGraphNodeID != "" {
			a.openGraphNode(act.OpenGraphNodeID)
		}
		return a, nil
	}

	// FocusMain
	if a.mode == ViewProjects {
		act := a.projectView.Update(kp)
		return a, a.handleProjectAction(act)
	}

	act, cmd := a.noteView.Update(kp)
	actCmd := a.handleNoteAction(act)
	return a, tea.Batch(cmd, actCmd)
}

func (a *AppModel) cycleFocus() {
	switch a.focus {
	case FocusSidebar:
		a.focus = FocusMain
	case FocusMain:
		if a.outputPanel.Visible {
			a.focus = FocusOutput
		} else {
			a.focus = FocusSidebar
		}
	case FocusOutput:
		a.focus = FocusSidebar
	}
}

func (a *AppModel) currentContextVars(overrideFile string) runner.ContextVars {
	var vars runner.ContextVars
	if a.mode == ViewProjects && a.activeProjectID != "" {
		if p, idx := a.store.FindProject(a.activeProjectID); idx != -1 {
			pDir := store.CanonicalPath(p.Path)
			vars.Path = pDir
			vars.Dir = pDir
			vars.Name = p.Name
			file := overrideFile
			if file == "" {
				file = a.projectView.SelectedFile()
			}
			if file != "" {
				vars.File = file
				vars.Path = file
			}
		}
	} else if a.mode == ViewNotes {
		if a.focus == FocusSidebar {
			if dirPath := a.sidebar.SelectedNoteDirPath(); dirPath != "" {
				canonDir := store.CanonicalPath(dirPath)
				vars.Path = canonDir
				vars.Dir = canonDir
				vars.Name = filepath.Base(canonDir)
				return vars
			}
		}
		if a.activeNoteID != "" {
			if n, ok := a.notesByID[a.activeNoteID]; ok {
				vars.Path = n.Path
				vars.Dir = filepath.Dir(n.Path)
				vars.Name = n.Title
				vars.File = n.Path
			}
		}
	} else if a.mode == ViewGraph {
		if node, ok := a.graphView.SelectedNode(); ok {
			if node.Kind == graph.NodeProject {
				if p, idx := a.store.FindProject(node.EntityID); idx != -1 {
					pDir := store.CanonicalPath(p.Path)
					vars.Path = pDir
					vars.Dir = pDir
					vars.Name = p.Name
				}
			} else if n, ok := a.notesByID[node.EntityID]; ok {
				vars.Path = n.Path
				vars.Dir = filepath.Dir(n.Path)
				vars.Name = n.Title
				vars.File = n.Path
			}
		}
	}
	return vars
}

func (a *AppModel) executeCommand(cmdSpec domain.Command, vars runner.ContextVars) tea.Cmd {
	if cmdSpec.Mode == domain.CommandModeDetached {
		if err := runner.RunDetached(cmdSpec, vars); err != nil {
			return a.setToast(err.Error(), true)
		}
		return a.setToast(fmt.Sprintf("Executado (%s) em background.", cmdSpec.Name), false)
	}

	a.runSeq++
	runID := fmt.Sprintf("run-%d", a.runSeq)
	sess, err := runner.StartPanel(context.Background(), runID, cmdSpec, vars)
	if err != nil {
		return a.setToast(err.Error(), true)
	}
	a.outputPanel.StartRun(cmdSpec.Name, sess)
	a.resize()
	return tea.Batch(
		waitPanelEventCmd(sess),
		a.setToast(fmt.Sprintf("Rodando %s no Output Panel...", cmdSpec.Name), false),
	)
}

func waitPanelEventCmd(sess *runner.PanelSession) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-sess.Events
		if !ok {
			return panelEventMsg{event: runner.PanelEvent{RunID: sess.RunID, Done: true}, session: nil}
		}
		return panelEventMsg{event: ev, session: sess}
	}
}

func (a *AppModel) runQuickEditor(overrideFile string) tea.Cmd {
	vars := a.currentContextVars(overrideFile)
	if vars.Path == "" {
		return a.setToast("Selecione um projeto, arquivo ou nota primeiro.", true)
	}
	editor := strings.TrimSpace(a.store.Config.Settings.Editor)
	if editor == "" {
		editor = "zed"
	}
	return a.executeCommand(quickEditorCommand(editor, vars), vars)
}

func quickEditorCommand(editor string, vars runner.ContextVars) domain.Command {
	run := editor + " {{path}}"
	if vars.Dir != "" && isWorkspaceEditor(editor) {
		flag := ""
		if isZedEditor(editor) {
			// Force a new isolated workspace so Zed's cli_default_open_behavior="existing_window"
			// does not mix the note/project into the previously opened directory.
			flag = " --new"
		}
		if vars.Path != "" && vars.Path != vars.Dir {
			run = editor + flag + " {{dir}} {{path}}"
		} else {
			run = editor + flag + " {{dir}}"
		}
	}
	return domain.Command{
		Name: "Abrir no " + editor,
		Run:  run,
		Mode: domain.CommandModeDetached,
	}
}

func isZedEditor(editor string) bool {
	fields := strings.Fields(editor)
	if len(fields) == 0 {
		return false
	}
	base := strings.ToLower(filepath.Base(fields[0]))
	return base == "zed" || base == "zeditor"
}

func isWorkspaceEditor(editor string) bool {
	if isZedEditor(editor) {
		return true
	}
	fields := strings.Fields(editor)
	if len(fields) == 0 {
		return false
	}
	base := strings.ToLower(filepath.Base(fields[0]))
	switch base {
	case "code", "codium", "cursor":
		return true
	}
	return false
}

func (a *AppModel) openSelectedGraphNodeExternal() tea.Cmd {
	if _, ok := a.graphView.SelectedNode(); !ok {
		return a.setToast("Nenhum nó selecionado no grafo.", true)
	}
	return a.runQuickEditor("")
}

func (a *AppModel) openLinkRelationFromGraph() tea.Cmd {
	node, ok := a.graphView.SelectedNode()
	if !ok {
		return a.setToast("Selecione um nó no grafo para vincular.", true)
	}
	if node.Kind == graph.NodeProject {
		a.activeProjectID = node.EntityID
		return a.openLinkRelationForProject(node.EntityID)
	}
	a.activeNoteID = node.EntityID
	return a.openLinkRelationForNote(node.EntityID)
}

func (a *AppModel) openLinkTarget(lnk domain.Link) tea.Cmd {
	u := strings.TrimSpace(lnk.URL)
	if u == "" {
		return nil
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		canon := store.CanonicalPath(u)
		if _, ok := a.notesByID[canon]; ok {
			a.openGraphNode(graph.NoteNodeID(canon))
			return a.setToast("Navegou para a nota "+filepath.Base(canon), false)
		}
	}
	if err := runner.OpenExternal(u, a.store.Config.Settings.Opener); err != nil {
		return a.setToast("Erro ao abrir link: "+err.Error(), true)
	}
	return a.setToast("Abrindo "+lnk.Label+"...", false)
}

func (a *AppModel) handleProjectAction(act ProjectViewAction) tea.Cmd {
	if act.RunCommand != nil {
		return a.executeCommand(*act.RunCommand, a.currentContextVars(act.SelectedFilePath))
	}
	if act.OpenExternal {
		return a.runQuickEditor(act.SelectedFilePath)
	}
	if act.OpenLink != nil {
		return a.openLinkTarget(*act.OpenLink)
	}
	if act.OpenNoteID != "" {
		a.openGraphNode(graph.NoteNodeID(act.OpenNoteID))
		return nil
	}
	if act.LinkFileAsNote != "" && a.activeProjectID != "" {
		if err := a.store.LinkNoteToProject(act.LinkFileAsNote, a.activeProjectID); err != nil {
			return a.setToast(err.Error(), true)
		}
		return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Arquivo .md vinculado como nota do projeto!", false))
	}
	if act.CreateNoteDir != "" {
		return a.openCreateNoteModalIn(act.CreateNoteDir)
	}
	if act.CreateReadmeDir != "" {
		title := "README"
		if p, idx := a.store.FindProject(a.activeProjectID); idx != -1 && p != nil {
			title = p.Name
		}
		created, err := notes.CreateNote(act.CreateReadmeDir, "README.md", title)
		if err != nil {
			return a.setToast("Erro ao criar README.md: "+err.Error(), true)
		}
		a.applyLoadedData(a.scanWorkspace())
		a.projectView.OpenReadme()
		return a.setToast("Criado "+store.ContractHome(created), false)
	}
	if act.ContextAdd {
		return a.openContextAddMenu(false)
	}
	if act.RemoveCommandID != "" {
		var err error
		if act.RemoveCmdGlobal {
			err = a.store.RemoveGlobalCommand(act.RemoveCommandID)
		} else {
			err = a.store.RemoveProjectCommand(a.activeProjectID, act.RemoveCommandID)
		}
		if err != nil {
			return a.setToast(err.Error(), true)
		}
		a.syncSubViews()
		return a.setToast("Comando removido.", false)
	}
	if act.HasRemoveLink {
		if err := a.store.RemoveProjectLink(a.activeProjectID, act.RemoveLinkIndex); err != nil {
			return a.setToast(err.Error(), true)
		}
		a.syncSubViews()
		return a.setToast("Link removido.", false)
	}
	return a.openModalByKind(act.OpenModal)
}

func (a *AppModel) handleNoteAction(act NoteViewAction) tea.Cmd {
	if act.HasSave && a.activeNoteID != "" {
		if err := notes.SaveNote(a.activeNoteID, act.SaveContent); err != nil {
			return a.setToast("Erro ao salvar nota: "+err.Error(), true)
		}
		a.noteView.MarkSaved()
		return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Nota salva em "+store.ContractHome(a.activeNoteID), false))
	}
	if act.OpenExternal {
		return a.runQuickEditor("")
	}
	if act.OpenLink != nil {
		return a.openLinkTarget(*act.OpenLink)
	}
	if act.RunCommand != nil {
		return a.executeCommand(*act.RunCommand, a.currentContextVars(""))
	}
	if act.RemoveLink != nil && a.activeNoteID != "" {
		removed, err := a.store.RemoveNoteLink(a.activeNoteID, *act.RemoveLink)
		if err != nil {
			return a.setToast(err.Error(), true)
		}
		if !removed {
			return a.setToast("Link definido no frontmatter do arquivo .md — edite com [e] para remover.", true)
		}
		return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Link removido dos metadados.", false))
	}
	if act.RemoveCommandID != "" {
		var err error
		removed := true
		if act.RemoveCmdGlobal {
			err = a.store.RemoveGlobalCommand(act.RemoveCommandID)
		} else {
			removed, err = a.store.RemoveNoteCommand(a.activeNoteID, act.RemoveCommandID)
		}
		if err != nil {
			return a.setToast(err.Error(), true)
		}
		if !removed {
			return a.setToast("Comando definido no frontmatter do arquivo .md — edite com [e] para remover.", true)
		}
		return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Comando removido.", false))
	}
	if act.OpenGraphNodeID != "" {
		a.openGraphNode(act.OpenGraphNodeID)
		return nil
	}
	if act.ContextAdd {
		return a.openContextAddMenu(act.PreferMetaAdd)
	}
	if act.Toast != "" {
		return a.setToast(act.Toast, false)
	}
	return nil
}

func (a *AppModel) openModalByKind(kind ModalKind) tea.Cmd {
	switch kind {
	case ModalAddProject:
		return a.openAddProjectModal()
	case ModalEditProject:
		return a.openEditProjectModal()
	case ModalAddNoteSource:
		return a.openAddNoteSourceModal()
	case ModalCreateNote:
		return a.openCreateNoteModalIn("")
	case ModalAddCommand:
		return a.openAddCommandModal()
	case ModalTreeDepth:
		return a.openTreeDepthModal()
	case ModalAddLink:
		return a.openAddLinkModal()
	case ModalLinkRelation:
		return a.openLinkRelationModal()
	}
	return nil
}

// openContextAddMenu presents a compact, context-aware "Add" picker triggered by `a`.
func (a *AppModel) openContextAddMenu(preferMeta bool) tea.Cmd {
	var title string
	var items []PickerItem

	if a.mode == ViewProjects {
		title = "Adicionar ao Projeto"
		items = []PickerItem{
			{ID: "act:add-command", Kind: "cmd", Title: "Novo Comando Personalizado", Subtitle: "Detached (Zed) ou Output Panel"},
			{ID: "act:add-link", Kind: "link", Title: "Novo Link de Metadados", Subtitle: "URL ou arquivo local"},
			{ID: "act:link-relation", Kind: "vínculo", Title: "Vincular Nota Existente", Subtitle: "Conectar nota ao projeto no grafo"},
			{ID: "act:create-note", Kind: "nota", Title: "Criar Nova Nota para o Projeto", Subtitle: "Novo arquivo .md local"},
			{ID: "act:add-project", Kind: "proj", Title: "Referenciar Outro Projeto Local", Subtitle: "Adicionar diretório à lista"},
		}
	} else {
		title = "Adicionar (Notas)"
		metaItems := []PickerItem{
			{ID: "act:add-link", Kind: "link", Title: "Novo Link de Metadados", Subtitle: "URL ou caminho associado à nota"},
			{ID: "act:add-command", Kind: "cmd", Title: "Novo Comando Personalizado", Subtitle: "Executar sobre esta nota ou globalmente"},
			{ID: "act:link-relation", Kind: "vínculo", Title: "Vincular a Projeto ou Outra Nota", Subtitle: "Criar relação no grafo"},
		}
		noteItems := []PickerItem{
			{ID: "act:create-note", Kind: "nota", Title: "Criar Nova Nota Markdown (.md)", Subtitle: "Cria arquivo local e abre no editor"},
			{ID: "act:add-note-source", Kind: "fonte", Title: "Referenciar Pasta ou Arquivo .md", Subtitle: "Indexa arquivos locais sem movê-los"},
		}
		if preferMeta && a.activeNoteID != "" {
			items = append(metaItems, noteItems...)
		} else if a.activeNoteID != "" {
			items = append(noteItems, metaItems...)
		} else {
			items = noteItems
		}
	}

	return a.modal.OpenPicker(ModalContextAdd, title, "Escolha o que adicionar...", items)
}

func (a *AppModel) openCommandPalette() tea.Cmd {
	var items []PickerItem

	if a.mode == ViewProjects && a.activeProjectID != "" {
		if p, idx := a.store.FindProject(a.activeProjectID); idx != -1 {
			for _, c := range p.Commands {
				cmdCopy := c
				items = append(items, PickerItem{
					ID:       "proj-cmd:" + c.ID,
					Kind:     string(c.Mode),
					Title:    c.Name,
					Subtitle: c.Run + " (projeto)",
					Payload:  cmdCopy,
				})
			}
		}
	} else if a.mode == ViewNotes && a.activeNoteID != "" {
		if n, ok := a.notesByID[a.activeNoteID]; ok {
			for _, c := range n.Commands {
				cmdCopy := c
				items = append(items, PickerItem{
					ID:       "note-cmd:" + c.ID,
					Kind:     string(c.Mode),
					Title:    c.Name,
					Subtitle: c.Run + " (nota)",
					Payload:  cmdCopy,
				})
			}
		}
	}

	scope := domain.ScopeAny
	if a.mode == ViewProjects {
		scope = domain.ScopeProject
	} else if a.mode == ViewNotes {
		scope = domain.ScopeNote
	}
	for _, c := range a.store.Config.GlobalCommands {
		if c.AppliesTo(scope) {
			cmdCopy := c
			items = append(items, PickerItem{
				ID:       "global-cmd:" + c.ID,
				Kind:     string(c.Mode),
				Title:    c.Name,
				Subtitle: c.Run + " (global)",
				Payload:  cmdCopy,
			})
		}
	}

	actions := []PickerItem{
		{ID: "act:read-readme", Kind: "ação", Title: "Ler README.md do Projeto", Subtitle: "Visualizar README.md renderizado em Markdown"},
		{ID: "act:tree-depth", Kind: "panel", Title: "Árvore de Arquivos (tree -L ...)", Subtitle: "Escolher profundidade -L e ver árvore no Output Panel"},
		{ID: "act:add-project", Kind: "ação", Title: "Adicionar referência de Projeto", Subtitle: "Registrar diretório local"},
		{ID: "act:add-note-source", Kind: "ação", Title: "Adicionar pasta/arquivo de Notas", Subtitle: "Referenciar arquivos .md locais"},
		{ID: "act:create-note", Kind: "ação", Title: "Criar nova Nota Markdown", Subtitle: "Novo arquivo .md local"},
		{ID: "act:add-command", Kind: "ação", Title: "Criar Comando Personalizado", Subtitle: "Detached ou Output Panel"},
		{ID: "act:add-link", Kind: "ação", Title: "Adicionar Link de Metadados", Subtitle: "URL ou arquivo local"},
		{ID: "act:link-relation", Kind: "ação", Title: "Vincular Relação (Nota ↔ Projeto/Nota)", Subtitle: "Conectar no grafo"},
		{ID: "act:open-graph", Kind: "ação", Title: "Abrir Grafo 2D (Braille)", Subtitle: "Visualizar conexões estilo Obsidian"},
		{ID: "act:view-logs", Kind: "panel", Title: "Ver logs.txt (Output Panel)", Subtitle: store.ContractHome(logging.Path())},
		{ID: "act:open-logs", Kind: "detached", Title: "Abrir logs.txt no editor", Subtitle: store.ContractHome(logging.Path())},
		{ID: "act:reload", Kind: "ação", Title: "Reescanear Projetos e Notas", Subtitle: "Atualizar disco e grafo"},
	}
	items = append(items, actions...)

	return a.modal.OpenPicker(ModalCommandPalette, "Paleta de Comandos", "Filtrar comandos ou ações...", items)
}

func (a *AppModel) openGlobalSearch() tea.Cmd {
	var items []PickerItem
	for _, p := range a.store.Config.Projects {
		items = append(items, PickerItem{
			ID:         "proj:" + p.ID,
			Kind:       "proj",
			Title:      p.Name,
			Subtitle:   store.ContractHome(p.Path),
			SearchText: strings.Join(p.Tags, " ") + " " + p.Description,
			Payload:    p.ID,
		})
		for _, l := range p.Links {
			lnk := l
			items = append(items, PickerItem{
				ID:       "plink:" + p.ID + ":" + l.URL,
				Kind:     "link",
				Title:    l.Label,
				Subtitle: p.Name + " → " + l.URL,
				Payload:  lnk,
			})
		}
	}
	for _, n := range a.notesList {
		items = append(items, PickerItem{
			ID:         "note:" + n.ID,
			Kind:       "nota",
			Title:      n.Title,
			Subtitle:   n.SourceName + "/" + n.RelPath,
			SearchText: strings.Join(n.Tags, " ") + " " + Truncate(n.Body, 400),
			Payload:    n.ID,
		})
		for _, l := range n.Links {
			lnk := l
			items = append(items, PickerItem{
				ID:       "nlink:" + n.ID + ":" + l.URL,
				Kind:     "link",
				Title:    l.Label,
				Subtitle: n.Title + " → " + l.URL,
				Payload:  lnk,
			})
		}
	}
	return a.modal.OpenPicker(ModalGlobalSearch, "Busca Global", "Buscar projetos, notas, tags, links...", items)
}

func (a *AppModel) openAddProjectModal() tea.Cmd {
	cwd, _ := os.Getwd()
	autoName := func(vals []string) string {
		if len(vals) == 0 {
			return ""
		}
		return store.DefaultNameFromPath(vals[0])
	}
	return a.modal.OpenForm(ModalAddProject, "Referenciar Projeto Local", "Deixe o nome vazio para usar automaticamente o nome do diretório.", []FieldSpec{
		{Label: "Caminho Local", Placeholder: "~/code/meu-projeto", Value: store.ContractHome(cwd)},
		{Label: "Nome do Projeto (opcional)", Placeholder: "vazio = nome do diretório", AutoPlaceholder: autoName},
		{Label: "Descrição (opcional)", Placeholder: "Resumo curto do projeto"},
		{Label: "Tags (separadas por vírgula)", Placeholder: "go, tui, backend"},
	})
}

func (a *AppModel) openEditProjectModal() tea.Cmd {
	p, idx := a.store.FindProject(a.activeProjectID)
	if idx == -1 || p == nil {
		return a.setToast("Selecione um projeto para editar.", true)
	}
	autoName := func(vals []string) string {
		if len(vals) == 0 {
			return ""
		}
		return store.DefaultNameFromPath(vals[0])
	}
	return a.modal.OpenForm(ModalEditProject, "Editar Projeto", "Deixe o nome vazio para derivar do diretório.", []FieldSpec{
		{Label: "Caminho Local", Placeholder: "~/code/meu-projeto", Value: p.Path},
		{Label: "Nome do Projeto (opcional)", Placeholder: "vazio = nome do diretório", AutoPlaceholder: autoName, Value: p.Name},
		{Label: "Descrição (opcional)", Placeholder: "Resumo curto do projeto", Value: p.Description},
		{Label: "Tags (separadas por vírgula)", Placeholder: "go, tui, backend", Value: strings.Join(p.Tags, ", ")},
	})
}

func (a *AppModel) openAddNoteSourceModal() tea.Cmd {
	autoName := func(vals []string) string {
		if len(vals) == 0 {
			return ""
		}
		return store.DefaultNameFromPath(vals[0])
	}
	return a.modal.OpenForm(ModalAddNoteSource, "Referenciar Pasta ou Arquivo .md", "Deixe o nome vazio para usar automaticamente o nome do diretório/arquivo.", []FieldSpec{
		{Label: "Caminho Local (pasta ou arquivo .md)", Placeholder: "~/notes"},
		{Label: "Nome de Exibição (opcional)", Placeholder: "vazio = nome do diretório", AutoPlaceholder: autoName},
		{Label: "Escanear Subpastas (recursivo)", Options: []string{"sim", "não"}, OptionIndex: 0},
	})
}

func (a *AppModel) openCreateNoteModalIn(targetDir string) tea.Cmd {
	defaultDir := store.ContractHome(targetDir)
	if defaultDir == "" {
		if len(a.store.Config.NoteSources) > 0 {
			src := store.ExpandPath(a.store.Config.NoteSources[0].Path)
			if info, err := os.Stat(src); err == nil && info.IsDir() {
				defaultDir = store.ContractHome(src)
			} else {
				defaultDir = store.ContractHome(filepath.Dir(src))
			}
		} else if a.activeProjectID != "" {
			if p, idx := a.store.FindProject(a.activeProjectID); idx != -1 {
				defaultDir = store.ContractHome(p.Path)
			}
		} else if home, err := os.UserHomeDir(); err == nil {
			defaultDir = store.ContractHome(filepath.Join(home, "notes"))
		}
	}

	autoTitle := func(vals []string) string {
		if len(vals) < 2 || strings.TrimSpace(vals[1]) == "" {
			return ""
		}
		base := filepath.Base(strings.TrimSpace(vals[1]))
		return strings.TrimSuffix(base, filepath.Ext(base))
	}

	return a.modal.OpenForm(ModalCreateNote, "Criar Nova Nota Markdown", "Cria um arquivo .md local e o indexa imediatamente.", []FieldSpec{
		{Label: "Diretório de Destino", Placeholder: "~/notes", Value: defaultDir},
		{Label: "Nome do Arquivo (.md)", Placeholder: "ex: arquitetura.md ou sub/ideias.md"},
		{Label: "Título da Nota (opcional)", Placeholder: "vazio = nome do arquivo", AutoPlaceholder: autoTitle},
	})
}

// activeItemTarget returns the currently focused entity across Projects, Notes, and Graph views.
func (a *AppModel) activeItemTarget() (kind graph.NodeKind, entityID string, label string) {
	switch a.mode {
	case ViewProjects:
		if a.activeProjectID != "" {
			if p, idx := a.store.FindProject(a.activeProjectID); idx != -1 {
				return graph.NodeProject, p.ID, "Projeto: " + p.Name
			}
		}
	case ViewNotes:
		if a.activeNoteID != "" {
			if n, ok := a.notesByID[a.activeNoteID]; ok {
				return graph.NodeNote, n.ID, "Nota: " + n.Title
			}
		}
	case ViewGraph:
		if node, ok := a.graphView.SelectedNode(); ok {
			if node.Kind == graph.NodeProject {
				return graph.NodeProject, node.EntityID, "Projeto: " + node.Label
			}
			return graph.NodeNote, node.EntityID, "Nota: " + node.Label
		}
	}
	return "", "", ""
}

func (a *AppModel) openAddCommandModal() tea.Cmd {
	_, entityID, _ := a.activeItemTarget()
	scopeOpts := []string{"item atual", "global (any)", "global (project)", "global (note)"}
	if entityID == "" {
		scopeOpts = []string{"global (any)", "global (project)", "global (note)"}
	}
	return a.modal.OpenForm(ModalAddCommand, "Novo Comando Personalizado", "Placeholders: {{path}}, {{dir}}, {{name}}, {{file}}", []FieldSpec{
		{Label: "Nome do Comando", Placeholder: "ex: Abrir no Zed ou Rodar Testes"},
		{Label: "Comando Shell", Placeholder: "ex: zed {{path}} ou go test ./..."},
		{Label: "Modo de Execução", Options: []string{"detached", "panel"}, OptionIndex: 1},
		{Label: "Escopo", Options: scopeOpts, OptionIndex: 0},
		{Label: "Diretório de Trabalho (opcional)", Placeholder: "padrão: {{dir}}"},
	})
}

func (a *AppModel) openAddLinkModal() tea.Cmd {
	_, entityID, target := a.activeItemTarget()
	if entityID == "" {
		return a.setToast("Selecione um projeto ou nota para adicionar link.", true)
	}
	return a.modal.OpenForm(ModalAddLink, "Adicionar Link de Metadados", target, []FieldSpec{
		{Label: "Rótulo (Label)", Placeholder: "ex: Repositório GitHub ou Spec"},
		{Label: "URL ou Caminho Local", Placeholder: "https://... ou ~/docs/spec.md"},
		{Label: "Tipo", Options: []string{"web", "repo", "docs", "issue", "file"}, OptionIndex: 0},
	})
}

func (a *AppModel) openLinkRelationModal() tea.Cmd {
	kind, entityID, _ := a.activeItemTarget()
	if kind == graph.NodeProject && entityID != "" {
		a.activeProjectID = entityID
		return a.openLinkRelationForProject(entityID)
	}
	if kind == graph.NodeNote && entityID != "" {
		a.activeNoteID = entityID
		return a.openLinkRelationForNote(entityID)
	}
	return a.setToast("Selecione um projeto ou nota para criar vínculo.", true)
}

func (a *AppModel) openLinkRelationForProject(projectID string) tea.Cmd {
	var items []PickerItem
	for _, n := range a.notesList {
		items = append(items, PickerItem{
			ID:       "link-note:" + n.ID,
			Kind:     "nota",
			Title:    n.Title,
			Subtitle: n.SourceName + "/" + n.RelPath,
			Payload:  n.ID,
		})
	}
	if len(items) == 0 {
		return a.setToast("Nenhuma nota indexada para vincular. Use [2] → [a] primeiro.", true)
	}
	return a.modal.OpenPicker(ModalLinkRelation, "Vincular Nota ao Projeto", "Filtrar notas...", items)
}

func (a *AppModel) openLinkRelationForNote(noteID string) tea.Cmd {
	var items []PickerItem
	for _, p := range a.store.Config.Projects {
		items = append(items, PickerItem{
			ID:       "rel-proj:" + p.ID,
			Kind:     "proj",
			Title:    p.Name,
			Subtitle: store.ContractHome(p.Path),
			Payload:  p.ID,
		})
	}
	for _, n := range a.notesList {
		if n.ID == noteID {
			continue
		}
		items = append(items, PickerItem{
			ID:       "rel-note:" + n.ID,
			Kind:     "nota",
			Title:    n.Title,
			Subtitle: n.SourceName + "/" + n.RelPath,
			Payload:  n.ID,
		})
	}
	if len(items) == 0 {
		return a.setToast("Nenhum outro projeto ou nota disponível para vincular.", true)
	}
	return a.modal.OpenPicker(ModalLinkRelation, "Vincular Nota a Projeto ou Outra Nota", "Filtrar projetos e notas...", items)
}

func (a *AppModel) openTreeDepthModal() tea.Cmd {
	if a.activeProjectID == "" {
		return a.setToast("Selecione um projeto primeiro.", true)
	}
	return a.modal.OpenForm(ModalTreeDepth, "Árvore de Arquivos (tree -L)", "Executa tree no diretório do projeto dentro do Output Panel.", []FieldSpec{
		{Label: "Profundidade (-L)", Placeholder: "ex: 2, 3, 4, 5", Value: "3"},
		{Label: "Mostrar arquivos ocultos (-a)", Options: []string{"não", "sim"}, OptionIndex: 0},
	})
}

func (a *AppModel) dispatchActionID(id string) tea.Cmd {
	switch id {
	case "act:read-readme":
		if a.activeProjectID == "" {
			return a.setToast("Selecione um projeto para ler o README.md.", true)
		}
		a.mode = ViewProjects
		a.focus = FocusMain
		a.projectView.OpenReadme()
		return nil
	case "act:tree-depth":
		return a.openTreeDepthModal()
	case "act:add-project":
		return a.openAddProjectModal()
	case "act:add-note-source":
		return a.openAddNoteSourceModal()
	case "act:create-note":
		return a.openCreateNoteModalIn("")
	case "act:add-command":
		return a.openAddCommandModal()
	case "act:add-link":
		return a.openAddLinkModal()
	case "act:link-relation":
		return a.openLinkRelationModal()
	case "act:open-graph":
		a.mode = ViewGraph
		a.focus = FocusMain
		a.syncSubViews()
	case "act:view-logs":
		return a.viewLogsInPanel()
	case "act:open-logs":
		return a.openLogsExternal()
	case "act:reload":
		return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Workspace reescaneado.", false))
	}
	return nil
}

func (a *AppModel) handleModalSubmit(res ModalResult) tea.Cmd {
	switch res.Kind {
	case ModalConfirm:
		switch res.ConfirmTag {
		case "remove-project":
			if id, ok := res.ConfirmData.(string); ok {
				if err := a.store.RemoveProject(id); err != nil {
					return a.setToast(err.Error(), true)
				}
				return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Referência de projeto removida.", false))
			}
		case "remove-note-source":
			if srcPath, ok := res.ConfirmData.(string); ok {
				if err := a.store.RemoveNoteSource(srcPath); err != nil {
					return a.setToast(err.Error(), true)
				}
				return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Referência da fonte de notas removida.", false))
			}
		}

	case ModalContextAdd:
		if res.Picked == nil {
			return nil
		}
		return a.dispatchActionID(res.Picked.ID)

	case ModalCommandPalette:
		if res.Picked == nil {
			return nil
		}
		if cmdSpec, ok := res.Picked.Payload.(domain.Command); ok {
			return a.executeCommand(cmdSpec, a.currentContextVars(""))
		}
		return a.dispatchActionID(res.Picked.ID)

	case ModalGlobalSearch:
		if res.Picked == nil {
			return nil
		}
		switch res.Picked.Kind {
		case "proj":
			if pid, ok := res.Picked.Payload.(string); ok {
				a.openGraphNode(graph.ProjectNodeID(pid))
			}
		case "nota":
			if nid, ok := res.Picked.Payload.(string); ok {
				a.openGraphNode(graph.NoteNodeID(nid))
			}
		case "link":
			if lnk, ok := res.Picked.Payload.(domain.Link); ok {
				return a.openLinkTarget(lnk)
			}
		}

	case ModalAddProject:
		pathVal, name, desc, rawTags := res.Values[0], res.Values[1], res.Values[2], res.Values[3]
		proj, err := a.store.AddProject(domain.Project{
			Name:        name,
			Path:        pathVal,
			Description: desc,
			Tags:        parseCommaTags(rawTags),
		})
		if err != nil {
			a.modal.SetError(err.Error())
			return nil
		}
		a.modal.Close()
		a.activeProjectID = proj.ID
		a.mode = ViewProjects
		return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Projeto "+proj.Name+" adicionado!", false))

	case ModalEditProject:
		pathVal, name, desc, rawTags := res.Values[0], res.Values[1], res.Values[2], res.Values[3]
		if err := a.store.UpdateProject(domain.Project{
			ID:          a.activeProjectID,
			Name:        name,
			Path:        pathVal,
			Description: desc,
			Tags:        parseCommaTags(rawTags),
		}); err != nil {
			a.modal.SetError(err.Error())
			return nil
		}
		a.modal.Close()
		return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Projeto atualizado!", false))

	case ModalAddNoteSource:
		pathVal, name, rec := res.Values[0], res.Values[1], res.Values[2]
		if err := a.store.AddNoteSource(domain.NoteSource{
			Name:      name,
			Path:      pathVal,
			Recursive: rec == "sim",
		}); err != nil {
			a.modal.SetError(err.Error())
			return nil
		}
		a.modal.Close()
		a.mode = ViewNotes
		return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Fonte de notas referenciada!", false))

	case ModalCreateNote:
		dir, file, title := res.Values[0], res.Values[1], res.Values[2]
		createdPath, err := notes.CreateNote(dir, file, title)
		if err != nil {
			a.modal.SetError(err.Error())
			return nil
		}
		linkedToProj := false
		if a.mode == ViewProjects && a.activeProjectID != "" {
			if err := a.store.LinkNoteToProject(createdPath, a.activeProjectID); err == nil {
				linkedToProj = true
			}
		}
		// Only register a new NoteSource when the created note isn't already covered by an existing source or project link.
		if !linkedToProj && !a.store.CoversNotePath(createdPath) {
			_ = a.store.AddNoteSource(domain.NoteSource{
				Path:      store.ContractHome(store.CanonicalPath(dir)),
				Recursive: true,
			})
		}
		a.modal.Close()
		a.activeNoteID = createdPath
		a.mode = ViewNotes
		a.focus = FocusMain
		a.applyLoadedData(a.scanWorkspace())
		a.sidebar.SetActiveNote(createdPath)
		return tea.Batch(a.noteView.StartEditing(), a.setToast("Nota criada: "+store.ContractHome(createdPath), false))

	case ModalAddCommand:
		name, runStr, modeStr, scopeStr, workDir := res.Values[0], res.Values[1], res.Values[2], res.Values[3], res.Values[4]
		cmdSpec := domain.Command{
			Name:    name,
			Run:     runStr,
			Mode:    domain.CommandMode(modeStr),
			WorkDir: workDir,
		}
		var err error
		switch scopeStr {
		case "item atual":
			kind, entityID, _ := a.activeItemTarget()
			switch {
			case kind == graph.NodeProject && entityID != "":
				err = a.store.AddProjectCommand(entityID, cmdSpec)
			case kind == graph.NodeNote && entityID != "":
				err = a.store.AddNoteCommand(entityID, cmdSpec)
			default:
				cmdSpec.Scope = domain.ScopeAny
				err = a.store.AddGlobalCommand(cmdSpec)
			}
		case "global (project)":
			cmdSpec.Scope = domain.ScopeProject
			err = a.store.AddGlobalCommand(cmdSpec)
		case "global (note)":
			cmdSpec.Scope = domain.ScopeNote
			err = a.store.AddGlobalCommand(cmdSpec)
		default:
			cmdSpec.Scope = domain.ScopeAny
			err = a.store.AddGlobalCommand(cmdSpec)
		}
		if err != nil {
			a.modal.SetError(err.Error())
			return nil
		}
		a.modal.Close()
		return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Comando "+cmdSpec.Name+" salvo!", false))

	case ModalTreeDepth:
		depthStr, showAll := res.Values[0], res.Values[1]
		depth, err := strconv.Atoi(strings.TrimSpace(depthStr))
		if err != nil || depth < 1 || depth > 20 {
			a.modal.SetError("Informe uma profundidade entre 1 e 20.")
			return nil
		}
		a.modal.Close()
		extra := ""
		if showAll == "sim" {
			extra = " -a"
		}
		cmdSpec := domain.Command{
			ID:   "project-tree-custom",
			Name: fmt.Sprintf("Árvore (tree -L %d)", depth),
			Run:  fmt.Sprintf("tree -L %d%s -I '.git|node_modules|vendor|target|.venv|__pycache__|dist|build' {{dir}}", depth, extra),
			Mode: domain.CommandModePanel,
		}
		var vars runner.ContextVars
		if p, idx := a.store.FindProject(a.activeProjectID); idx != -1 {
			pDir := store.CanonicalPath(p.Path)
			vars = runner.ContextVars{Path: pDir, Dir: pDir, Name: p.Name}
		} else {
			vars = a.currentContextVars("")
		}
		return a.executeCommand(cmdSpec, vars)

	case ModalAddLink:
		label, urlVal, kind := res.Values[0], res.Values[1], res.Values[2]
		lnk := domain.Link{Label: label, URL: urlVal, Kind: kind}
		var err error
		targetKind, entityID, _ := a.activeItemTarget()
		switch {
		case targetKind == graph.NodeProject && entityID != "":
			err = a.store.AddProjectLink(entityID, lnk)
		case targetKind == graph.NodeNote && entityID != "":
			err = a.store.AddNoteLink(entityID, lnk)
		default:
			err = fmt.Errorf("nenhum projeto ou nota selecionado")
		}
		if err != nil {
			a.modal.SetError(err.Error())
			return nil
		}
		a.modal.Close()
		return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Link adicionado!", false))

	case ModalLinkRelation:
		if res.Picked == nil {
			return nil
		}
		// Linking from Projects or from a Project node in Graph.
		if strings.HasPrefix(res.Picked.ID, "link-note:") && a.activeProjectID != "" {
			if notePath, ok := res.Picked.Payload.(string); ok {
				if err := a.store.LinkNoteToProject(notePath, a.activeProjectID); err != nil {
					return a.setToast(err.Error(), true)
				}
				return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Nota vinculada ao projeto!", false))
			}
		} else if a.activeNoteID != "" {
			if res.Picked.Kind == "proj" {
				if pid, ok := res.Picked.Payload.(string); ok {
					if err := a.store.LinkNoteToProject(a.activeNoteID, pid); err != nil {
						return a.setToast(err.Error(), true)
					}
					return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Nota vinculada ao projeto!", false))
				}
			} else if targetNote, ok := res.Picked.Payload.(string); ok {
				if err := a.store.LinkNotes(a.activeNoteID, targetNote); err != nil {
					return a.setToast(err.Error(), true)
				}
				return tea.Batch(a.reloadWorkspaceCmd(), a.setToast("Notas relacionadas no grafo!", false))
			}
		}
	}
	return nil
}

func (a *AppModel) openLogsExternal() tea.Cmd {
	lp := a.ensureLogFile()
	vars := runner.ContextVars{
		Path: lp,
		Dir:  filepath.Dir(lp),
		Name: filepath.Base(lp),
		File: lp,
	}
	editor := strings.TrimSpace(a.store.Config.Settings.Editor)
	if editor == "" {
		editor = "zed"
	}
	return a.executeCommand(quickEditorCommand(editor, vars), vars)
}

func (a *AppModel) viewLogsInPanel() tea.Cmd {
	lp := a.ensureLogFile()
	vars := runner.ContextVars{
		Path: lp,
		Dir:  filepath.Dir(lp),
		Name: filepath.Base(lp),
		File: lp,
	}
	return a.executeCommand(domain.Command{
		ID:   "view-logs",
		Name: "logs.txt",
		Run:  "tail -n 200 {{path}}",
		Mode: domain.CommandModePanel,
	}, vars)
}

func (a *AppModel) ensureLogFile() string {
	lp := logging.Path()
	if _, err := os.Stat(lp); err != nil {
		_ = os.MkdirAll(filepath.Dir(lp), 0o755)
		_ = os.WriteFile(lp, []byte(""), 0o644)
	}
	return lp
}

func parseCommaTags(raw string) []string {
	var tags []string
	for _, t := range strings.Split(raw, ",") {
		t = strings.TrimSpace(strings.TrimPrefix(t, "#"))
		if t != "" {
			tags = append(tags, t)
		}
	}
	return tags
}

func (a *AppModel) View() tea.View {
	content := a.renderBase()
	if a.modal.Active() {
		content = a.modal.View(a.styles, a.width, a.height)
	}

	v := tea.NewView(content)
	v.AltScreen = true
	v.WindowTitle = "my-manager"
	return v
}

func (a *AppModel) renderBase() string {
	topBar := a.renderTopBar()

	var middle string
	if a.mode == ViewGraph {
		middle = a.graphView.View(a.styles, a.focus == FocusMain)
	} else {
		left := a.sidebar.View(a.mode, a.styles, a.focus == FocusSidebar)
		var right string
		if a.mode == ViewProjects {
			right = a.projectView.View(a.styles, a.focus == FocusMain)
		} else {
			right = a.noteView.View(a.styles, a.focus == FocusMain)
		}
		middle = lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right)
	}

	sections := []string{topBar, middle}
	if a.outputPanel.Visible {
		sections = append(sections, a.outputPanel.View(a.styles, a.focus == FocusOutput))
	}
	sections = append(sections, a.renderStatusBar())
	return lipgloss.JoinVertical(lipgloss.Left, sections...)
}

func (a *AppModel) renderTopBar() string {
	tabs := []struct {
		m     ViewMode
		label string
	}{
		{ViewProjects, "1 Projetos"},
		{ViewNotes, "2 Notas"},
		{ViewGraph, "3 Grafo"},
	}
	var tabStrs []string
	for _, tb := range tabs {
		if tb.m == a.mode {
			tabStrs = append(tabStrs, a.styles.TabActive.Render(tb.label))
		} else {
			tabStrs = append(tabStrs, a.styles.TabInactive.Render(tb.label))
		}
	}

	left := a.styles.Brand.Render("my-manager") + "  " + strings.Join(tabStrs, " ")
	runningBadge := ""
	if a.outputPanel.HasRunning() {
		runningBadge = lipgloss.NewStyle().Foreground(colWarn).Bold(true).Render("● cmd ") + " "
	}
	right := runningBadge + a.styles.ItemMuted.Render("[/] Buscar  [Ctrl+P] Paleta  [`] Output  [?] Ajuda")

	gap := a.width - lipgloss.Width(left) - lipgloss.Width(right) - 2
	if gap < 1 {
		return a.styles.TopBar.Width(a.width).Render(Truncate(left, max(10, a.width-2)))
	}
	return a.styles.TopBar.Width(a.width).Render(left + strings.Repeat(" ", gap) + right)
}

func (a *AppModel) renderStatusBar() string {
	var left string
	if a.toastText != "" {
		if a.toastErr {
			left = a.styles.ToastErr.Render("✗ " + a.toastText)
		} else {
			left = a.styles.ToastOK.Render("✓ " + a.toastText)
		}
	} else {
		left = a.styles.ItemMuted.Render(fmt.Sprintf("%d projetos · %d notas · config: %s",
			len(a.store.Config.Projects),
			len(a.notesList),
			store.ContractHome(a.store.Path),
		))
	}
	right := a.styles.ItemMuted.Render("a add · d rem · e edit · o abrir · m modo · q sair")
	gap := a.width - lipgloss.Width(left) - lipgloss.Width(right) - 2
	if gap < 1 {
		return a.styles.StatusBar.Width(a.width).Render(Truncate(left, max(10, a.width-2)))
	}
	return a.styles.StatusBar.Width(a.width).Render(left + strings.Repeat(" ", gap) + right)
}
