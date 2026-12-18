package mcpconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

const hidden = "••••••"

// HasMaskedHeaders reports whether the editable template hides literal header values.
func (c Config) HasMaskedHeaders() bool {
	for _, value := range c.Headers {
		if strings.Contains(maskLiteral(value), hidden) {
			return true
		}
	}
	return false
}

func (c Config) sourceObject() map[string]any {
	var source map[string]any
	decoder := json.NewDecoder(bytes.NewReader(c.Source))
	decoder.UseNumber()
	if decoder.Decode(&source) != nil || source == nil {
		source = map[string]any{"url": c.URL, "type": c.Type}
		headers := make(map[string]any, len(c.Headers))
		for name, value := range c.Headers {
			headers[name] = value
		}
		if len(headers) > 0 {
			source["headers"] = headers
		}
	}
	return source
}

// Display preserves the JSON shape and variable references while masking literal credentials.
func (c Config) Display() map[string]any {
	source := c.sourceObject()
	for key, value := range source {
		switch key {
		case "url", "type":
			continue
		case "env_http_headers":
			if entries, ok := value.(map[string]any); ok {
				for name, entry := range entries {
					if text, ok := entry.(string); ok && !variableName.MatchString(text) {
						entries[name] = maskLiteral(text)
					}
				}
			}
		default:
			source[key] = displayJSON(value)
		}
	}
	return source
}

func displayJSON(value any) any {
	switch v := value.(type) {
	case string:
		return maskLiteral(v)
	case []any:
		for i, item := range v {
			v[i] = displayJSON(item)
		}
	case map[string]any:
		for key, item := range v {
			v[key] = displayJSON(item)
		}
	}
	return value
}

func maskLiteral(s string) string {
	if s == "" {
		return ""
	}
	if prefix, rest, ok := strings.Cut(s, " "); ok && prefix == "Bearer" {
		return "Bearer " + maskLiteral(rest)
	}
	var parts []string
	end := 0
	for _, span := range placeholder.FindAllStringIndex(s, -1) {
		if span[0] > end {
			parts = append(parts, hidden)
		}
		parts = append(parts, s[span[0]:span[1]])
		end = span[1]
	}
	if end < len(s) {
		parts = append(parts, hidden)
	}
	return strings.Join(parts, "")
}

// RestoreDisplay resolves redacted literals from the previous template at the same JSON field.
func (c Config) RestoreDisplay(previous Config) (Config, bool, error) {
	source := c.sourceObject()
	restored, err := restoreLiterals(source, previous.sourceObject(), previous.Display())
	if err != nil {
		return c, false, err
	}
	if !restored {
		return c, false, nil
	}
	if c.URL != previous.URL {
		return c, false, fmt.Errorf("服务地址已更换，请重新填写 JSON 中遮罩的值")
	}
	raw, err := json.Marshal(source)
	if err != nil {
		return c, false, err
	}
	c = Config{}
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, false, err
	}
	c.Source = raw
	c, err = normalize(c)
	return c, true, err
}

func restoreLiterals(in map[string]any, prior any, shown any) (bool, error) {
	before, _ := prior.(map[string]any)
	display, _ := shown.(map[string]any)
	changed := false
	for key, value := range in {
		restored, ok, err := restoreLiteral(value, before[key], display[key])
		if err != nil {
			return false, err
		}
		in[key] = restored
		changed = changed || ok
	}
	return changed, nil
}

func restoreLiteral(value, prior, shown any) (any, bool, error) {
	switch v := value.(type) {
	case string:
		if strings.Contains(v, hidden) {
			before, ok := prior.(string)
			if display, _ := shown.(string); !ok || display != v {
				return nil, false, fmt.Errorf("JSON 中有遮罩值发生变化，请重新填写该字段的完整值")
			}
			return before, true, nil
		}
	case map[string]any:
		changed, err := restoreLiterals(v, prior, shown)
		return v, changed, err
	case []any:
		before, _ := prior.([]any)
		display, _ := shown.([]any)
		changed := false
		for i, item := range v {
			var old, masked any
			if i < len(before) && i < len(display) {
				old, masked = before[i], display[i]
			}
			restored, ok, err := restoreLiteral(item, old, masked)
			if err != nil {
				return nil, false, err
			}
			v[i] = restored
			changed = changed || ok
		}
		return v, changed, nil
	}
	return value, false, nil
}
