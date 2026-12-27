package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

	// In Graph, 'm' toggles Global <-> Local and 'f' toggles Projects filter.
	app.Update(keyMsg("3"))
	app.Update(keyMsg("m"))
	if !app.graphView.localMode {
		t.Fatalf("expected 'm' in Graph to enable local mode")
	}
	app.Update(keyMsg("f"))
	if app.graphView.includeProjects {
		t.Fatalf("expected 'f' in Graph to hide projects")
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

