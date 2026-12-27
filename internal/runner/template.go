package runner

import (
	"strings"
)

// ContextVars holds placeholder values expanded into custom commands and workdirs.
type ContextVars struct {
	Path string // selected project, note, or file path
	Dir  string // working directory (project dir or parent dir of note/file)
	Name string // project name or note title
	File string // selected file inside a project explorer (or note path)
	URL  string // link URL when invoking an opener
}

// ExpandCommand replaces {{placeholders}} with shell-safe quoted values.
func ExpandCommand(tmpl string, vars ContextVars) string {
	replacer := strings.NewReplacer(
		"{{path}}", shellQuote(vars.Path),
		"{{dir}}", shellQuote(vars.Dir),
		"{{name}}", shellQuote(vars.Name),
		"{{file}}", shellQuote(vars.File),
		"{{url}}", shellQuote(vars.URL),
	)
	return replacer.Replace(tmpl)
}

// ExpandPlain replaces {{placeholders}} without shell quoting (for exec.Cmd.Dir, etc.).
func ExpandPlain(tmpl string, vars ContextVars) string {
	replacer := strings.NewReplacer(
		"{{path}}", vars.Path,
		"{{dir}}", vars.Dir,
		"{{name}}", vars.Name,
		"{{file}}", vars.File,
		"{{url}}", vars.URL,
	)
	return replacer.Replace(tmpl)
}

// EnvVars returns MY_MANAGER_* environment entries matching ContextVars.
func (v ContextVars) EnvVars() []string {
	return []string{
		"MY_MANAGER_PATH=" + v.Path,
		"MY_MANAGER_DIR=" + v.Dir,
		"MY_MANAGER_NAME=" + v.Name,
		"MY_MANAGER_FILE=" + v.File,
		"MY_MANAGER_URL=" + v.URL,
	}
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if isSafeBareWord(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func isSafeBareWord(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '/' || c == '.' || c == '_' || c == '-' || c == ':' || c == '=' || c == '+' || c == '@' {
			continue
		}
		return false
	}
	return true
}
