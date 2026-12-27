package notes

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/davisantx/my-manager/internal/store"
)

// SaveNote writes note content atomically to disk, preserving existing file permissions when possible.
func SaveNote(path, content string) error {
	canon := store.CanonicalPath(path)
	if canon == "" {
		return errors.New("caminho da nota inválido")
	}
	dir := filepath.Dir(canon)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}

	mode := os.FileMode(0o644)
	if info, err := os.Stat(canon); err == nil {
		mode = info.Mode().Perm()
	}

	tmp, err := os.CreateTemp(dir, ".note-*.md.tmp")
	if err != nil {
		return fmt.Errorf("create temp note file: %w", err)
	}
	tmpName := tmp.Name()

	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("write temp note file: %w", err)
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("chmod temp note file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("sync temp note file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close temp note file: %w", err)
	}
	if err := os.Rename(tmpName, canon); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("replace note file: %w", err)
	}
	return nil
}

// CreateNote creates a new local Markdown note file without overwriting existing files.
func CreateNote(dir, filename, title string) (string, error) {
	dir = store.CanonicalPath(dir)
	if dir == "" {
		return "", errors.New("diretório de destino é obrigatório")
	}
	filename = strings.TrimSpace(filename)
	if filename == "" {
		return "", errors.New("nome do arquivo é obrigatório")
	}
	if filepath.IsAbs(filename) || strings.HasPrefix(filename, "~") || strings.HasPrefix(filename, "/") || strings.HasPrefix(filename, `\`) {
		return "", errors.New("nome do arquivo deve ser relativo ao diretório de destino")
	}
	if !isMarkdownFile(filename) {
		filename += ".md"
	}

	fullPath := filepath.Join(dir, filepath.FromSlash(filename))
	fullPath = store.CanonicalPath(fullPath)
	rel, err := filepath.Rel(dir, fullPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", errors.New("nome do arquivo não pode escapar do diretório de destino")
	}
	if _, err := os.Stat(fullPath); err == nil {
		return "", fmt.Errorf("já existe uma nota em %s", fullPath)
	}

	title = strings.TrimSpace(title)
	if title == "" {
		base := filepath.Base(fullPath)
		title = strings.TrimSuffix(base, filepath.Ext(base))
	}

	initial := fmt.Sprintf("# %s\n\n", title)
	if err := SaveNote(fullPath, initial); err != nil {
		return "", err
	}
	return fullPath, nil
}
