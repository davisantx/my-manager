# my-manager (`my`)

TUI minimalista em Go para gerenciar **projetos locais**, **arquivos** e **anotações Markdown** em um único terminal — com comandos personalizáveis, links de metadados, árvore de relações estilo Obsidian e visualização de grafo 2D em Braille.

## Filosofia: Referência Local, Zero Lock-in

- Seus projetos e anotações `.md` permanecem **exatamente onde estão no disco**.
- O `my-manager` guarda apenas referências e metadados adicionais (links, comandos e vínculos) em `~/.config/my-manager/workspace.yaml` (ou via `--config <caminho>` / `MY_MANAGER_CONFIG`).
- Compatível com `[[wikilinks]]`, links Markdown relativos (`[texto](./outra.md)`) e YAML frontmatter opcional (`title`, `tags`, `links`, `project`/`projects`, `related`, `commands`).

## Instalação e Execução

Requer **Go 1.26+** (ou baixe um binário pronto na aba **Releases**).

```bash
# Instalar diretamente do GitHub (comando `my` em $GOPATH/bin)
go install github.com/davisantx/my-manager/cmd/my@latest
my

# Ou compilar localmente a partir do repositório
go build -o ./bin/my ./cmd/my
./bin/my
```

### Flags úteis

```bash
my --init                        # cria ~/.config/my-manager/workspace.yaml e mostra caminhos
my --config ./workspace.yaml     # abre com um workspace específico
my --log ./logs.txt              # caminho customizado para o arquivo de log (padrão: ~/.config/my-manager/logs.txt)
my --debug                       # habilita logs detalhados (nível DEBUG) em logs.txt
my --version                     # exibe a versão
```

### Logs de diagnóstico

Todos os eventos importantes, erros de UI, panics e `stderr` de comandos `detached` que falharem são gravados em **`~/.config/my-manager/logs.txt`** (com rotação automática para `logs.txt.old` ao atingir 2 MB). Pela paleta **`Ctrl+P`**, você pode escolher **`Ver logs.txt (Output Panel)`** ou **`Abrir logs.txt no editor`**.

## Recursos Principais

- **Projetos (`1`)**:
  - Referencia diretórios locais com detecção automática de branch Git (e status dirty `*`) e stack (`Go`, `Node`, `Rust`, `Python`, etc.).
  - Sub-abas **`Overview`**, **`README`** (leitor embutido de `README.md` renderizado em Markdown via Glamour v2), **`Arquivos`** (explorador local com preview Markdown/texto e vínculo rápido de `.md`), **`Comandos`** e **`Links`**.
  - Comandos padrão prontos para uso: **Abrir no Zed** (`zed --new`), **Abrir no VS Code** (`code`), **Árvore de Arquivos (`tree -L 3`)** (e opção com profundidade `-L` customizada via `Ctrl+P`), **Git Status**, **Git Log** e **Listar Diretório**.
- **Notas (`2`)**:
  - **Árvore estilo Obsidian** na sidebar: pastas/arquivos referenciados + árvore expansível de **Relações** (`Links Outgoing`, `Backlinks` e `Projetos`) com detecção de ciclos (`f` para ocultar/exibir).
  - **Preview Markdown** estilizado (`Glamour v2`), **Editor rápido embutido** (`e` / `Ctrl+S` salva direto no `.md` e atualiza o grafo) e abertura instantânea no **Zed / `$EDITOR`** (`o`).
  - Sub-modo **Metadados (`m`)** para gerenciar links, comandos da nota e vínculos sem alterar o texto do `.md`.
- **Grafo 2D em Braille (`3`)**:
  - Layout force-directed determinístico renderizado em alta resolução com caracteres Unicode Braille.
  - Navegação por nós (`Tab`), destaque de vizinhos diretos, modo **Global** vs **Local (profundidade 2)** (`m`), filtro de projetos (`f`), abrir externo (`o`), vincular (`a`), pan (`h/j/k/l`) e zoom (`+`/`-`/`0`).
- **Comandos Personalizáveis (`detached` e `panel`)**:
  - `detached`: dispara apps externos em sessão própria (ex.: `zed {{path}}`, `xdg-open {{url}}`) sem sair da TUI.
  - `panel`: executa scripts/CLIs com streaming ao vivo de `stdout`/`stderr` no **Painel de Output embutido** (`` ` ``), histórico de execuções e cancelamento com `Ctrl+X`.
  - Placeholders suportados: `{{path}}`, `{{dir}}`, `{{name}}`, `{{file}}`, `{{url}}` (também expostos como variáveis `MY_MANAGER_*`).

## Atalhos Unificados (Contextuais)

Os mesmos **6 verbos** (`a`, `d`, `e`, `o`, `m`, `f`) funcionam de forma consistente em toda a TUI:

| Tecla | Projetos (`1`) | Notas (`2`) | Grafo (`3`) | Output (`` ` ``) |
| --- | --- | --- | --- | --- |
| **`a`** | Adicionar (Projeto na sidebar · Comando em Comandos · Link em Links · menu rápido em Overview · nota em Arquivos) | Adicionar (menu rápido: Nova Nota, Fonte `.md`, Link, Comando ou Vínculo) | Vincular relação no nó focado | — |
| **`d`** | Remover referência do projeto / comando / link | Remover fonte de notas / link / comando | — | — |
| **`e`** | Editar metadados do projeto | Editar nota no editor embutido (`Ctrl+S` salva, `Esc` sai) | — | — |
| **`o`** | Abrir externo (Zed no projeto/arquivo, ou link no navegador) | Abrir externo (Zed na nota, ou link no navegador) | Abrir nó focado no Zed | — |
| **`m` / `M`** | Alternar sub-aba (`Overview → README → Arquivos → Comandos → Links`) | Alternar modo (`Preview ↔ Metadados`) | Alternar modo (`Global ↔ Local`) | Alternar tamanho (`Normal ↔ Expandido`) |
| **`f`** | Em Arquivos: alternar arquivos ocultos | Na Sidebar: alternar árvore de Relações | Ciclar filtro (`Todos` · `Conectados` · `Só Notas`) | — |

### Navegação Global

| Atalho | Ação |
| --- | --- |
| `1` / `2` / `3` | Alternar entre Projetos, Notas e Grafo |
| `Tab` | Alternar foco (Sidebar ↔ Principal ↔ Output) · No Grafo: próximo nó (`Shift+Tab` anterior) |
| `h/j/k/l` ou setas | Navegar listas/pastas/texto · No Grafo: mover câmera (`+`/`-` zoom, `0` reset) |
| `Enter` | Abrir item, expandir pasta ou executar comando/link |
| `[` / `]` | Histórico anterior / próximo (navegação ou execuções do Output) |
| `/` · `Ctrl+P` | Busca global · Paleta de comandos |
| `` ` `` · `Ctrl+X` | Mostrar/ocultar Painel de Output · Parar comando rodando |
| `r` · `?` · `q` | Reescanear disco · Ajuda · Sair |

## Exemplo de `~/.config/my-manager/workspace.yaml`

```yaml
version: 1
settings:
  editor: zed
  opener: xdg-open
projects:
  - id: my-manager
    name: my-manager
    path: ~/code/ia/manager
    description: TUI minimalista para projetos e notas
    tags: [go, tui]
    links:
      - label: Bubble Tea v2
        url: https://charm.land
        kind: docs
    commands:
      - id: test
        name: Rodar Testes
        run: go test -race ./...
        mode: panel
note_sources:
  - name: Notas
    path: ~/notes
    recursive: true
global_commands:
  - id: open-zed
    name: Abrir no Zed
    run: zed {{path}}
    mode: detached
    scope: any
```
