package skill

import (
	"errors"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v2"
)

// MarkdownDraft contains the fields the hosted editor can import from SKILL.md.
type MarkdownDraft struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	Instructions  string `json:"instructions"`
	ExtraMetadata bool   `json:"extra_metadata"`
}

func ParseMarkdown(raw string) (MarkdownDraft, error) {
	var draft MarkdownDraft
	if len(raw) > 1<<20 || !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return draft, errors.New("请选择 1 MiB 以内的 UTF-8 Markdown 文件")
	}
	text := strings.ReplaceAll(strings.TrimPrefix(raw, "\ufeff"), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if strings.TrimSpace(lines[0]) == "---" {
		end := 1
		for end < len(lines) && strings.TrimSpace(lines[end]) != "---" {
			end++
		}
		if end == len(lines) {
			return draft, errors.New("文件开头的 YAML 缺少结束分隔线 ---")
		}
		header := strings.Join(lines[1:end], "\n")
		var meta map[string]interface{}
		if err := yaml.UnmarshalStrict([]byte(header), &meta); err != nil {
			return draft, errors.New("文件头需要使用有效的 YAML")
		}
		for key, v := range meta {
			switch key {
			case "name", "description":
				value, ok := v.(string)
				if !ok {
					return draft, errors.New("文件头的 name 和 description 需要是文本")
				}
				if key == "name" {
					draft.Name = value
				} else {
					draft.Description = value
				}
			default:
				draft.ExtraMetadata = true
			}
		}
		text = strings.Join(lines[end+1:], "\n")
	}
	draft.Instructions = strings.TrimSpace(text)
	if draft.Instructions == "" {
		return draft, errors.New("文件缺少使用说明正文")
	}
	if draft.Name == "" {
		for _, line := range strings.Split(text, "\n") {
			if title, ok := strings.CutPrefix(line, "# "); ok {
				draft.Name = strings.TrimSpace(title)
				break
			}
		}
	}
	return draft, nil
}
