package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"

	"github.com/davisantx/my-manager/internal/domain"
	"github.com/davisantx/my-manager/internal/graph"
)

type NotePanelMode int

const (
	NoteModePreview NotePanelMode = iota
	NoteModeEdit
	NoteModeMeta
)

type noteMetaRowKind int

const (
	nmHeader noteMetaRowKind = iota
	nmLink
	nmCommand
	nmRelation
)

type noteMetaRow struct {
	kind      noteMetaRowKind
	label     string
	link      domain.Link
	cmd       domain.Command
	cmdGlobal bool
	nodeID    string
	nodeKind  graph.NodeKind
}

// NoteViewAction communicates actions triggered from the note view back to AppModel.
type NoteViewAction struct {
	SaveContent     string
	HasSave         bool
	OpenExternal    bool
	OpenLink        *domain.Link
	RunCommand      *domain.Command
	RemoveLink      *domain.Link
	RemoveCommandID string
	RemoveCmdGlobal bool
	OpenGraphNodeID string
	ContextAdd      bool
	PreferMetaAdd   bool
	Toast           string
}

// NoteView handles Markdown preview (Glamour v2), embedded quick editing, and note metadata.
type NoteView struct {
	note           *domain.Note
	globalCommands []domain.Command
	graph          *graph.Graph

	mode        NotePanelMode
	vp          viewport.Model
	editor      textarea.Model
	dirty       bool
	confirmExit bool

	// Rendered markdown cache to avoid re-running Glamour on every keypress.
	cachePath    string
	cacheModTime time.Time
	cacheLen     int
	cacheWidth   int
	cacheBody    string

	// Metadata list state
	metaRows   []noteMetaRow
	metaCursor int
	metaOffset int

	width  int
	height int
}

func NewNoteView() NoteView {
	vp := viewport.New(viewport.WithWidth(60), viewport.WithHeight(16))
	vp.SoftWrap = false

	ta := textarea.New()
	ta.Placeholder = "Escreva sua nota em Markdown... (Ctrl+S salvar · Esc sair)"
	ta.ShowLineNumbers = true
	ta.CharLimit = 0
	ta.MaxHeight = 0

	return NoteView{
		vp:     vp,
		editor: ta,
	}
}

func (nv *NoteView) IsEditing() bool {
	return nv.mode == NoteModeEdit
}

func (nv *NoteView) ToggleMode() {
	if nv.mode == NoteModeEdit {
		return
	}
	if nv.mode == NoteModePreview {
		nv.mode = NoteModeMeta
	} else {
		nv.mode = NoteModePreview
	}
}

func (nv *NoteView) SetSize(w, h int) {
	nv.width = w
	nv.height = h
	innerW := max(12, w-4)
	bodyH := max(1, h-6)
	nv.vp.SetWidth(innerW)
	nv.vp.SetHeight(bodyH)
	nv.editor.SetWidth(innerW)
	nv.editor.SetHeight(bodyH)
	if nv.note != nil && nv.cacheWidth != innerW {
		nv.renderPreview(false)
	}
}

func (nv *NoteView) SetNote(n *domain.Note, globals []domain.Command, g *graph.Graph) {
	sameNote := nv.note != nil && n != nil && nv.note.Path == n.Path
	nv.note = n
	nv.globalCommands = globals
	nv.graph = g

	if n == nil {
		nv.mode = NoteModePreview
		nv.dirty = false
		nv.confirmExit = false
		nv.metaRows = nil
		return
	}

	if !sameNote {
		nv.mode = NoteModePreview
		nv.dirty = false
		nv.confirmExit = false
		nv.metaCursor = 0
		nv.metaOffset = 0
		nv.editor.Blur()
	}
	nv.rebuildMetaRows()
	nv.renderPreview(!sameNote)
}

func (nv *NoteView) StartEditing() tea.Cmd {
	if nv.note == nil {
		return nil
	}
	nv.mode = NoteModeEdit
	nv.dirty = false
	nv.confirmExit = false
	nv.editor.SetValue(nv.note.Content)
	return nv.editor.Focus()
}

func (nv *NoteView) MarkSaved() {
	nv.dirty = false
	nv.confirmExit = false
	// Force Markdown preview re-render even if the filesystem reports identical mtime granularity.
	nv.cacheBody = ""
}

func (nv *NoteView) renderPreview(resetScroll bool) {
	if nv.note == nil {
		return
	}
	innerW := max(12, nv.width-4)
	if nv.cachePath == nv.note.Path &&
		nv.cacheModTime.Equal(nv.note.ModTime) &&
		nv.cacheLen == len(nv.note.Body) &&
		nv.cacheWidth == innerW &&
		nv.cacheBody != "" {
		nv.vp.SetContent(nv.cacheBody)
		if resetScroll {
			nv.vp.GotoTop()
		}
		return
	}

	md := nv.note.Body
	if strings.TrimSpace(md) == "" {
		md = "_(nota vazia — pressione `e` para editar na TUI ou `o` para abrir no editor externo)_"
	}

	rendered := md
	r, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle("dark"),
		glamour.WithWordWrap(max(20, innerW-2)),
	)
	if err == nil {
		if out, rerr := r.Render(md); rerr == nil {
			rendered = strings.TrimSpace(out)
		}
	}

	nv.cachePath = nv.note.Path
	nv.cacheModTime = nv.note.ModTime
	nv.cacheLen = len(nv.note.Body)
	nv.cacheWidth = innerW
	nv.cacheBody = WrapLinear(rendered, innerW)
	nv.vp.SetContent(nv.cacheBody)
	if resetScroll {
		nv.vp.GotoTop()
	}
}

func (nv *NoteView) rebuildMetaRows() {
	var rows []noteMetaRow
	if nv.note == nil {
		nv.metaRows = nil
		return
	}

	if len(nv.note.Links) > 0 {
		rows = append(rows, noteMetaRow{kind: nmHeader, label: "Links (Metadados)"})
		for _, l := range nv.note.Links {
			rows = append(rows, noteMetaRow{kind: nmLink, link: l})
		}
	}

	var cmds []struct {
		cmd    domain.Command
		global bool
	}
	for _, c := range nv.note.Commands {
		cmds = append(cmds, struct {
			cmd    domain.Command
			global bool
		}{cmd: c, global: false})
	}
	for _, c := range nv.globalCommands {
		if c.AppliesTo(domain.ScopeNote) {
			cmds = append(cmds, struct {
				cmd    domain.Command
				global bool
			}{cmd: c, global: true})
		}
	}
	if len(cmds) > 0 {
		rows = append(rows, noteMetaRow{kind: nmHeader, label: "Comandos da Nota"})
		for _, c := range cmds {
			rows = append(rows, noteMetaRow{kind: nmCommand, cmd: c.cmd, cmdGlobal: c.global})
		}
	}

	if nv.graph != nil {
		nid := graph.NoteNodeID(nv.note.Path)
		projs := nv.graph.NoteProjects(nv.note.Path)
		if len(projs) > 0 {
			rows = append(rows, noteMetaRow{kind: nmHeader, label: "Projetos Vinculados"})
			for _, p := range projs {
				rows = append(rows, noteMetaRow{kind: nmRelation, label: p.Label, nodeID: p.ID, nodeKind: graph.NodeProject})
			}
		}
		out := nv.graph.Outgoing(nid)
		var outNotes []graph.Node
		for _, e := range out {
			if e.Kind != graph.EdgeProject {
				if target, ok := nv.graph.Node(e.To); ok {
					outNotes = append(outNotes, target)
				}
			}
		}
		if len(outNotes) > 0 {
			rows = append(rows, noteMetaRow{kind: nmHeader, label: "Links de Saída (Outgoing)"})
			for _, target := range outNotes {
				rows = append(rows, noteMetaRow{kind: nmRelation, label: target.Label, nodeID: target.ID, nodeKind: target.Kind})
			}
		}
		in := nv.graph.Incoming(nid)
		if len(in) > 0 {
			rows = append(rows, noteMetaRow{kind: nmHeader, label: "Backlinks (Incoming)"})
			for _, e := range in {
				if src, ok := nv.graph.Node(e.From); ok {
					rows = append(rows, noteMetaRow{kind: nmRelation, label: src.Label, nodeID: src.ID, nodeKind: src.Kind})
				}
			}
		}
	}

	nv.metaRows = rows
	nv.metaCursor = clampInt(nv.metaCursor, 0, max(0, len(rows)-1))
	if len(rows) > 0 && rows[nv.metaCursor].kind == nmHeader {
		nv.moveMetaCursor(1)
	}
}

func (nv *NoteView) moveMetaCursor(delta int) {
	if len(nv.metaRows) == 0 {
		return
	}
	next := nv.metaCursor + delta
	for next >= 0 && next < len(nv.metaRows) && nv.metaRows[next].kind == nmHeader {
		next += delta
	}
	if next >= 0 && next < len(nv.metaRows) {
		nv.metaCursor = next
	}
}

func (nv *NoteView) Update(msg tea.Msg) (NoteViewAction, tea.Cmd) {
	if nv.note == nil {
		if kp, ok := msg.(tea.KeyPressMsg); ok && kp.String() == "a" {
			return NoteViewAction{ContextAdd: true}, nil
		}
		return NoteViewAction{}, nil
	}

	// Embedded editor mode captures all keys except Ctrl+S and Esc.
	if nv.mode == NoteModeEdit {
		if kp, ok := msg.(tea.KeyPressMsg); ok {
			switch kp.String() {
			case "ctrl+s":
				val := nv.editor.Value()
				nv.dirty = false
				nv.confirmExit = false
				return NoteViewAction{SaveContent: val, HasSave: true}, nil
			case "esc":
				if nv.dirty && !nv.confirmExit {
					nv.confirmExit = true
					return NoteViewAction{Toast: "Alterações não salvas! Ctrl+S para salvar ou Esc novamente para descartar."}, nil
				}
				nv.mode = NoteModePreview
				nv.dirty = false
				nv.confirmExit = false
				nv.editor.Blur()
				return NoteViewAction{}, nil
			}
		}
		prev := nv.editor.Value()
		var cmd tea.Cmd
		nv.editor, cmd = nv.editor.Update(msg)
		if nv.editor.Value() != prev {
			nv.dirty = true
			nv.confirmExit = false
		}
		return NoteViewAction{}, cmd
	}

	kp, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return NoteViewAction{}, nil
	}

	// Shared verbs: e (edit), m/M (mode), a (add contextual), o (open external).
	switch kp.String() {
	case "e":
		return NoteViewAction{}, nv.StartEditing()
	case "m", "M":
		nv.ToggleMode()
		return NoteViewAction{}, nil
	case "a":
		return NoteViewAction{ContextAdd: true, PreferMetaAdd: nv.mode == NoteModeMeta}, nil
	case "o":
		if nv.mode == NoteModeMeta && nv.metaCursor >= 0 && nv.metaCursor < len(nv.metaRows) && nv.metaRows[nv.metaCursor].kind == nmLink {
			lnk := nv.metaRows[nv.metaCursor].link
			return NoteViewAction{OpenLink: &lnk}, nil
		}
		return NoteViewAction{OpenExternal: true}, nil
	}

	if nv.mode == NoteModePreview {
		switch kp.String() {
		case "j", "down":
			nv.vp.ScrollDown(1)
		case "k", "up":
			nv.vp.ScrollUp(1)
		case "pgdown", "ctrl+d", " ":
			nv.vp.HalfPageDown()
		case "pgup", "ctrl+u":
			nv.vp.HalfPageUp()
		case "g", "home":
			nv.vp.GotoTop()
		case "G", "end":
			nv.vp.GotoBottom()
		}
		return NoteViewAction{}, nil
	}

	// NoteModeMeta navigation
	switch kp.String() {
	case "j", "down":
		nv.moveMetaCursor(1)
	case "k", "up":
		nv.moveMetaCursor(-1)
	case "enter":
		if nv.metaCursor >= 0 && nv.metaCursor < len(nv.metaRows) {
			row := nv.metaRows[nv.metaCursor]
			switch row.kind {
			case nmLink:
				lnk := row.link
				return NoteViewAction{OpenLink: &lnk}, nil
			case nmCommand:
				c := row.cmd
				return NoteViewAction{RunCommand: &c}, nil
			case nmRelation:
				return NoteViewAction{OpenGraphNodeID: row.nodeID}, nil
			}
		}
	case "d":
		if nv.metaCursor >= 0 && nv.metaCursor < len(nv.metaRows) {
			row := nv.metaRows[nv.metaCursor]
			switch row.kind {
			case nmLink:
				lnk := row.link
				return NoteViewAction{RemoveLink: &lnk}, nil
			case nmCommand:
				return NoteViewAction{RemoveCommandID: row.cmd.ID, RemoveCmdGlobal: row.cmdGlobal}, nil
			}
		}
	}
	return NoteViewAction{}, nil
}

func (nv *NoteView) View(styles Styles, focused bool) string {
	box := styles.Pane
	if focused || nv.mode == NoteModeEdit {
		box = styles.PaneFocused
	}
	innerW := max(16, nv.width-4)
	innerH := max(6, nv.height-2)

	if nv.note == nil {
		empty := lipgloss.JoinVertical(lipgloss.Left,
			styles.ModalTitle.Render("Anotações Markdown Locais"),
			"",
			styles.ItemNormal.Render("Referencie suas pastas ou arquivos .md locais — compatível com [[wikilinks]] e frontmatter."),
			"",
			styles.KeyHint.Render("• [a] Criar nova nota ou referenciar pasta/arquivo .md"),
			styles.KeyHint.Render("• [3] Visualizar o grafo de relações em 2D"),
		)
		return box.Width(nv.width).Height(nv.height).Render(empty)
	}

	n := nv.note
	titleText := "● " + n.Title
	if nv.mode == NoteModeEdit {
		if nv.dirty {
			titleText += " [editando *]"
		} else {
			titleText += " [editando]"
		}
	}
	titleLine := styles.BadgeNote.Render(Truncate(titleText, max(8, innerW-18))) + "  " + styles.ItemMuted.Render(Truncate(n.SourceName+"/"+n.RelPath, 30))

	var bits []string
	if nv.graph != nil {
		nid := graph.NoteNodeID(n.Path)
		projs := nv.graph.NoteProjects(n.Path)
		for _, p := range projs {
			bits = append(bits, styles.BadgeProject.Render("◈ "+p.Label))
		}
		outCount := 0
		for _, e := range nv.graph.Outgoing(nid) {
			if e.Kind != graph.EdgeProject {
				outCount++
			}
		}
		inCount := len(nv.graph.Incoming(nid))
		bits = append(bits, styles.ItemMuted.Render(fmt.Sprintf("→%d ←%d ↗%d", outCount, inCount, len(n.Links))))
	}
	for _, tg := range n.Tags {
		bits = append(bits, styles.BadgeTag.Render("#"+tg))
	}
	metaLine := Truncate(strings.Join(bits, "  "), innerW)

	var modeBar string
	if nv.mode == NoteModeEdit {
		modeBar = styles.ToastInfo.Render("MODO EDIÇÃO") + "   " + styles.ItemMuted.Render("Ctrl+S salvar .md · Esc voltar ao preview")
	} else {
		pTab := styles.SubTabIdle.Render("Preview")
		mTab := styles.SubTabIdle.Render(fmt.Sprintf("Metadados (%d)", len(n.Links)))
		if nv.mode == NoteModePreview {
			pTab = styles.SubTabActive.Render("Preview")
		} else {
			mTab = styles.SubTabActive.Render(fmt.Sprintf("Metadados (%d)", len(n.Links)))
		}
		modeBar = pTab + "   " + mTab + "   " + styles.ItemMuted.Render("[m] modo · [e] editar · [o] externo · [a] add")
	}

	sep := styles.Divider.Render(strings.Repeat("─", innerW))
	bodyH := max(3, innerH-5)

	var body string
	switch nv.mode {
	case NoteModeEdit:
		body = nv.editor.View()
	case NoteModePreview:
		body = nv.vp.View()
	case NoteModeMeta:
		body = nv.renderMeta(styles, innerW, bodyH)
	}

	content := strings.Join([]string{
		Truncate(titleLine, innerW),
		metaLine,
		Truncate(modeBar, innerW),
		sep,
		body,
	}, "\n")
	return box.Width(nv.width).Height(nv.height).Render(content)
}

func (nv *NoteView) renderMeta(styles Styles, w, h int) string {
	if len(nv.metaRows) == 0 {
		return lipgloss.JoinVertical(lipgloss.Left,
			styles.ItemMuted.Render("Nenhum link, comando ou relação nesta nota ainda."),
			"",
			styles.KeyHint.Render("[a] Adicionar link, comando ou vínculo · [m] voltar ao Preview"),
		)
	}

	avail := max(1, h-1)
	nv.metaOffset = clampInt(nv.metaOffset, 0, max(0, len(nv.metaRows)-avail))
	if nv.metaCursor < nv.metaOffset {
		nv.metaOffset = nv.metaCursor
	}
	if nv.metaCursor >= nv.metaOffset+avail {
		nv.metaOffset = nv.metaCursor - avail + 1
	}

	var lines []string
	end := min(len(nv.metaRows), nv.metaOffset+avail)
	for i := nv.metaOffset; i < end; i++ {
		row := nv.metaRows[i]
		if row.kind == nmHeader {
			lines = append(lines, styles.SectionTitle.Render(row.label))
			continue
		}
		sel := i == nv.metaCursor
		prefix := "  "
		if sel {
			prefix = "▸ "
		}
		var text string
		switch row.kind {
		case nmLink:
			text = fmt.Sprintf("%s↗ %s [%s]  %s", prefix, row.link.Label, row.link.Kind, row.link.URL)
		case nmCommand:
			scope := "nota"
			if row.cmdGlobal {
				scope = "global"
			}
			text = fmt.Sprintf("%s%s [%s] (%s)  %s", prefix, row.cmd.Name, row.cmd.Mode, scope, row.cmd.Run)
		case nmRelation:
			ic := "●"
			if row.nodeKind == graph.NodeProject {
				ic = "◈"
			}
			text = fmt.Sprintf("%s%s %s", prefix, ic, row.label)
		}
		text = Truncate(text, w)
		if sel {
			lines = append(lines, styles.ItemSelected.Width(w).Render(text))
		} else {
			switch row.kind {
			case nmLink:
				lines = append(lines, styles.BadgeLink.Render(text))
			case nmRelation:
				if row.nodeKind == graph.NodeProject {
					lines = append(lines, styles.BadgeProject.Render(text))
				} else {
					lines = append(lines, styles.BadgeNote.Render(text))
				}
			default:
				lines = append(lines, styles.ItemNormal.Render(text))
			}
		}
	}

	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	lines = append(lines, styles.ItemMuted.Render(Truncate("Enter/o abrir · [a] add · [d] rem · [e] edit · [m] preview", w)))
	return strings.Join(lines, "\n")
}
