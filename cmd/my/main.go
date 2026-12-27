package main

import (
	"flag"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"github.com/davisantx/my-manager/internal/logging"
	"github.com/davisantx/my-manager/internal/store"
	"github.com/davisantx/my-manager/internal/tui"
)

var version = "0.2.1"

func main() {
	var (
		configPath  string
		logPath     string
		debugMode   bool
		initOnly    bool
		showVersion bool
	)

	flag.StringVar(&configPath, "config", "", "caminho customizado para workspace.yaml (padrão: ~/.config/my-manager/workspace.yaml)")
	flag.StringVar(&logPath, "log", "", "caminho do arquivo de log (padrão: ~/.config/my-manager/logs.txt)")
	flag.BoolVar(&debugMode, "debug", false, "habilita logs detalhados (nível DEBUG) em logs.txt")
	flag.BoolVar(&initOnly, "init", false, "cria a configuração inicial caso não exista e imprime o caminho")
	flag.BoolVar(&showVersion, "version", false, "exibe a versão do my-manager")
	flag.Parse()

	if showVersion {
		fmt.Printf("my-manager (my) v%s\n", version)
		return
	}

	resolvedLogPath := logPath
	if resolvedLogPath == "" {
		resolvedLogPath = logging.DefaultLogPath(configPath)
	}
	actualLogPath, logErr := logging.Init(resolvedLogPath, debugMode)
	if logErr != nil {
		fmt.Fprintf(os.Stderr, "aviso: não foi possível abrir arquivo de log %s: %v\n", resolvedLogPath, logErr)
	} else {
		defer logging.Close()
		defer func() {
			if r := recover(); r != nil {
				logging.LogPanic(r)
				panic(r)
			}
		}()
	}

	logging.Info("starting my-manager", "version", version, "log_path", actualLogPath, "debug", debugMode)

	st, created, err := store.Load(configPath)
	if err != nil {
		logging.Error("failed to load workspace config", "config", configPath, "err", err)
		fmt.Fprintf(os.Stderr, "erro ao carregar configuração: %v (veja %s)\n", err, actualLogPath)
		os.Exit(1)
	}
	logging.Info("workspace loaded", "config", st.Path, "created", created, "projects", len(st.Config.Projects), "note_sources", len(st.Config.NoteSources))

	if initOnly {
		if created {
			fmt.Printf("Configuração criada em: %s\n", st.Path)
		} else {
			fmt.Printf("Configuração existente em: %s\n", st.Path)
		}
		fmt.Printf("Logs salvos em: %s\n", actualLogPath)
		return
	}

	app := tui.NewApp(st)
	prog := tea.NewProgram(app)
	if _, err := prog.Run(); err != nil {
		logging.Error("TUI exited with error", "err", err)
		fmt.Fprintf(os.Stderr, "erro ao executar TUI: %v (veja %s)\n", err, actualLogPath)
		os.Exit(1)
	}
	logging.Info("my-manager exited cleanly")
}
