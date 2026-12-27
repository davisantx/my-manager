package notes

import (
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/davisantx/my-manager/internal/domain"
)

var (
	reInlineCode = regexp.MustCompile("`[^`]*`")
	reWikiLink   = regexp.MustCompile(`(!?)\[\[([^\[\]]+)\]\]`)
	reMdLink     = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	reInlineTag  = regexp.MustCompile(`(?:^|[\s(])#([a-zA-Z0-9][a-zA-Z0-9_/-]*)`)
)

type rawFrontmatter struct {
	Title    string           `yaml:"title"`
	Tags     yamlStringList   `yaml:"tags"`
	Project  string           `yaml:"project"`
	Projects yamlStringList   `yaml:"projects"`
	Related  yamlStringList   `yaml:"related"`
	Links    yamlLinkList     `yaml:"links"`
	Commands []domain.Command `yaml:"commands"`
}

type yamlStringList []string

func (l *yamlStringList) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		var s string
		if err := value.Decode(&s); err != nil {
			return err
		}
		for _, part := range strings.Split(s, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				*l = append(*l, part)
			}
		}
		return nil
	case yaml.SequenceNode:
		var items []string
		if err := value.Decode(&items); err != nil {
			return err
		}
		*l = items
		return nil
	default:
		return nil
	}
}

type yamlLinkList []domain.Link

func (l *yamlLinkList) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.SequenceNode {
		return nil
	}
	for _, item := range value.Content {
		switch item.Kind {
		case yaml.ScalarNode:
			var u string
			if err := item.Decode(&u); err == nil && strings.TrimSpace(u) != "" {
				u = strings.TrimSpace(u)
				*l = append(*l, domain.Link{Label: u, URL: u, Kind: inferLinkKind(u)})
			}
		case yaml.MappingNode:
			var lnk domain.Link
			if err := item.Decode(&lnk); err == nil && strings.TrimSpace(lnk.URL) != "" {
				lnk.URL = strings.TrimSpace(lnk.URL)
				lnk.Label = strings.TrimSpace(lnk.Label)
				if lnk.Label == "" {
					lnk.Label = lnk.URL
				}
				if lnk.Kind == "" {
					lnk.Kind = inferLinkKind(lnk.URL)
				}
				*l = append(*l, lnk)
			}
		}
	}
	return nil
}

func inferLinkKind(u string) string {
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return "web"
	}
	return "file"
}

// Parse reads a local Markdown note's text and extracts frontmatter, title, tags, wikilinks and markdown links.
func Parse(canonPath, relPath, sourceName, sourcePath, content string, modTime time.Time) domain.Note {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	fmYAML, body, hasFM := splitFrontmatter(normalized)

	var fm rawFrontmatter
	if hasFM && strings.TrimSpace(fmYAML) != "" {
		_ = yaml.Unmarshal([]byte(fmYAML), &fm)
	}

	title := strings.TrimSpace(fm.Title)
	var tags []string
	for _, t := range fm.Tags {
		tags = append(tags, strings.TrimPrefix(strings.TrimSpace(t), "#"))
	}

	var projects []string
	if strings.TrimSpace(fm.Project) != "" {
		projects = append(projects, strings.TrimSpace(fm.Project))
	}
	projects = append(projects, fm.Projects...)

	var wikilinks []domain.WikiLink
	var mdLinks []string

	lines := strings.Split(body, "\n")
	inFence := false
	fenceMarker := ""

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			marker := trimmed[:3]
			if !inFence {
				inFence = true
				fenceMarker = marker
			} else if marker == fenceMarker {
				inFence = false
				fenceMarker = ""
			}
			continue
		}
		if inFence {
			continue
		}

		if title == "" && strings.HasPrefix(trimmed, "# ") {
			h1 := strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			if h1 != "" {
				title = h1
			}
		}

		cleanLine := reInlineCode.ReplaceAllString(line, " ")

		// Extract Obsidian [[wikilinks]].
		for _, m := range reWikiLink.FindAllStringSubmatch(cleanLine, -1) {
			isEmbed := m[1] == "!"
			inner := strings.TrimSpace(m[2])
			if inner == "" {
				continue
			}
			wl := parseWikiLinkInner(inner)
			if wl.Target == "" {
				continue
			}
			// Ignore embedded binary assets like ![[diagram.png]].
			if isEmbed && isAssetTarget(wl.Target) {
				continue
			}
			wikilinks = append(wikilinks, wl)
		}

		// Extract local Markdown links [text](other.md).
		for _, m := range reMdLink.FindAllStringSubmatch(cleanLine, -1) {
			target := strings.TrimSpace(m[1])
			if target == "" || strings.HasPrefix(target, "#") {
				continue
			}
			lower := strings.ToLower(target)
			if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
				continue
			}
			if idx := strings.Index(target, "#"); idx != -1 {
				target = target[:idx]
			}
			if strings.HasSuffix(strings.ToLower(target), ".md") || strings.HasSuffix(strings.ToLower(target), ".markdown") {
				mdLinks = append(mdLinks, target)
			}
		}

		// Extract inline #tags (skip heading lines starting with '#').
		if !strings.HasPrefix(trimmed, "#") {
			for _, m := range reInlineTag.FindAllStringSubmatch(cleanLine, -1) {
				if len(m) > 1 {
					tags = append(tags, strings.ToLower(m[1]))
				}
			}
		}
	}

	if title == "" {
		base := filepath.Base(canonPath)
		ext := filepath.Ext(base)
		title = strings.TrimSuffix(base, ext)
	}

	var cmds []domain.Command
	for _, c := range fm.Commands {
		if strings.TrimSpace(c.Run) == "" {
			continue
		}
		if c.Name == "" {
			c.Name = c.Run
		}
		if c.ID == "" {
			c.ID = domain.Slugify(c.Name)
		}
		if c.Mode == "" {
			c.Mode = domain.CommandModePanel
		}
		cmds = append(cmds, c)
	}

	return domain.Note{
		ID:             canonPath,
		Path:           canonPath,
		RelPath:        filepath.ToSlash(relPath),
		SourceName:     sourceName,
		SourcePath:     sourcePath,
		Title:          title,
		Content:        content,
		Body:           body,
		Tags:           domain.DedupeStrings(tags),
		Links:          []domain.Link(fm.Links),
		Commands:       cmds,
		Wikilinks:      wikilinks,
		MarkdownLinks:  domain.DedupeStrings(mdLinks),
		ProjectIDs:     domain.DedupeStrings(projects),
		ManualRelated:  domain.DedupeStrings(fm.Related),
		ModTime:        modTime,
		HasFrontmatter: hasFM,
	}
}

func splitFrontmatter(text string) (fm string, body string, ok bool) {
	if !strings.HasPrefix(text, "---\n") && text != "---" {
		return "", text, false
	}
	rest := strings.TrimPrefix(text, "---\n")
	lines := strings.Split(rest, "\n")
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if t == "---" || t == "..." {
			return strings.Join(lines[:i], "\n"), strings.Join(lines[i+1:], "\n"), true
		}
	}
	return "", text, false
}

func parseWikiLinkInner(inner string) domain.WikiLink {
	wl := domain.WikiLink{Raw: inner}
	targetPart := inner
	if pipe := strings.Index(inner, "|"); pipe != -1 {
		targetPart = strings.TrimSpace(inner[:pipe])
		wl.Alias = strings.TrimSpace(inner[pipe+1:])
	}
	if hash := strings.Index(targetPart, "#"); hash != -1 {
		wl.Heading = strings.TrimSpace(targetPart[hash+1:])
		targetPart = strings.TrimSpace(targetPart[:hash])
	}
	wl.Target = targetPart
	return wl
}

func isAssetTarget(target string) bool {
	ext := strings.ToLower(filepath.Ext(target))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".pdf", ".mp4", ".mp3", ".wav":
		return true
	}
	return false
}
