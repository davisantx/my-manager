package tui

// ViewMode represents the active top-level workspace tab.
type ViewMode int

const (
	ViewProjects ViewMode = iota
	ViewNotes
	ViewGraph
)

// FocusPane tracks which panel receives navigation keys.
type FocusPane int

const (
	FocusSidebar FocusPane = iota
	FocusMain
	FocusOutput
)

// HelpSections returns the unified, context-aware keymap shown in the `?` modal.
func HelpSections() [][2]string {
	return [][2]string{
		{"1 / 2 / 3", "Trocar aba: Projetos · Notas · Grafo"},
		{"Tab", "Trocar foco (Sidebar ↔ Principal ↔ Output) · Grafo: próximo nó"},
		{"h/j/k/l · ↑↓←→", "Navegar listas/pastas/texto · Grafo: mover câmera"},
		{"Enter", "Abrir item, expandir pasta ou executar comando/link"},
		{"a", "Adicionar (contextual: projeto, nota, fonte, comando, link ou vínculo)"},
		{"d", "Remover item selecionado (apenas referência/metadado)"},
		{"e", "Editar (projeto em Projetos · nota na TUI com Ctrl+S / Esc)"},
		{"o", "Abrir externo (Zed no projeto/arquivo/nota/nó, ou link no browser)"},
		{"m / M", "Alternar modo/sub-aba (Overview·README·Arq·Cmd·Links / Preview·Meta / Local)"},
		{"f", "Filtro da view (ocultos em Arquivos · Relações em Notas · Todos/Conectados/Notas no Grafo)"},
		{"[ / ]", "Histórico anterior / próximo (navegação ou execuções do Output)"},
		{"/  ·  Ctrl+P", "Busca global · Paleta de comandos"},
		{"`  ·  Ctrl+X", "Mostrar/ocultar Output Panel · Parar comando rodando"},
		{"+ / - / 0", "Grafo: zoom in / zoom out / centralizar câmera"},
		{"r  ·  ?  ·  q", "Reescanear disco · Ajuda · Sair"},
	}
}
