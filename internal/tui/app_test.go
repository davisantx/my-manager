package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/davisantx/my-manager/internal/domain"
	"github.com/davisantx/my-manager/internal/logging"
	"github.com/davisantx/my-manager/internal/notes"
	"github.com/davisantx/my-manager/internal/runner"
	"github.com/davisantx/my-manager/internal/store"
)

func keyMsg(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "ctrl+s":
		return tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
	case "ctrl+p":
		return tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "ctrl+x":
		return tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}
	default:
		rs := []rune(s)
		return tea.KeyPressMsg{Code: rs[0], Text: s}
	}
}

func TestAppNavigationGraphEditAndPanelCommand(t *testing.T) {
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "demo-proj")
	notesDir := filepath.Join(tmp, "notes")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(notesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "go.mod"), []byte("module demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "README.md"), []byte("# Demo Proj\n\nDocumentação do projeto.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	noteA, err := notes.CreateNote(notesDir, "arquitetura.md", "Arquitetura")
	if err != nil {
		t.Fatal(err)
	}
	if err := notes.SaveNote(noteA, "# Arquitetura\n\nConecta com [[ideias]].\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := notes.CreateNote(notesDir, "ideias.md", "Ideias"); err != nil {
		t.Fatal(err)
	}

	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	proj, err := st.AddProject(domain.Project{
		Name:        "Demo Proj",
		Path:        projDir,
		Description: "Projeto de teste",
		Tags:        []string{"go"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddProjectCommand(proj.ID, domain.Command{
		Name: "Echo Test",
		Run:  "echo panel-works",
		Mode: domain.CommandModePanel,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddNoteSource(domain.NoteSource{Name: "Notas", Path: notesDir, Recursive: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.LinkNoteToProject(noteA, proj.ID); err != nil {
		t.Fatal(err)
	}

	app := NewApp(st)
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 36})

	// 1. Projects view renders cleanly.
	v := app.View()
	if !v.AltScreen {
		t.Fatalf("expected AltScreen=true")
	}
	if !strings.Contains(v.Content, "Demo Proj") {
		t.Fatalf("expected project name in initial view")
	}

	// 2. Switch to Notes tab ('2') and verify note + relations render.
	app.Update(keyMsg("2"))
	vNotes := app.View()
	if !strings.Contains(vNotes.Content, "Arquitetura") {
		t.Fatalf("expected note title in Notes view")
	}

	// 3. Switch to Graph tab ('3') and verify Braille graph renders without panic.
	app.Update(keyMsg("3"))
	vGraph := app.View()
	if !strings.Contains(vGraph.Content, "Grafo") {
		t.Fatalf("expected Graph header in Graph view")
	}

	// 4. Open Command Palette (Ctrl+P) and close with Esc.
	app.Update(keyMsg("ctrl+p"))
	if !app.modal.Active() || app.modal.Kind != ModalCommandPalette {
		t.Fatalf("expected CommandPalette modal to open")
	}
	app.Update(keyMsg("esc"))
	if app.modal.Active() {
		t.Fatalf("expected modal to close on Esc")
	}

	// 5. Execute embedded panel command and drain its streamed events.
	app.Update(keyMsg("1"))
	cmd := app.executeCommand(domain.Command{
		Name: "Echo Test",
		Run:  "echo panel-works",
		Mode: domain.CommandModePanel,
	}, app.currentContextVars(""))
	if cmd == nil {
		t.Fatalf("expected non-nil tea.Cmd from executeCommand")
	}
	if !app.outputPanel.Visible {
		t.Fatalf("expected output panel to become visible")
	}

	// Drain panel events manually through Update loop.
	run := app.outputPanel.CurrentRun()
	if run == nil || run.Session == nil {
		t.Fatalf("expected active panel session")
	}
	for ev := range run.Session.Events {
		app.Update(panelEventMsg{event: ev, session: nil})
	}
	if !strings.Contains(run.Output.String(), "panel-works") {
		t.Fatalf("expected captured command output, got %q", run.Output.String())
	}

	// 6. Test unified contextual verbs across Projects, Notes and Graph.
	app.Update(keyMsg("1"))
	app.focus = FocusMain
	// 'm' cycles Project sub-tabs: Overview -> README -> Arquivos -> Comandos -> Links.
	if app.projectView.tab != ProjTabOverview {
		t.Fatalf("expected ProjTabOverview initially")
	}
	app.Update(keyMsg("m"))
	if app.projectView.tab != ProjTabReadme {
		t.Fatalf("expected 'm' to switch to ProjTabReadme")
	}
	readmeView := app.View().Content
	if !strings.Contains(readmeView, "README.md") || !strings.Contains(readmeView, "Documentação") {
		t.Fatalf("expected rendered README.md content in README sub-tab, got:\n%s", app.projectView.readmeVP.GetContent())
	}
	app.Update(keyMsg("m"))
	if app.projectView.tab != ProjTabFiles {
		t.Fatalf("expected 'm' to switch to ProjTabFiles")
	}
	app.Update(keyMsg("m"))
	if app.projectView.tab != ProjTabCommands {
		t.Fatalf("expected 'm' to switch to ProjTabCommands")
	}
	// 'a' in Comandos opens ModalAddCommand directly.
	app.Update(keyMsg("a"))
	if !app.modal.Active() || app.modal.Kind != ModalAddCommand {
		t.Fatalf("expected 'a' in Comandos tab to open ModalAddCommand, got %v", app.modal.Kind)
	}
	app.Update(keyMsg("esc"))
	// 'e' in Projects opens ModalEditProject.
	app.Update(keyMsg("e"))
	if !app.modal.Active() || app.modal.Kind != ModalEditProject {
		t.Fatalf("expected 'e' in Projects to open ModalEditProject, got %v", app.modal.Kind)
	}
	app.Update(keyMsg("esc"))

	// In Notes, 'm' toggles Preview <-> Metadados, 'a' opens contextual Add menu, 'e' opens inline editor.
	app.Update(keyMsg("2"))
	app.focus = FocusMain
	app.Update(keyMsg("m"))
	if app.noteView.mode != NoteModeMeta {
		t.Fatalf("expected 'm' in Notes to switch to NoteModeMeta")
	}
	app.Update(keyMsg("a"))
	if !app.modal.Active() || app.modal.Kind != ModalContextAdd {
		t.Fatalf("expected 'a' in Notes to open ModalContextAdd, got %v", app.modal.Kind)
	}
	app.Update(keyMsg("esc"))
	app.Update(keyMsg("m")) // back to preview

	// In Graph, 'm' toggles Global <-> Local and 'f' cycles Todos -> Conectados -> Só Notas.
	app.Update(keyMsg("3"))
	app.Update(keyMsg("m"))
	if !app.graphView.localMode {
		t.Fatalf("expected 'm' in Graph to enable local mode")
	}
	app.Update(keyMsg("f"))
	if app.graphView.filter != GraphFilterConnected {
		t.Fatalf("expected first 'f' in Graph to switch to GraphFilterConnected")
	}
	app.Update(keyMsg("f"))
	if app.graphView.filter != GraphFilterNotesOnly || app.graphView.includeProjects {
		t.Fatalf("expected second 'f' in Graph to switch to GraphFilterNotesOnly")
	}

	// 7. Test embedded note editor save flow.
	app.Update(keyMsg("2"))
	app.focus = FocusMain
	app.Update(keyMsg("e"))
	if !app.noteView.IsEditing() {
		t.Fatalf("expected editor mode active after pressing 'e'")
	}
	app.noteView.editor.SetValue("# Arquitetura Atualizada\n\nSalvo via TUI.\n")
	app.Update(keyMsg("ctrl+s"))
	savedBytes, err := os.ReadFile(app.activeNoteID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(savedBytes), "Arquitetura Atualizada") {
		t.Fatalf("expected updated note content on disk, got %q", string(savedBytes))
	}
}

func TestAppLayoutFitsTerminalBounds(t *testing.T) {
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "proj")
	notesDir := filepath.Join(tmp, "notes")
	_ = os.MkdirAll(projDir, 0o755)
	_ = os.MkdirAll(notesDir, 0o755)
	n1, _ := notes.CreateNote(notesDir, "a.md", "Nota A")
	_ = notes.SaveNote(n1, "# Nota A\n\nLink para [[b]].\n")
	_, _ = notes.CreateNote(notesDir, "b.md", "Nota B")

	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := st.AddProject(domain.Project{Name: "Proj", Path: projDir, Description: "Descrição de teste", Tags: []string{"go", "tui"}})
	for i := 0; i < 20; i++ {
		_, _ = st.AddProject(domain.Project{Name: fmt.Sprintf("Extra Project %02d", i), Path: projDir})
		np, _ := notes.CreateNote(notesDir, fmt.Sprintf("extra-%02d.md", i), fmt.Sprintf("Nota Extra %02d", i))
		_ = notes.SaveNote(np, "# Nota\n\n"+strings.Repeat("Linha longa de teste com [[a]] e [[b]] para verificar wrap.\n", 25))
	}
	_ = st.AddNoteSource(domain.NoteSource{Name: "Notes", Path: notesDir, Recursive: true})
	_ = st.LinkNoteToProject(n1, p.ID)

	sizes := [][2]int{{80, 24}, {120, 36}}
	for _, sz := range sizes {
		w, h := sz[0], sz[1]
		app := NewApp(st)
		app.Update(tea.WindowSizeMsg{Width: w, Height: h})

		for _, key := range []string{"1", "2", "3"} {
			app.Update(keyMsg(key))
			for _, outputOn := range []bool{false, true} {
				app.outputPanel.Visible = outputOn
				app.resize()
				rendered := app.View().Content
				lines := strings.Split(rendered, "\n")
				if len(lines) > h {
					t.Errorf("size %dx%d view=%s output=%v exceeded height: got %d lines (max %d)", w, h, key, outputOn, len(lines), h)
				}
				for li, ln := range lines {
					if lw := lipgloss.Width(ln); lw > w {
						t.Errorf("size %dx%d view=%s output=%v line %d exceeded width: got %d (max %d)", w, h, key, outputOn, li, lw, w)
						break
					}
				}
			}
		}
	}
}

func TestQuickEditorOpensNoteDirectoryInZed(t *testing.T) {
	noteVars := runner.ContextVars{
		Path: "/home/user/notes/sub/ideia.md",
		Dir:  "/home/user/notes/sub",
		Name: "Ideia",
	}
	cmd := quickEditorCommand("zed", noteVars)
	got := runner.ExpandCommand(cmd.Run, noteVars)
	want := "zed --new /home/user/notes/sub /home/user/notes/sub/ideia.md"
	if got != want {
		t.Fatalf("unexpected zed command for note:\ngot:  %s\nwant: %s", got, want)
	}

	projVars := runner.ContextVars{
		Path: "/home/user/code/app",
		Dir:  "/home/user/code/app",
		Name: "App",
	}
	cmdProj := quickEditorCommand("zed", projVars)
	gotProj := runner.ExpandCommand(cmdProj.Run, projVars)
	wantProj := "zed --new /home/user/code/app"
	if gotProj != wantProj {
		t.Fatalf("unexpected zed command for project:\ngot:  %s\nwant: %s", gotProj, wantProj)
	}
}

func TestNotesSidebarFolderContextVars(t *testing.T) {
	tmp := t.TempDir()
	notesDir := filepath.Join(tmp, "notes")
	_ = os.MkdirAll(notesDir, 0o755)
	_, _ = notes.CreateNote(notesDir, "a.md", "A")

	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.AddNoteSource(domain.NoteSource{Name: "notes", Path: notesDir, Recursive: true})

	app := NewApp(st)
	app.Update(keyMsg("2"))
	app.focus = FocusSidebar
	// Cursor starts on the top-level folder row "notes".
	vars := app.currentContextVars("")
	canonDir := store.CanonicalPath(notesDir)
	if vars.Dir != canonDir || vars.Path != canonDir {
		t.Fatalf("expected folder context %q, got dir=%q path=%q", canonDir, vars.Dir, vars.Path)
	}
}

func TestAddProjectAndNoteSourceAutoNamePlaceholder(t *testing.T) {
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "cool-repo")
	_ = os.MkdirAll(projDir, 0o755)

	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	app := NewApp(st)

	// Open Add Project form: Path is field 0, Name (optional) is field 1 with live auto placeholder.
	app.openAddProjectModal()
	app.modal.fields[0].input.SetValue(projDir)
	app.modal.refreshAutoPlaceholders()
	if got := app.modal.fields[1].input.Placeholder; got != "auto: cool-repo" {
		t.Fatalf("expected live placeholder 'auto: cool-repo', got %q", got)
	}

	// Submit with empty name -> auto-fills project name from directory.
	res := app.modal.submitForm()
	app.handleModalSubmit(res)
	if len(st.Config.Projects) != 1 || st.Config.Projects[0].Name != "cool-repo" {
		t.Fatalf("expected auto-named project 'cool-repo', got %+v", st.Config.Projects)
	}
}

func TestTreeDepthModalExecutesInOutputPanel(t *testing.T) {
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "tree-demo")
	_ = os.MkdirAll(filepath.Join(projDir, "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(projDir, "sub", "hello.txt"), []byte("hi"), 0o644)

	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AddProject(domain.Project{Name: "TreeDemo", Path: projDir})

	app := NewApp(st)
	app.openTreeDepthModal()
	if !app.modal.Active() || app.modal.Kind != ModalTreeDepth {
		t.Fatalf("expected ModalTreeDepth active")
	}
	app.modal.fields[0].input.SetValue("2")
	res := app.modal.submitForm()
	app.handleModalSubmit(res)

	if app.modal.Active() {
		t.Fatalf("expected modal closed after valid depth")
	}
	if !app.outputPanel.Visible {
		t.Fatalf("expected output panel visible after running tree -L")
	}
	run := app.outputPanel.CurrentRun()
	if run == nil || run.Session == nil {
		t.Fatalf("expected active tree run session")
	}
	for ev := range run.Session.Events {
		app.Update(panelEventMsg{event: ev, session: nil})
	}
	if !strings.Contains(run.Command, "tree -L 2") {
		t.Fatalf("expected tree -L 2 command, got %q", run.Command)
	}
}

func TestCommandPaletteIncludesAndViewsLogs(t *testing.T) {
	tmp := t.TempDir()
	logPath := filepath.Join(tmp, "logs.txt")
	if _, err := logging.Init(logPath, false); err != nil {
		t.Fatal(err)
	}
	defer logging.Close()
	logging.Info("marker-log-entry", "ok", true)

	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	app := NewApp(st)
	app.openCommandPalette()

	var foundView, foundOpen bool
	for _, it := range app.modal.allItems {
		if it.ID == "act:view-logs" {
			foundView = true
		}
		if it.ID == "act:open-logs" {
			foundOpen = true
		}
	}
	if !foundView || !foundOpen {
		t.Fatalf("expected log actions in command palette: view=%v open=%v", foundView, foundOpen)
	}

	app.modal.Close()
	app.dispatchActionID("act:view-logs")
	run := app.outputPanel.CurrentRun()
	if run == nil || run.Session == nil {
		t.Fatalf("expected logs panel session")
	}
	for ev := range run.Session.Events {
		app.Update(panelEventMsg{event: ev, session: nil})
	}
	if !strings.Contains(run.Output.String(), "marker-log-entry") {
		t.Fatalf("expected log entry inside Output Panel, got:\n%s", run.Output.String())
	}
}

func TestTruncatePreservesANSIAndDisplayWidth(t *testing.T) {
	st := DefaultStyles()
	styled := st.BadgeProject.Render("◈ meu-projeto") + "  " + st.ItemMuted.Render("~/code/app")
	// Visible width is 25; should NOT be truncated when maxWidth=30 even though raw string length > 60 due to ANSI escapes.
	got := Truncate(styled, 30)
	if lipgloss.Width(got) != lipgloss.Width(styled) {
		t.Fatalf("ANSI string was prematurely truncated: width got=%d want=%d", lipgloss.Width(got), lipgloss.Width(styled))
	}
	cut := Truncate(styled, 10)
	if w := lipgloss.Width(cut); w > 10 {
		t.Fatalf("Truncate exceeded target width: got=%d max=10", w)
	}
	if strings.Contains(cut, "\x1b[") && !strings.HasSuffix(cut, "\x1b[m") && !strings.HasSuffix(cut, "\x1b[0m") && !strings.Contains(cut, "…") {
		t.Fatalf("unexpected malformed ANSI truncation: %q", cut)
	}
}

func TestGraphLocalModeTabCyclesAllVisibleNodes(t *testing.T) {
	tmp := t.TempDir()
	notesDir := filepath.Join(tmp, "notes")
	_ = os.MkdirAll(notesDir, 0o755)
	nA, _ := notes.CreateNote(notesDir, "a.md", "Nota A")
	nB, _ := notes.CreateNote(notesDir, "b.md", "Nota B")
	nC, _ := notes.CreateNote(notesDir, "c.md", "Nota C")
	_ = notes.SaveNote(nA, "# Nota A\n\n[[b]] [[c]]\n")
	_ = notes.SaveNote(nB, "# Nota B\n\n[[a]]\n")
	_ = notes.SaveNote(nC, "# Nota C\n\n[[a]]\n")

	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.AddNoteSource(domain.NoteSource{Name: "notes", Path: notesDir, Recursive: true})

	app := NewApp(st)
	app.Update(keyMsg("3"))
	app.Update(keyMsg("m")) // enable local mode

	seen := map[string]bool{}
	for i := 0; i < 4; i++ {
		if node, ok := app.graphView.SelectedNode(); ok {
			seen[node.ID] = true
		}
		app.Update(keyMsg("tab"))
	}
	if len(seen) != 3 {
		t.Fatalf("expected Tab in Local Graph mode to visit all 3 nodes without oscillating, visited %d: %v", len(seen), seen)
	}
}

func TestCtrlCQuitsFromModalAndCancelsAllRuns(t *testing.T) {
	tmp := t.TempDir()
	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	app := NewApp(st)

	// Start two background panel commands; only the second is Active.
	app.executeCommand(domain.Command{Name: "Sleep1", Run: "sleep 10", Mode: domain.CommandModePanel}, runner.ContextVars{Dir: tmp})
	app.executeCommand(domain.Command{Name: "Sleep2", Run: "sleep 10", Mode: domain.CommandModePanel}, runner.ContextVars{Dir: tmp})
	if len(app.outputPanel.Runs) != 2 {
		t.Fatalf("expected 2 runs")
	}

	// Open a modal and press Ctrl+C -> must quit and cancel BOTH runs.
	app.openCommandPalette()
	if !app.modal.Active() {
		t.Fatalf("expected modal active")
	}
	_, cmd := app.Update(keyMsg("ctrl+c"))
	if cmd == nil {
		t.Fatalf("expected tea.Quit cmd on Ctrl+C inside modal")
	}

	// Drain both sessions to confirm both terminate promptly.
	for _, r := range app.outputPanel.Runs {
		for range r.Session.Events {
		}
	}
}

func TestReloadWorkspaceConcurrentCloneNoRace(t *testing.T) {
	tmp := t.TempDir()
	notesDir := filepath.Join(tmp, "notes")
	_ = os.MkdirAll(notesDir, 0o755)
	n1, _ := notes.CreateNote(notesDir, "a.md", "A")

	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.AddNoteSource(domain.NoteSource{Name: "notes", Path: notesDir, Recursive: true})

	app := NewApp(st)
	reloadCmd := app.reloadWorkspaceCmd()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = reloadCmd()
	}()
	// Mutate store concurrently while background scan executes on cloned snapshot.
	_ = st.AddNoteLink(n1, domain.Link{Label: "Concurrent", URL: "https://example.com"})
	<-done
}

func TestSidebarExpandsNestedNoteAndFrontmatterWarning(t *testing.T) {
	tmp := t.TempDir()
	notesDir := filepath.Join(tmp, "notes")
	subDir := filepath.Join(notesDir, "deep", "nested")
	_ = os.MkdirAll(subDir, 0o755)
	deepNote, _ := notes.CreateNote(subDir, "leaf.md", "Leaf")
	_ = notes.SaveNote(deepNote, "---\ntitle: Leaf\nlinks:\n  - label: FM Link\n    url: https://example.com\n---\n\n# Leaf\n")

	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.AddNoteSource(domain.NoteSource{Name: "notes", Path: notesDir, Recursive: true})

	app := NewApp(st)
	// Collapse root and jump directly to nested note -> ancestors must auto-expand.
	app.sidebar.expandedDirs[store.CanonicalPath(notesDir)] = false
	app.sidebar.SetActiveNote(deepNote)
	found := false
	for _, r := range app.sidebar.noteRows {
		if r.kind == rowTreeNote && r.noteID == deepNote {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected SetActiveNote to auto-expand ancestor folders for nested note")
	}

	// Attempting to remove a frontmatter-defined link should warn clearly instead of claiming success.
	app.activeNoteID = deepNote
	app.handleNoteAction(NoteViewAction{RemoveLink: &domain.Link{Label: "FM Link", URL: "https://example.com"}})
	if !app.toastErr || !strings.Contains(app.toastText, "frontmatter") {
		t.Fatalf("expected frontmatter warning toast, got err=%v text=%q", app.toastErr, app.toastText)
	}
}

func TestCompactTerminalBoundsAllSubTabsAndModals(t *testing.T) {
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "proj")
	notesDir := filepath.Join(tmp, "notes")
	_ = os.MkdirAll(projDir, 0o755)
	_ = os.MkdirAll(notesDir, 0o755)
	_ = os.WriteFile(filepath.Join(projDir, "README.md"), []byte("# Proj\n\n"+strings.Repeat("Linha de documentação.\n", 30)), 0o644)
	n1, _ := notes.CreateNote(notesDir, "n1.md", "Nota Muito Longa Para Testar Truncamento Em Terminais Estreitos")
	_ = notes.SaveNote(n1, "# Titulo\n\n"+strings.Repeat("Parágrafo de teste.\n", 20))

	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := st.AddProject(domain.Project{Name: "ProjetoComNomeLongo", Path: projDir, Description: "Descrição longa"})
	_ = st.AddProjectLink(p.ID, domain.Link{Label: "GitHub", URL: "https://github.com/example/repo"})
	_ = st.AddNoteSource(domain.NoteSource{Name: "notes", Path: notesDir, Recursive: true})

	for _, sz := range [][2]int{{60, 18}, {80, 24}} {
		w, h := sz[0], sz[1]
		app := NewApp(st)
		app.Update(tea.WindowSizeMsg{Width: w, Height: h})

		// Check all 5 Project sub-tabs with Output Panel off and on.
		app.Update(keyMsg("1"))
		app.focus = FocusMain
		for tab := 0; tab < projectSubTabCount; tab++ {
			for _, outOn := range []bool{false, true} {
				app.outputPanel.Visible = outOn
				app.resize()
				rendered := app.View().Content
				lines := strings.Split(rendered, "\n")
				if len(lines) > h {
					t.Errorf("%dx%d projTab=%d out=%v height overflow: %d > %d", w, h, tab, outOn, len(lines), h)
				}
				for li, ln := range lines {
					if lw := lipgloss.Width(ln); lw > w {
						t.Errorf("%dx%d projTab=%d out=%v line %d width overflow: %d > %d", w, h, tab, outOn, li, lw, w)
						break
					}
				}
			}
			app.Update(keyMsg("m"))
		}

		// Check Help, Command Palette, AddProject, and AddCommand (5 fields) modals fit within bounds.
		for _, openFn := range []func(){
			func() { app.modal.OpenHelp() },
			func() { app.openCommandPalette() },
			func() { app.openAddProjectModal() },
			func() { app.openAddCommandModal() },
		} {
			openFn()
			rendered := app.View().Content
			lines := strings.Split(rendered, "\n")
			if len(lines) > h {
				t.Errorf("%dx%d modal=%v height overflow: %d > %d", w, h, app.modal.Kind, len(lines), h)
			}
			for li, ln := range lines {
				if lw := lipgloss.Width(ln); lw > w {
					t.Errorf("%dx%d modal=%v line %d width overflow: %d > %d", w, h, app.modal.Kind, li, lw, w)
					break
				}
			}
			app.modal.Close()
		}
	}
}

func TestDenseGraphAutoZoomAndCameraFollow(t *testing.T) {
	tmp := t.TempDir()
	notesDir := filepath.Join(tmp, "notes")
	_ = os.MkdirAll(notesDir, 0o755)
	for i := 0; i < 36; i++ {
		p, _ := notes.CreateNote(notesDir, fmt.Sprintf("nota-%02d.md", i), fmt.Sprintf("Nota %02d", i))
		if i < 6 {
			_ = notes.SaveNote(p, fmt.Sprintf("# Nota %02d\n\n[[nota-%02d]]\n", i, (i+1)%6))
		}
	}

	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.AddNoteSource(domain.NoteSource{Name: "notes", Path: notesDir, Recursive: true})

	app := NewApp(st)
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	app.Update(keyMsg("3"))

	// Dense graph (>22 nodes) should auto-zoom to a readable level focused on the selected node.
	if app.graphView.zoom <= 1.1 {
		t.Fatalf("expected auto-zoom > 1.1 on 36-node graph, got %.2f", app.graphView.zoom)
	}

	// Pressing '0' resets to full panoramic overview (1.0x).
	app.Update(keyMsg("0"))
	if app.graphView.zoom != 1.0 {
		t.Fatalf("expected '0' to reset zoom to 1.0, got %.2f", app.graphView.zoom)
	}

	// Pressing 'f' switches to Connected filter, hiding the 30 isolated notes.
	app.Update(keyMsg("f"))
	if len(app.graphView.nodes) != 6 {
		t.Fatalf("expected Connected filter to show only 6 linked notes, got %d", len(app.graphView.nodes))
	}
}

func TestCtrlXStopsBackgroundRunAndForceKillsOnSecondPress(t *testing.T) {
	tmp := t.TempDir()
	st, _, err := store.Load(filepath.Join(tmp, "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	app := NewApp(st)

	// Run 1: long stubborn process ignoring SIGTERM.
	app.executeCommand(domain.Command{Name: "Stubborn", Run: "trap '' TERM; sleep 30", Mode: domain.CommandModePanel}, runner.ContextVars{Dir: tmp})
	// Run 2: fast command that finishes and becomes Active.
	app.executeCommand(domain.Command{Name: "Fast", Run: "echo fast", Mode: domain.CommandModePanel}, runner.ContextVars{Dir: tmp})
	for ev := range app.outputPanel.Runs[1].Session.Events {
		app.Update(panelEventMsg{event: ev, session: nil})
	}
	if app.outputPanel.Active != 1 {
		t.Fatalf("expected Active=1 (Fast), got %d", app.outputPanel.Active)
	}

	// First Ctrl+X must locate Run 0 (even though Run 1 is Active) and start stopping it.
	app.Update(keyMsg("ctrl+x"))
	if app.outputPanel.Active != 0 {
		t.Fatalf("expected Ctrl+X to switch focus to running command 0, got Active=%d", app.outputPanel.Active)
	}
	if !app.outputPanel.Runs[0].Session.Stopping() {
		t.Fatalf("expected Run 0 to be marked Stopping after first Ctrl+X")
	}

	// Second Ctrl+X forces immediate SIGKILL.
	app.Update(keyMsg("ctrl+x"))
	if !strings.Contains(app.toastText, "SIGKILL") {
		t.Fatalf("expected second Ctrl+X toast to mention SIGKILL, got %q", app.toastText)
	}
	if !app.outputPanel.Runs[0].Session.Wait(1 * time.Second) {
		t.Fatalf("expected Run 0 to terminate immediately after second Ctrl+X ForceKill")
	}

	// Shutdown must also synchronously reap any stubborn processes.
	app.executeCommand(domain.Command{Name: "Stubborn2", Run: "trap '' TERM; sleep 30", Mode: domain.CommandModePanel}, runner.ContextVars{Dir: tmp})
	app.Shutdown()
	if !app.outputPanel.Runs[2].Session.Wait(200 * time.Millisecond) {
		t.Fatalf("expected Shutdown() to synchronously terminate and reap all running commands")
	}
}

func TestOutputPanelHighThroughputNoQuadraticFreeze(t *testing.T) {
	// Exact workload from peer report: 800 chunks x 4 KiB = 3.2 MB (both single-line minified and multi-line).
	for _, tc := range []struct {
		name  string
		chunk string
	}{
		{"single-long-line", strings.Repeat("0123456789abcdef", 256)},
		{"multi-line", strings.Repeat("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcde\n", 64)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := NewOutputPanel()
			p.SetSize(100, 14)
			p.StartRun("Flood", &runner.PanelSession{
				RunID:   "run-flood",
				Command: "flood",
				Started: time.Now(),
			})

			start := time.Now()
			for i := 0; i < 800; i++ {
				p.ApplyEvent(runner.PanelEvent{RunID: "run-flood", Chunk: tc.chunk})
			}
			p.ApplyEvent(runner.PanelEvent{RunID: "run-flood", Done: true, ExitCode: 0, Duration: time.Since(start)})
			p.Flush()
			elapsed := time.Since(start)

			if elapsed > 1*time.Second {
				t.Fatalf("OutputPanel regressed to slowdown on 3.2MB (%s): took %v (max 1s)", tc.name, elapsed)
			}
			run := p.CurrentRun()
			if !run.Truncated {
				t.Fatalf("expected 3.2MB run to cap and flag Truncated")
			}
			if !strings.Contains(run.Output.String(), "output truncado") {
				t.Fatalf("expected truncation notice in output")
			}
		})
	}
}

func TestGraphViewSetGraphNilSafe(t *testing.T) {
	gv := NewGraphView()
	// Must not panic when g is nil even with non-empty focusID.
	gv.SetGraph(nil, "note:/tmp/does-not-exist.md")
	if _, ok := gv.SelectedNode(); ok {
		t.Fatalf("expected no selected node for nil graph")
	}
}

