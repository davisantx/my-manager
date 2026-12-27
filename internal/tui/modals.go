package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// ModalKind identifies the active overlay modal.
type ModalKind int

const (
	ModalNone ModalKind = iota
	ModalCommandPalette
	ModalGlobalSearch
	ModalContextAdd
	ModalAddProject
	ModalEditProject
	ModalAddNoteSource
	ModalCreateNote
	ModalAddCommand
	ModalAddLink
	ModalLinkRelation
	ModalTreeDepth
	ModalHelp
	ModalConfirm
)

// PickerItem represents one selectable row inside filterable overlays (Palette, Search, Relation picker).
type PickerItem struct {
	ID          string
	Kind        string // "cmd", "action", "project", "note", "link", "file"
	Title       string
	Subtitle    string
	SearchText  string
	Payload     any
}

type formField struct {
	label              string
	input              textinput.Model
	defaultPlaceholder string
	autoPlaceholder    func([]string) string
	options            []string // non-empty => cyclic selector field instead of free text
	optIdx             int
}

// ModalResult is returned to AppModel when the user confirms a modal.
type ModalResult struct {
	Submitted   bool
	Closed      bool
	Kind        ModalKind
	Values      []string
	Picked      *PickerItem
	ConfirmTag  string
	ConfirmData any
}

// Modal encapsulates all overlays (Command Palette, Global Search, CRUD forms, Help, Confirm).
type Modal struct {
	Kind        ModalKind
	Title       string
	Subtitle    string
	ErrMsg      string

	// Picker mode state (CommandPalette, GlobalSearch, LinkRelation)
	filterInput textinput.Model
	allItems    []PickerItem
	filtered    []PickerItem
	cursor      int
	offset      int

	// Form mode state
	fields    []formField
	focusIdx  int

	// Confirm mode state
	confirmTag  string
	confirmData any
}

func NewModal() Modal {
	return Modal{}
}

func (m *Modal) Active() bool {
	return m.Kind != ModalNone
}

func (m *Modal) Close() {
	m.Kind = ModalNone
	m.ErrMsg = ""
	m.allItems = nil
	m.filtered = nil
	m.fields = nil
}

func (m *Modal) OpenPicker(kind ModalKind, title, placeholder string, items []PickerItem) tea.Cmd {
	ti := textinput.New()
	ti.Placeholder = placeholder
	ti.SetWidth(54)
	ti.CharLimit = 200
	cmd := ti.Focus()

	m.Kind = kind
	m.Title = title
	m.Subtitle = ""
	m.ErrMsg = ""
	m.filterInput = ti
	m.allItems = items
	m.cursor = 0
	m.offset = 0
	m.applyFilter()
	return cmd
}

type FieldSpec struct {
	Label           string
	Placeholder     string
	AutoPlaceholder func([]string) string
	Value           string
	Options         []string
	OptionIndex     int
}

func (m *Modal) OpenForm(kind ModalKind, title, subtitle string, specs []FieldSpec) tea.Cmd {
	fields := make([]formField, 0, len(specs))
	var focusCmd tea.Cmd
	firstTextFocused := false

	for _, sp := range specs {
		f := formField{
			label:              sp.Label,
			defaultPlaceholder: sp.Placeholder,
			autoPlaceholder:    sp.AutoPlaceholder,
			options:            sp.Options,
			optIdx:             sp.OptionIndex,
		}
		if len(sp.Options) == 0 {
			ti := textinput.New()
			ti.Placeholder = sp.Placeholder
			ti.SetValue(sp.Value)
			ti.SetWidth(54)
			ti.CharLimit = 400
			if !firstTextFocused {
				focusCmd = ti.Focus()
				firstTextFocused = true
			}
			f.input = ti
		}
		fields = append(fields, f)
	}

	m.Kind = kind
	m.Title = title
	m.Subtitle = subtitle
	m.ErrMsg = ""
	m.fields = fields
	m.focusIdx = 0
	m.refreshAutoPlaceholders()
	// If first field is a selector, ensure focus stays cleanly at 0 without focusing a later textinput.
	if len(fields) > 0 && len(fields[0].options) > 0 {
		for i := range m.fields {
			if len(m.fields[i].options) == 0 {
				m.fields[i].input.Blur()
			}
		}
		focusCmd = nil
	}
	return focusCmd
}

func (m *Modal) currentFormValues() []string {
	vals := make([]string, len(m.fields))
	for i, f := range m.fields {
		if len(f.options) > 0 {
			vals[i] = f.options[f.optIdx]
		} else {
			vals[i] = strings.TrimSpace(f.input.Value())
		}
	}
	return vals
}

func (m *Modal) refreshAutoPlaceholders() {
	vals := m.currentFormValues()
	for i := range m.fields {
		f := &m.fields[i]
		if len(f.options) > 0 || f.autoPlaceholder == nil {
			continue
		}
		if auto := strings.TrimSpace(f.autoPlaceholder(vals)); auto != "" {
			f.input.Placeholder = "auto: " + auto
		} else {
			f.input.Placeholder = f.defaultPlaceholder
		}
	}
}

func (m *Modal) OpenHelp() {
	m.Kind = ModalHelp
	m.Title = "Atalhos — my-manager (my)"
	m.Subtitle = ""
	m.ErrMsg = ""
}

func (m *Modal) OpenConfirm(title, subtitle, tag string, data any) {
	m.Kind = ModalConfirm
	m.Title = title
	m.Subtitle = subtitle
	m.ErrMsg = ""
	m.confirmTag = tag
	m.confirmData = data
}

func (m *Modal) SetError(err string) {
	m.ErrMsg = err
}

func (m *Modal) applyFilter() {
	q := strings.ToLower(strings.TrimSpace(m.filterInput.Value()))
	if q == "" {
		m.filtered = append([]PickerItem(nil), m.allItems...)
	} else {
		terms := strings.Fields(q)
		var out []PickerItem
		for _, it := range m.allItems {
			hay := strings.ToLower(it.Title + " " + it.Subtitle + " " + it.SearchText)
			match := true
			for _, term := range terms {
				if !strings.Contains(hay, term) {
					match = false
					break
				}
			}
			if match {
				out = append(out, it)
			}
		}
		m.filtered = out
	}
	m.cursor = clampInt(m.cursor, 0, max(0, len(m.filtered)-1))
	m.offset = 0
}

func (m *Modal) Update(msg tea.Msg) (ModalResult, tea.Cmd) {
	if !m.Active() {
		return ModalResult{}, nil
	}
	kp, isKey := msg.(tea.KeyPressMsg)

	if isKey && kp.String() == "esc" {
		kind := m.Kind
		m.Close()
		return ModalResult{Closed: true, Kind: kind}, nil
	}

	switch m.Kind {
	case ModalHelp:
		if isKey && (kp.String() == "?" || kp.String() == "q" || kp.String() == "enter") {
			m.Close()
			return ModalResult{Closed: true, Kind: ModalHelp}, nil
		}
		return ModalResult{}, nil

	case ModalConfirm:
		if isKey {
			switch kp.String() {
			case "y", "Y", "s", "S", "enter":
				res := ModalResult{
					Submitted:   true,
					Kind:        ModalConfirm,
					ConfirmTag:  m.confirmTag,
					ConfirmData: m.confirmData,
				}
				m.Close()
				return res, nil
			case "n", "N":
				m.Close()
				return ModalResult{Closed: true, Kind: ModalConfirm}, nil
			}
		}
		return ModalResult{}, nil

	case ModalCommandPalette, ModalGlobalSearch, ModalContextAdd, ModalLinkRelation:
		return m.updatePicker(msg, kp, isKey)

	default:
		return m.updateForm(msg, kp, isKey)
	}
}

func (m *Modal) updatePicker(msg tea.Msg, kp tea.KeyPressMsg, isKey bool) (ModalResult, tea.Cmd) {
	if isKey {
		switch kp.String() {
		case "down", "ctrl+n", "ctrl+j":
			if len(m.filtered) > 0 {
				m.cursor = clampInt(m.cursor+1, 0, len(m.filtered)-1)
			}
			return ModalResult{}, nil
		case "up", "ctrl+p", "ctrl+k":
			if len(m.filtered) > 0 {
				m.cursor = clampInt(m.cursor-1, 0, len(m.filtered)-1)
			}
			return ModalResult{}, nil
		case "enter":
			if len(m.filtered) > 0 && m.cursor >= 0 && m.cursor < len(m.filtered) {
				picked := m.filtered[m.cursor]
				kind := m.Kind
				m.Close()
				return ModalResult{Submitted: true, Kind: kind, Picked: &picked}, nil
			}
			return ModalResult{}, nil
		}
	}

	prev := m.filterInput.Value()
	var cmd tea.Cmd
	m.filterInput, cmd = m.filterInput.Update(msg)
	if m.filterInput.Value() != prev {
		m.applyFilter()
	}
	return ModalResult{}, cmd
}

func (m *Modal) updateForm(msg tea.Msg, kp tea.KeyPressMsg, isKey bool) (ModalResult, tea.Cmd) {
	if len(m.fields) == 0 {
		return ModalResult{}, nil
	}

	moveFocus := func(delta int) tea.Cmd {
		if len(m.fields[m.focusIdx].options) == 0 {
			m.fields[m.focusIdx].input.Blur()
		}
		m.focusIdx = (m.focusIdx + delta) % len(m.fields)
		if m.focusIdx < 0 {
			m.focusIdx += len(m.fields)
		}
		if len(m.fields[m.focusIdx].options) == 0 {
			return m.fields[m.focusIdx].input.Focus()
		}
		return nil
	}

	if isKey {
		switch kp.String() {
		case "tab", "down":
			return ModalResult{}, moveFocus(1)
		case "shift+tab", "up":
			return ModalResult{}, moveFocus(-1)
		case "left", "right", " ":
			f := &m.fields[m.focusIdx]
			if len(f.options) > 0 {
				if kp.String() == "left" {
					f.optIdx = (f.optIdx - 1 + len(f.options)) % len(f.options)
				} else {
					f.optIdx = (f.optIdx + 1) % len(f.options)
				}
				return ModalResult{}, nil
			}
		case "enter":
			if m.focusIdx < len(m.fields)-1 {
				return ModalResult{}, moveFocus(1)
			}
			return m.submitForm(), nil
		case "ctrl+s":
			return m.submitForm(), nil
		}
	}

	f := &m.fields[m.focusIdx]
	if len(f.options) == 0 {
		var cmd tea.Cmd
		f.input, cmd = f.input.Update(msg)
		m.refreshAutoPlaceholders()
		return ModalResult{}, cmd
	}
	return ModalResult{}, nil
}

func (m *Modal) submitForm() ModalResult {
	vals := make([]string, len(m.fields))
	for i, f := range m.fields {
		if len(f.options) > 0 {
			vals[i] = f.options[f.optIdx]
		} else {
			vals[i] = strings.TrimSpace(f.input.Value())
		}
	}
	return ModalResult{
		Submitted: true,
		Kind:      m.Kind,
		Values:    vals,
	}
}

func (m *Modal) View(styles Styles, termW, termH int) string {
	if !m.Active() {
		return ""
	}
	boxW := min(max(44, termW-12), 72)
	innerW := boxW - 6

	var body string
	switch m.Kind {
	case ModalHelp:
		var lines []string
		lines = append(lines, styles.ModalTitle.Render(m.Title), "")
		for _, pair := range HelpSections() {
			lines = append(lines, fmt.Sprintf("%s  %s",
				styles.BadgeNote.Width(16).Render(pair[0]),
				styles.ItemNormal.Render(Truncate(pair[1], innerW-18)),
			))
		}
		lines = append(lines, "", styles.ItemMuted.Render("Pressione Esc ou ? para fechar"))
		body = strings.Join(lines, "\n")

	case ModalConfirm:
		body = lipgloss.JoinVertical(lipgloss.Left,
			styles.ModalTitle.Render(m.Title),
			"",
			styles.ItemNormal.Render(m.Subtitle),
			"",
			styles.ToastWarnOrInfo().Render("[Enter / s] Confirmar    [Esc / n] Cancelar"),
		)

	case ModalCommandPalette, ModalGlobalSearch, ModalContextAdd, ModalLinkRelation:
		body = m.renderPicker(styles, innerW, min(14, max(6, termH-12)))

	default:
		body = m.renderForm(styles, innerW)
	}

	card := styles.ModalBox.Width(boxW).Render(body)
	return lipgloss.Place(termW, termH, lipgloss.Center, lipgloss.Center, card)
}

func (s Styles) ToastWarnOrInfo() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(colWarn).Bold(true)
}

func (m *Modal) renderPicker(styles Styles, w, maxRows int) string {
	lines := []string{
		styles.ModalTitle.Render(m.Title),
		m.filterInput.View(),
		styles.Divider.Render(strings.Repeat("─", w)),
	}

	if len(m.filtered) == 0 {
		lines = append(lines, styles.ItemMuted.Render("Nenhum resultado encontrado."))
	} else {
		if m.cursor < m.offset {
			m.offset = m.cursor
		}
		if m.cursor >= m.offset+maxRows {
			m.offset = m.cursor - maxRows + 1
		}
		end := min(len(m.filtered), m.offset+maxRows)
		for i := m.offset; i < end; i++ {
			it := m.filtered[i]
			prefix := "  "
			if i == m.cursor {
				prefix = "▸ "
			}
			badge := fmt.Sprintf("[%s]", it.Kind)
			line := fmt.Sprintf("%s%-8s %s", prefix, badge, it.Title)
			if it.Subtitle != "" {
				line += "  · " + it.Subtitle
			}
			line = Truncate(line, w)
			if i == m.cursor {
				lines = append(lines, styles.ItemSelected.Width(w).Render(line))
			} else {
				lines = append(lines, styles.ItemNormal.Render(line))
			}
		}
	}

	lines = append(lines, "", styles.ItemMuted.Render("↑/↓ navegar · Enter selecionar · Esc cancelar"))
	return strings.Join(lines, "\n")
}

func (m *Modal) renderForm(styles Styles, w int) string {
	lines := []string{styles.ModalTitle.Render(m.Title)}
	if m.Subtitle != "" {
		lines = append(lines, styles.ItemMuted.Render(Truncate(m.Subtitle, w)))
	}
	lines = append(lines, "")

	for i, f := range m.fields {
		isFocus := i == m.focusIdx
		lbl := styles.ItemMuted.Render(f.label)
		if isFocus {
			lbl = styles.BadgeNote.Render("▸ " + f.label)
		}
		lines = append(lines, lbl)
		if len(f.options) > 0 {
			var parts []string
			for oi, opt := range f.options {
				if oi == f.optIdx {
					parts = append(parts, styles.TabActive.Render(opt))
				} else {
					parts = append(parts, styles.TabInactive.Render(opt))
				}
			}
			hint := ""
			if isFocus {
				hint = "  " + styles.ItemMuted.Render("(←/→ alternar)")
			}
			lines = append(lines, "  "+strings.Join(parts, " ")+hint)
		} else {
			lines = append(lines, "  "+f.input.View())
		}
		lines = append(lines, "")
	}

	if m.ErrMsg != "" {
		lines = append(lines, styles.ToastErr.Render("Erro: "+m.ErrMsg), "")
	}
	lines = append(lines, styles.ItemMuted.Render("Tab próximo campo · Enter confirmar · Ctrl+S salvar · Esc cancelar"))
	return strings.Join(lines, "\n")
}
