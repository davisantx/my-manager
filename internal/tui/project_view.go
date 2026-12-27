package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"

	"github.com/davisantx/my-manager/internal/domain"
	"github.com/davisantx/my-manager/internal/graph"
	"github.com/davisantx/my-manager/internal/projects"
	"github.com/davisantx/my-manager/internal/store"
)

type ProjectSubTab int

const (
	ProjTabOverview ProjectSubTab = iota
	ProjTabReadme
	ProjTabFiles
	ProjTabCommands
	ProjTabLinks
)

const projectSubTabCount = 5

type overviewRowKind int

const (
	ovHeader overviewRowKind = iota
	ovReadme
	ovCommand
	ovLink
	ovNote
)

type overviewRow struct {
	kind       overviewRowKind
	label      string
	cmd        domain.Command
	cmdGlobal  bool
	link       domain.Link
	linkIndex  int
	noteNodeID string
	notePath   string
}

// ProjectViewAction communicates actions triggered from the project detail panel back to AppModel.
type ProjectViewAction struct {
	RunCommand       *domain.Command
	SelectedFilePath string
	OpenExternal     bool
	OpenLink         *domain.Link
	OpenNoteID       string
	RemoveCommandID  string
	RemoveCmdGlobal  bool
	RemoveLinkIndex  int
	HasRemoveLink    bool
	LinkFileAsNote   string
	CreateNoteDir    string
	CreateReadmeDir  string
	ContextAdd       bool
	OpenModal        ModalKind
}

// ProjectView renders the selected project's overview, README reader, file explorer, commands, and links.
type ProjectView struct {
	project        *domain.Project
	runtime        domain.ProjectRuntime
	globalCommands []domain.Command
	linkedNotes    []graph.Node

	tab ProjectSubTab

	// Overview navigation
	ovRows   []overviewRow
	ovCursor int
	ovOffset int

	// README reader state
	readmePath      string
	readmeVP        viewport.Model
	readmeCachePath string
	readmeCacheMod  time.Time
	readmeCacheSize int64
	readmeCacheW    int
	readmeCacheBody string

	// File explorer state
	curDir        string
	entries       []projects.FileEntry
	fileCursor    int
	fileOffset    int
	showHidden    bool
	showHiddenSet bool
	previewOpen   bool
	previewPath   string
	previewVP     viewport.Model
	previewTitle  string

	// Commands & Links cursors
	cmdCursor  int
	cmdOffset  int
	linkCursor int
	linkOffset int

	width  int
	height int
}

func NewProjectView() ProjectView {
	vp := viewport.New(viewport.WithWidth(50), viewport.WithHeight(10))
	vp.SoftWrap = false
	rvp := viewport.New(viewport.WithWidth(50), viewport.WithHeight(14))
	rvp.SoftWrap = false
	return ProjectView{
		previewVP: vp,
		readmeVP:  rvp,
	}
}

func (pv *ProjectView) SetSize(w, h int) {
	pv.width = w
	pv.height = h
	innerW := max(12, w-4)
	vpH := max(1, h-7) // 2 border lines + 4 header lines + 1 preview/readme sub-header line
	pv.previewVP.SetWidth(innerW)
	pv.previewVP.SetHeight(vpH)
	pv.readmeVP.SetWidth(innerW)
	pv.readmeVP.SetHeight(vpH)
	if pv.readmePath != "" && pv.readmeCacheW != innerW {
		pv.renderReadme(false)
	}
}

func (pv *ProjectView) CycleTab(delta int) {
	next := (int(pv.tab) + delta) % projectSubTabCount
	if next < 0 {
		next += projectSubTabCount
	}
	pv.tab = ProjectSubTab(next)
	pv.previewOpen = false
	switch pv.tab {
	case ProjTabReadme:
		pv.refreshReadme(false)
	case ProjTabFiles:
		pv.refreshFiles()
	}
}

// OpenReadme jumps directly to the README sub-tab and refreshes its rendered content.
func (pv *ProjectView) OpenReadme() {
	pv.tab = ProjTabReadme
	pv.previewOpen = false
	pv.refreshReadme(true)
}

func (pv *ProjectView) SetProject(p *domain.Project, rt domain.ProjectRuntime, globals []domain.Command, linkedNotes []graph.Node, showHidden bool) {
	sameProj := pv.project != nil && p != nil && pv.project.ID == p.ID
	samePath := pv.runtime.ExpandedPath == rt.ExpandedPath
	if p != nil {
		pCopy := *p
		pv.project = &pCopy
	} else {
		pv.project = nil
	}
	pv.runtime = rt
	pv.globalCommands = globals
	pv.linkedNotes = linkedNotes
	if !pv.showHiddenSet {
		pv.showHidden = showHidden
	}

	if pv.project == nil {
		pv.ovRows = nil
		pv.entries = nil
		pv.curDir = ""
		pv.readmePath = ""
		pv.previewOpen = false
		return
	}

	if !sameProj || !samePath {
		pv.curDir = rt.ExpandedPath
		pv.fileCursor = 0
		pv.fileOffset = 0
		pv.previewOpen = false
	}
	if !sameProj {
		pv.ovCursor = 0
		pv.ovOffset = 0
		pv.cmdCursor = 0
		pv.cmdOffset = 0
		pv.linkCursor = 0
		pv.linkOffset = 0
	}
	if pv.curDir == "" {
		pv.curDir = rt.ExpandedPath
	}
	pv.refreshReadme(!sameProj || !samePath)
	pv.refreshOverview()
	pv.refreshFiles()
}

// SelectedFile returns the currently focused file path when inside Files or README tabs.
func (pv *ProjectView) SelectedFile() string {
	if pv.tab == ProjTabReadme && pv.readmePath != "" {
		return pv.readmePath
	}
	if pv.tab != ProjTabFiles {
		return ""
	}
	if pv.previewOpen && pv.previewPath != "" {
		return pv.previewPath
	}
	if len(pv.entries) == 0 || pv.fileCursor < 0 || pv.fileCursor >= len(pv.entries) {
		return ""
	}
	return pv.entries[pv.fileCursor].Path
}

func (pv *ProjectView) allCommands() []struct {
	cmd    domain.Command
	global bool
} {
	var out []struct {
		cmd    domain.Command
		global bool
	}
	if pv.project != nil {
		for _, c := range pv.project.Commands {
			out = append(out, struct {
				cmd    domain.Command
				global bool
			}{cmd: c, global: false})
		}
	}
	scope := domain.ScopeProject
	if pv.tab == ProjTabFiles && pv.SelectedFile() != "" {
		scope = domain.ScopeFile
	}
	for _, c := range pv.globalCommands {
		if c.AppliesTo(scope) || c.AppliesTo(domain.ScopeProject) {
			out = append(out, struct {
				cmd    domain.Command
				global bool
			}{cmd: c, global: true})
		}
	}
	return out
}

func (pv *ProjectView) refreshReadme(resetScroll bool) {
	if pv.project == nil || !pv.runtime.Exists {
		pv.readmePath = ""
		return
	}
	pv.readmePath = projects.FindReadme(pv.runtime.ExpandedPath)
	if pv.readmePath != "" {
		pv.renderReadme(resetScroll)
	}
}

func (pv *ProjectView) renderReadme(resetScroll bool) {
	if pv.readmePath == "" {
		return
	}
	info, err := os.Stat(pv.readmePath)
	if err != nil {
		pv.readmeVP.SetContent("Erro ao ler README: " + err.Error())
		return
	}
	innerW := max(12, pv.width-4)
	if pv.readmeCachePath == pv.readmePath &&
		pv.readmeCacheMod.Equal(info.ModTime()) &&
		pv.readmeCacheSize == info.Size() &&
		pv.readmeCacheW == innerW &&
		pv.readmeCacheBody != "" {
		pv.readmeVP.SetContent(pv.readmeCacheBody)
		if resetScroll {
			pv.readmeVP.GotoTop()
		}
		return
	}

	txt, isBin, trunc, rerr := projects.ReadFilePreview(pv.readmePath, 256*1024)
	if rerr != nil {
		pv.readmeVP.SetContent("Erro ao ler README: " + rerr.Error())
		return
	}
	if isBin {
		pv.readmeVP.SetContent("[README binário — pressione [o] para abrir em um app externo]")
		return
	}
	if strings.TrimSpace(txt) == "" {
		txt = "_(README vazio — pressione `o` para editar no editor externo)_"
	}
	if trunc {
		txt += "\n\n_(conteúdo truncado em 256KB)_"
	}

	rendered := txt
	if isMarkdownPath(pv.readmePath) {
		if r, gerr := glamour.NewTermRenderer(
			glamour.WithStandardStyle("dark"),
			glamour.WithWordWrap(max(20, innerW-2)),
		); gerr == nil {
			if out, oerr := r.Render(txt); oerr == nil {
				rendered = strings.TrimSpace(out)
			}
		}
	}

	pv.readmeCachePath = pv.readmePath
	pv.readmeCacheMod = info.ModTime()
	pv.readmeCacheSize = info.Size()
	pv.readmeCacheW = innerW
	pv.readmeCacheBody = WrapLinear(rendered, innerW)
	pv.readmeVP.SetContent(pv.readmeCacheBody)
	if resetScroll {
		pv.readmeVP.GotoTop()
	}
}

func isMarkdownPath(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	return ext == ".md" || ext == ".markdown"
}

func (pv *ProjectView) refreshOverview() {
	var rows []overviewRow
	if pv.project == nil {
		pv.ovRows = nil
		return
	}
	if pv.readmePath != "" {
		rows = append(rows,
			overviewRow{kind: ovHeader, label: "Documentação"},
			overviewRow{kind: ovReadme, label: "Ler " + filepath.Base(pv.readmePath)},
		)
	}
	cmds := pv.allCommands()
	if len(cmds) > 0 {
		rows = append(rows, overviewRow{kind: ovHeader, label: "Comandos Rápidos"})
		limit := min(len(cmds), 8)
		for i := 0; i < limit; i++ {
			rows = append(rows, overviewRow{
				kind:      ovCommand,
				cmd:       cmds[i].cmd,
				cmdGlobal: cmds[i].global,
			})
		}
	}
	if len(pv.project.Links) > 0 {
		rows = append(rows, overviewRow{kind: ovHeader, label: "Links (Metadados)"})
		for i, l := range pv.project.Links {
			rows = append(rows, overviewRow{
				kind:      ovLink,
				link:      l,
				linkIndex: i,
			})
		}
	}
	if len(pv.linkedNotes) > 0 {
		rows = append(rows, overviewRow{kind: ovHeader, label: "Notas Vinculadas"})
		for _, n := range pv.linkedNotes {
			rows = append(rows, overviewRow{
				kind:       ovNote,
				label:      n.Label,
				noteNodeID: n.ID,
				notePath:   n.EntityID,
			})
		}
	}
	pv.ovRows = rows
	pv.ovCursor = clampInt(pv.ovCursor, 0, max(0, len(rows)-1))
	if len(rows) > 0 && rows[pv.ovCursor].kind == ovHeader {
		pv.moveOverviewCursor(1)
	}
}

func (pv *ProjectView) moveOverviewCursor(delta int) {
	if len(pv.ovRows) == 0 {
		return
	}
	next := pv.ovCursor + delta
	for next >= 0 && next < len(pv.ovRows) && pv.ovRows[next].kind == ovHeader {
		next += delta
	}
	if next >= 0 && next < len(pv.ovRows) {
		pv.ovCursor = next
	}
}

func (pv *ProjectView) refreshFiles() {
	if pv.project == nil || !pv.runtime.Exists || pv.curDir == "" {
		pv.entries = nil
		return
	}
	entries, err := projects.ListDir(pv.curDir, pv.showHidden)
	if err != nil {
		pv.entries = nil
		return
	}
	pv.entries = entries
	pv.fileCursor = clampInt(pv.fileCursor, 0, max(0, len(entries)-1))
}

func (pv *ProjectView) openFilePreview(path string) {
	txt, isBin, trunc, err := projects.ReadFilePreview(path, 64*1024)
	pv.previewPath = path
	pv.previewTitle = filepath.Base(path)
	pv.previewOpen = true
	switch {
	case err != nil:
		pv.previewVP.SetContent("Erro ao ler arquivo: " + err.Error())
	case isBin:
		pv.previewVP.SetContent("[Arquivo binário — pressione [o] ou [Ctrl+P] para abrir em um app externo]")
	default:
		if trunc {
			txt += "\n\n[... conteúdo truncado em 64KB ...]"
		}
		rendered := txt
		if isMarkdownPath(path) {
			if r, gerr := glamour.NewTermRenderer(
				glamour.WithStandardStyle("dark"),
				glamour.WithWordWrap(max(20, pv.previewVP.Width()-2)),
			); gerr == nil {
				if out, oerr := r.Render(txt); oerr == nil {
					rendered = strings.TrimSpace(out)
				}
			}
		}
		pv.previewVP.SetContent(WrapLinear(rendered, pv.previewVP.Width()))
	}
	pv.previewVP.GotoTop()
}

func (pv *ProjectView) Update(msg tea.KeyPressMsg) ProjectViewAction {
	if pv.project == nil {
		if msg.String() == "a" {
			return ProjectViewAction{OpenModal: ModalAddProject}
		}
		return ProjectViewAction{}
	}

	// If file preview inside Files tab is open, handle scrolling, open external, or close.
	if pv.tab == ProjTabFiles && pv.previewOpen {
		switch msg.String() {
		case "esc", "backspace", "h", "left":
			pv.previewOpen = false
			return ProjectViewAction{}
		case "o":
			return ProjectViewAction{OpenExternal: true, SelectedFilePath: pv.previewPath}
		case "j", "down":
			pv.previewVP.ScrollDown(1)
			return ProjectViewAction{}
		case "k", "up":
			pv.previewVP.ScrollUp(1)
			return ProjectViewAction{}
		case "pgdown", "ctrl+d", " ":
			pv.previewVP.HalfPageDown()
			return ProjectViewAction{}
		case "pgup", "ctrl+u":
			pv.previewVP.HalfPageUp()
			return ProjectViewAction{}
		case "g", "home":
			pv.previewVP.GotoTop()
			return ProjectViewAction{}
		case "G", "end":
			pv.previewVP.GotoBottom()
			return ProjectViewAction{}
		}
	}

	// Shared verbs across Project sub-tabs.
	switch msg.String() {
	case "m":
		pv.CycleTab(1)
		return ProjectViewAction{}
	case "M":
		pv.CycleTab(-1)
		return ProjectViewAction{}
	case "e":
		return ProjectViewAction{OpenModal: ModalEditProject}
	}

	switch pv.tab {
	case ProjTabOverview:
		return pv.updateOverview(msg)
	case ProjTabReadme:
		return pv.updateReadme(msg)
	case ProjTabFiles:
		return pv.updateFiles(msg)
	case ProjTabCommands:
		return pv.updateCommands(msg)
	case ProjTabLinks:
		return pv.updateLinks(msg)
	}
	return ProjectViewAction{}
}

func (pv *ProjectView) updateReadme(msg tea.KeyPressMsg) ProjectViewAction {
	switch msg.String() {
	case "j", "down":
		pv.readmeVP.ScrollDown(1)
	case "k", "up":
		pv.readmeVP.ScrollUp(1)
	case "pgdown", "ctrl+d", " ":
		pv.readmeVP.HalfPageDown()
	case "pgup", "ctrl+u":
		pv.readmeVP.HalfPageUp()
	case "g", "home":
		pv.readmeVP.GotoTop()
	case "G", "end":
		pv.readmeVP.GotoBottom()
	case "o":
		if pv.readmePath != "" {
			return ProjectViewAction{OpenExternal: true, SelectedFilePath: pv.readmePath}
		}
		return ProjectViewAction{OpenExternal: true}
	case "a":
		if pv.readmePath == "" && pv.runtime.Exists {
			return ProjectViewAction{CreateReadmeDir: pv.runtime.ExpandedPath}
		}
		return ProjectViewAction{ContextAdd: true}
	}
	return ProjectViewAction{}
}

func (pv *ProjectView) updateOverview(msg tea.KeyPressMsg) ProjectViewAction {
	switch msg.String() {
	case "j", "down":
		pv.moveOverviewCursor(1)
	case "k", "up":
		pv.moveOverviewCursor(-1)
	case "a":
		return ProjectViewAction{ContextAdd: true}
	case "o":
		if pv.ovCursor >= 0 && pv.ovCursor < len(pv.ovRows) {
			row := pv.ovRows[pv.ovCursor]
			if row.kind == ovLink {
				lnk := row.link
				return ProjectViewAction{OpenLink: &lnk}
			}
			if row.kind == ovReadme && pv.readmePath != "" {
				return ProjectViewAction{OpenExternal: true, SelectedFilePath: pv.readmePath}
			}
		}
		return ProjectViewAction{OpenExternal: true}
	case "d":
		if pv.ovCursor >= 0 && pv.ovCursor < len(pv.ovRows) {
			row := pv.ovRows[pv.ovCursor]
			switch row.kind {
			case ovCommand:
				return ProjectViewAction{RemoveCommandID: row.cmd.ID, RemoveCmdGlobal: row.cmdGlobal}
			case ovLink:
				return ProjectViewAction{RemoveLinkIndex: row.linkIndex, HasRemoveLink: true}
			}
		}
	case "enter":
		if pv.ovCursor >= 0 && pv.ovCursor < len(pv.ovRows) {
			row := pv.ovRows[pv.ovCursor]
			switch row.kind {
			case ovReadme:
				pv.OpenReadme()
				return ProjectViewAction{}
			case ovCommand:
				c := row.cmd
				return ProjectViewAction{RunCommand: &c}
			case ovLink:
				lnk := row.link
				return ProjectViewAction{OpenLink: &lnk}
			case ovNote:
				return ProjectViewAction{OpenNoteID: row.notePath}
			}
		}
	}
	return ProjectViewAction{}
}

func (pv *ProjectView) updateFiles(msg tea.KeyPressMsg) ProjectViewAction {
	switch msg.String() {
	case "j", "down":
		if len(pv.entries) > 0 {
			pv.fileCursor = clampInt(pv.fileCursor+1, 0, len(pv.entries)-1)
		}
	case "k", "up":
		if len(pv.entries) > 0 {
			pv.fileCursor = clampInt(pv.fileCursor-1, 0, len(pv.entries)-1)
		}
	case "f":
		pv.showHidden = !pv.showHidden
		pv.showHiddenSet = true
		pv.refreshFiles()
	case "o":
		return ProjectViewAction{OpenExternal: true, SelectedFilePath: pv.SelectedFile()}
	case "a":
		if len(pv.entries) > 0 && pv.fileCursor >= 0 && pv.fileCursor < len(pv.entries) {
			entry := pv.entries[pv.fileCursor]
			if !entry.IsDir && isMarkdownPath(entry.Name) {
				return ProjectViewAction{LinkFileAsNote: entry.Path}
			}
		}
		return ProjectViewAction{CreateNoteDir: pv.curDir}
	case "backspace", "h", "left":
		if pv.curDir != pv.runtime.ExpandedPath {
			parent := filepath.Dir(pv.curDir)
			if isWithinDir(parent, pv.runtime.ExpandedPath) {
				pv.curDir = parent
				pv.fileCursor = 0
				pv.fileOffset = 0
				pv.refreshFiles()
			}
		}
	case "enter", "l", "right":
		if len(pv.entries) > 0 && pv.fileCursor >= 0 && pv.fileCursor < len(pv.entries) {
			entry := pv.entries[pv.fileCursor]
			if entry.IsDir {
				pv.curDir = entry.Path
				pv.fileCursor = 0
				pv.fileOffset = 0
				pv.refreshFiles()
			} else {
				pv.openFilePreview(entry.Path)
			}
		}
	}
	return ProjectViewAction{}
}

func (pv *ProjectView) updateCommands(msg tea.KeyPressMsg) ProjectViewAction {
	switch msg.String() {
	case "a":
		return ProjectViewAction{OpenModal: ModalAddCommand}
	case "o":
		return ProjectViewAction{OpenExternal: true}
	}
	cmds := pv.allCommands()
	if len(cmds) == 0 {
		return ProjectViewAction{}
	}
	pv.cmdCursor = clampInt(pv.cmdCursor, 0, len(cmds)-1)
	switch msg.String() {
	case "j", "down":
		pv.cmdCursor = clampInt(pv.cmdCursor+1, 0, len(cmds)-1)
	case "k", "up":
		pv.cmdCursor = clampInt(pv.cmdCursor-1, 0, len(cmds)-1)
	case "enter":
		c := cmds[pv.cmdCursor].cmd
		return ProjectViewAction{RunCommand: &c, SelectedFilePath: pv.SelectedFile()}
	case "d":
		item := cmds[pv.cmdCursor]
		return ProjectViewAction{
			RemoveCommandID: item.cmd.ID,
			RemoveCmdGlobal: item.global,
		}
	}
	return ProjectViewAction{}
}

func (pv *ProjectView) updateLinks(msg tea.KeyPressMsg) ProjectViewAction {
	switch msg.String() {
	case "a":
		return ProjectViewAction{OpenModal: ModalAddLink}
	}
	if pv.project == nil || len(pv.project.Links) == 0 {
		return ProjectViewAction{}
	}
	pv.linkCursor = clampInt(pv.linkCursor, 0, len(pv.project.Links)-1)
	switch msg.String() {
	case "j", "down":
		pv.linkCursor = clampInt(pv.linkCursor+1, 0, len(pv.project.Links)-1)
	case "k", "up":
		pv.linkCursor = clampInt(pv.linkCursor-1, 0, len(pv.project.Links)-1)
	case "enter", "o":
		lnk := pv.project.Links[pv.linkCursor]
		return ProjectViewAction{OpenLink: &lnk}
	case "d":
		return ProjectViewAction{
			RemoveLinkIndex: pv.linkCursor,
			HasRemoveLink:   true,
		}
	}
	return ProjectViewAction{}
}

func (pv *ProjectView) View(styles Styles, focused bool) string {
	box := styles.Pane
	if focused {
		box = styles.PaneFocused
	}
	innerW := max(16, pv.width-4)
	innerH := max(6, pv.height-2)

	if pv.project == nil {
		empty := lipgloss.JoinVertical(lipgloss.Left,
			styles.ModalTitle.Render("Bem-vindo ao my-manager"),
			"",
			styles.ItemNormal.Render("Gerencie projetos locais, arquivos e notas Markdown em um só lugar."),
			"",
			styles.KeyHint.Render("• [a] Adicionar projeto local (ex: ~/code/meu-app)"),
			styles.KeyHint.Render("• [1] Projetos · [2] Notas · [3] Grafo 2D"),
			styles.KeyHint.Render("• [/] Buscar · [Ctrl+P] Paleta · [?] Ajuda"),
		)
		return box.Width(pv.width).Height(pv.height).Render(empty)
	}

	p := pv.project
	titleLine := styles.BadgeProject.Render("◈ "+p.Name) + "  " + styles.ItemMuted.Render(store.ContractHome(p.Path))
	if !pv.runtime.Exists {
		titleLine += "  " + styles.ToastErr.Render("[diretório não encontrado]")
	}

	var metaBits []string
	if pv.runtime.GitBranch != "" {
		dirty := ""
		if pv.runtime.GitDirty {
			dirty = "*"
		}
		metaBits = append(metaBits, styles.BadgePanel.Render("git:"+pv.runtime.GitBranch+dirty))
	}
	if len(pv.runtime.Stack) > 0 {
		metaBits = append(metaBits, styles.ItemMuted.Render(strings.Join(pv.runtime.Stack, " · ")))
	}
	for _, t := range p.Tags {
		metaBits = append(metaBits, styles.BadgeTag.Render("#"+t))
	}
	metaLine := strings.Join(metaBits, "  ")
	if metaLine == "" && p.Description != "" {
		metaLine = styles.ItemMuted.Render(Truncate(p.Description, innerW))
	} else if p.Description != "" {
		metaLine = Truncate(metaLine+"  —  "+p.Description, innerW)
	}

	tabs := []struct {
		t     ProjectSubTab
		label string
	}{
		{ProjTabOverview, "Overview"},
		{ProjTabReadme, "README"},
		{ProjTabFiles, "Arquivos"},
		{ProjTabCommands, fmt.Sprintf("Comandos (%d)", len(pv.allCommands()))},
		{ProjTabLinks, fmt.Sprintf("Links (%d)", len(p.Links))},
	}
	var tabParts []string
	for _, tb := range tabs {
		if tb.t == pv.tab {
			tabParts = append(tabParts, styles.SubTabActive.Render(tb.label))
		} else {
			tabParts = append(tabParts, styles.SubTabIdle.Render(tb.label))
		}
	}
	subTabBar := strings.Join(tabParts, "  ") + "  " + styles.ItemMuted.Render("[m]")
	sep := styles.Divider.Render(strings.Repeat("─", innerW))

	bodyH := max(3, innerH-5)
	var body string
	switch pv.tab {
	case ProjTabOverview:
		body = pv.renderOverview(styles, innerW, bodyH)
	case ProjTabReadme:
		body = pv.renderReadmeView(styles, innerW, bodyH)
	case ProjTabFiles:
		body = pv.renderFiles(styles, innerW, bodyH)
	case ProjTabCommands:
		body = pv.renderCommands(styles, innerW, bodyH)
	case ProjTabLinks:
		body = pv.renderLinks(styles, innerW, bodyH)
	}

	content := strings.Join([]string{
		Truncate(titleLine, innerW),
		metaLine,
		Truncate(subTabBar, innerW),
		sep,
		body,
	}, "\n")

	return box.Width(pv.width).Height(pv.height).Render(content)
}

func (pv *ProjectView) renderReadmeView(styles Styles, w, h int) string {
	if !pv.runtime.Exists {
		return styles.ToastErr.Render("Diretório do projeto não encontrado no disco.")
	}
	if pv.readmePath == "" {
		return lipgloss.JoinVertical(lipgloss.Left,
			styles.ItemMuted.Render("Nenhum README.md encontrado na raiz deste projeto."),
			"",
			styles.KeyHint.Render("[a] Criar README.md na raiz · [m] próxima aba"),
		)
	}
	hdr := styles.BadgeNote.Render(filepath.Base(pv.readmePath)) + "  " + styles.ItemMuted.Render("j/k rolar · o abrir externo · m aba")
	return Truncate(hdr, w) + "\n" + pv.readmeVP.View()
}

func (pv *ProjectView) renderOverview(styles Styles, w, h int) string {
	if len(pv.ovRows) == 0 {
		return lipgloss.JoinVertical(lipgloss.Left,
			styles.ItemMuted.Render("Nenhum comando, link ou nota vinculada ainda."),
			"",
			styles.KeyHint.Render("[a] Adicionar (comando/link/nota) · [e] editar · [o] abrir externo · [m] aba"),
		)
	}

	avail := max(1, h-1)
	pv.ovOffset = clampInt(pv.ovOffset, 0, max(0, len(pv.ovRows)-avail))
	if pv.ovCursor < pv.ovOffset {
		pv.ovOffset = pv.ovCursor
	}
	if pv.ovCursor >= pv.ovOffset+avail {
		pv.ovOffset = pv.ovCursor - avail + 1
	}

	var lines []string
	end := min(len(pv.ovRows), pv.ovOffset+avail)
	for i := pv.ovOffset; i < end; i++ {
		row := pv.ovRows[i]
		if row.kind == ovHeader {
			lines = append(lines, styles.SectionTitle.Render(row.label))
			continue
		}
		sel := i == pv.ovCursor
		prefix := "  "
		if sel {
			prefix = "▸ "
		}

		var text string
		switch row.kind {
		case ovReadme:
			text = fmt.Sprintf("%s◫ %s", prefix, row.label)
		case ovCommand:
			modeTag := "[panel]"
			if row.cmd.Mode == domain.CommandModeDetached {
				modeTag = "[detached]"
			}
			text = fmt.Sprintf("%s%s  %s  %s", prefix, row.cmd.Name, modeTag, row.cmd.Run)
		case ovLink:
			text = fmt.Sprintf("%s↗ %s  (%s)", prefix, row.link.Label, row.link.URL)
		case ovNote:
			text = fmt.Sprintf("%s● %s", prefix, row.label)
		}

		text = Truncate(text, w)
		if sel {
			lines = append(lines, styles.ItemSelected.Width(w).Render(text))
		} else {
			switch row.kind {
			case ovReadme:
				lines = append(lines, styles.BadgeNote.Render(text))
			case ovLink:
				lines = append(lines, styles.BadgeLink.Render(text))
			case ovNote:
				lines = append(lines, styles.BadgeNote.Render(text))
			default:
				lines = append(lines, styles.ItemNormal.Render(text))
			}
		}
	}

	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	lines = append(lines, styles.ItemMuted.Render(Truncate("Enter abrir/rodar · [a] add · [d] rem · [e] edit · [o] externo · [m] aba", w)))
	return strings.Join(lines, "\n")
}

func (pv *ProjectView) renderFiles(styles Styles, w, h int) string {
	if !pv.runtime.Exists {
		return styles.ToastErr.Render("Diretório do projeto não encontrado no disco.")
	}
	rel, err := filepath.Rel(pv.runtime.ExpandedPath, pv.curDir)
	if err != nil || rel == "." {
		rel = "/"
	} else {
		rel = "/" + filepath.ToSlash(rel)
	}

	if pv.previewOpen {
		hdr := styles.SectionTitle.Render("Preview: "+pv.previewTitle) + "  " + styles.ItemMuted.Render("[Esc/h fechar · o abrir externo]")
		return hdr + "\n" + pv.previewVP.View()
	}

	hiddenLabel := "ocultos: OFF"
	if pv.showHidden {
		hiddenLabel = "ocultos: ON"
	}
	header := styles.ItemMuted.Render("Dir: "+rel) + "   " + styles.ItemMuted.Render("["+hiddenLabel+" · Enter/h navegar · f ocultos · o externo · a nota]")
	if len(pv.entries) == 0 {
		return Truncate(header, w) + "\n\n" + styles.ItemMuted.Render("(diretório vazio)")
	}

	avail := max(1, h-2)
	pv.fileOffset = clampInt(pv.fileOffset, 0, max(0, len(pv.entries)-avail))
	if pv.fileCursor < pv.fileOffset {
		pv.fileOffset = pv.fileCursor
	}
	if pv.fileCursor >= pv.fileOffset+avail {
		pv.fileOffset = pv.fileCursor - avail + 1
	}

	lines := []string{Truncate(header, w)}
	end := min(len(pv.entries), pv.fileOffset+avail)
	for i := pv.fileOffset; i < end; i++ {
		e := pv.entries[i]
		prefix := "  "
		if i == pv.fileCursor {
			prefix = "▸ "
		}
		var line string
		if e.IsDir {
			line = fmt.Sprintf("%s%s/", prefix, e.Name)
		} else {
			line = fmt.Sprintf("%s%-34s  %s", prefix, Truncate(e.Name, 34), projects.FormatSize(e.Size))
		}
		line = Truncate(line, w)
		if i == pv.fileCursor {
			lines = append(lines, styles.ItemSelected.Width(w).Render(line))
		} else if e.IsDir {
			lines = append(lines, styles.BadgeProject.Render(line))
		} else {
			lines = append(lines, styles.ItemNormal.Render(line))
		}
	}
	return strings.Join(lines, "\n")
}

func (pv *ProjectView) renderCommands(styles Styles, w, h int) string {
	cmds := pv.allCommands()
	if len(cmds) == 0 {
		return styles.ItemMuted.Render("Nenhum comando configurado. Pressione [a] para adicionar.")
	}
	avail := max(1, h-1)
	pv.cmdOffset = clampInt(pv.cmdOffset, 0, max(0, len(cmds)-avail))
	if pv.cmdCursor < pv.cmdOffset {
		pv.cmdOffset = pv.cmdCursor
	}
	if pv.cmdCursor >= pv.cmdOffset+avail {
		pv.cmdOffset = pv.cmdCursor - avail + 1
	}

	var lines []string
	end := min(len(cmds), pv.cmdOffset+avail)
	for i := pv.cmdOffset; i < end; i++ {
		item := cmds[i]
		prefix := "  "
		if i == pv.cmdCursor {
			prefix = "▸ "
		}
		scope := "projeto"
		if item.global {
			scope = "global"
		}
		line := Truncate(fmt.Sprintf("%s%-20s [%s] (%s)  %s", prefix, Truncate(item.cmd.Name, 20), item.cmd.Mode, scope, item.cmd.Run), w)
		if i == pv.cmdCursor {
			lines = append(lines, styles.ItemSelected.Width(w).Render(line))
		} else {
			lines = append(lines, styles.ItemNormal.Render(line))
		}
	}
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	lines = append(lines, styles.ItemMuted.Render(Truncate("Enter executar · [a] adicionar comando · [d] remover · [m] aba", w)))
	return strings.Join(lines, "\n")
}

func (pv *ProjectView) renderLinks(styles Styles, w, h int) string {
	if pv.project == nil || len(pv.project.Links) == 0 {
		return styles.ItemMuted.Render("Nenhum link cadastrado neste projeto. Pressione [a] para adicionar.")
	}
	avail := max(1, h-1)
	pv.linkOffset = clampInt(pv.linkOffset, 0, max(0, len(pv.project.Links)-avail))
	if pv.linkCursor < pv.linkOffset {
		pv.linkOffset = pv.linkCursor
	}
	if pv.linkCursor >= pv.linkOffset+avail {
		pv.linkOffset = pv.linkCursor - avail + 1
	}

	var lines []string
	end := min(len(pv.project.Links), pv.linkOffset+avail)
	for i := pv.linkOffset; i < end; i++ {
		lnk := pv.project.Links[i]
		prefix := "  "
		if i == pv.linkCursor {
			prefix = "▸ "
		}
		line := Truncate(fmt.Sprintf("%s↗ %-22s [%s]  %s", prefix, Truncate(lnk.Label, 22), lnk.Kind, lnk.URL), w)
		if i == pv.linkCursor {
			lines = append(lines, styles.ItemSelected.Width(w).Render(line))
		} else {
			lines = append(lines, styles.BadgeLink.Render(line))
		}
	}
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	lines = append(lines, styles.ItemMuted.Render(Truncate("Enter/o abrir · [a] adicionar link · [d] remover · [m] aba", w)))
	return strings.Join(lines, "\n")
}

func isWithinDir(target, root string) bool {
	if target == "" || root == "" {
		return false
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel))
}
