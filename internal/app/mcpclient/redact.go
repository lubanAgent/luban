package mcpclient

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

var bearer = regexp.MustCompile(`(?i)\bBearer[ \t]+[A-Za-z0-9._~+/=-]+`)
var sensitiveField = regexp.MustCompile(`(?i)^(authorization|proxy-authorization|cookie|set-cookie|password|passwd|api[_-]?key|app[_-]?key_secret|access[_-]?token|refresh[_-]?token|token|client[_-]?secret|secret[_-]?key)$`)

// Redact removes structured credentials, including JSON encoded in a ToolCall's arguments.
func Redact(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return json.RawMessage(`"[无法解析]"`)
	}
	cleaned, changed := redactValue(v, 0)
	if !changed {
		return raw
	}
	safe, err := json.Marshal(cleaned)
	if err != nil {
		return json.RawMessage(`"[已省略]"`)
	}
	return safe
}
func redactValue(v any, depth int) (any, bool) {
	if depth >= 64 {
		return "[已省略]", true
	}
	changed := false
	switch node := v.(type) {
	case map[string]any:
		for k, x := range node {
			if sensitiveField.MatchString(k) {
				node[k] = "[已脱敏]"
				changed = true
				continue
			}
			val, c := redactValue(x, depth+1)
			if c {
				node[k] = val
				changed = true
			}
		}
	case []any:
		for i, x := range node {
			val, c := redactValue(x, depth+1)
			if c {
				node[i] = val
				changed = true
			}
		}
	case string:
		trimmed := strings.TrimSpace(node)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			var nested any
			decoder := json.NewDecoder(strings.NewReader(trimmed))
			decoder.UseNumber()
			if json.Valid([]byte(trimmed)) && decoder.Decode(&nested) == nil {
				val, c := redactValue(nested, depth+1)
				if c {
					b, _ := json.Marshal(val)
					return string(b), true
				}
			}
		}
		masked := bearer.ReplaceAllString(node, "Bearer [已脱敏]")
		return masked, masked != node
	}
	return v, changed
}
