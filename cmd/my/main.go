package main

import (
	"flag"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"github.com/davisantx/my-manager/internal/store"
	"github.com/davisantx/my-manager/internal/tui"
)

var version = "0.1.0"

func main() {
	var (
		configPath  string
		initOnly    bool
		showVersion bool
	)

	flag.StringVar(&configPath, "config", "", "caminho customizado para workspace.yaml (padrão: ~/.config/my-manager/workspace.yaml)")
	flag.BoolVar(&initOnly, "init", false, "cria a configuração inicial caso não exista e imprime o caminho")
	flag.BoolVar(&showVersion, "version", false, "exibe a versão do my-manager")
	flag.Parse()

	if showVersion {
		fmt.Printf("my-manager (my) v%s\n", version)
		return
	}

	st, created, err := store.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "erro ao carregar configuração: %v\n", err)
		os.Exit(1)
	}

	if initOnly {
		if created {
			fmt.Printf("Configuração criada em: %s\n", st.Path)
		} else {
			fmt.Printf("Configuração existente em: %s\n", st.Path)
		}
		return
	}

	app := tui.NewApp(st)
	prog := tea.NewProgram(app)
	if _, err := prog.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "erro ao executar TUI: %v\n", err)
		os.Exit(1)
	}
}
