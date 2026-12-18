package mysql

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

// Generic JSON Schema validation runs first. The hosted workflow editor
// describes named text or file inputs; tool schemas remain unrestricted.
func workflowFieldsSupported(raw json.RawMessage) bool {
	var schema struct {
		Type       string   `json:"type"`
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type        string   `json:"type"`
			Format      string   `json:"format"`
			Title       string   `json:"title"`
			Description string   `json:"description"`
			Examples    []string `json:"examples"`
		} `json:"properties"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&schema); err != nil {
		return false
	}
	if schema.Type != "object" {
		return schema.Type == "" && schema.Properties == nil && schema.Required == nil
	}
	for _, f := range schema.Properties {
		if f.Type != "string" || (f.Format != "" && f.Format != "binary") {
			return false
		}
		if f.Examples != nil && (f.Format == "binary" || len(f.Examples) != 1) {
			return false
		}
	}
	for _, k := range schema.Required {
		if _, ok := schema.Properties[k]; !ok {
			return false
		}
	}
	return true
}

func requireWorkflowFields(raw json.RawMessage) (json.RawMessage, error) {
	var schema struct {
		Type       string                     `json:"type"`
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, err
	}
	if len(schema.Properties) == 0 {
		return nil, Invalid("请在输入表单中添加至少一个字段")
	}
	schema.Required = make([]string, 0, len(schema.Properties))
	for name := range schema.Properties {
		schema.Required = append(schema.Required, name)
	}
	sort.Strings(schema.Required)
	return json.Marshal(schema)
}

func TrialTextSchema(raw json.RawMessage) bool {
	return string(raw) == "" || sameJSON(string(raw), json.RawMessage(`{"type":"string"}`))
}

type MissingField struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

// MissingTrialFields checks types and allowed keys before reporting missing inputs.
func MissingTrialFields(raw, input json.RawMessage) ([]MissingField, error) {
	if !workflowFieldsSupported(raw) {
		return nil, Invalid("此历史输入 Schema 尚不支持文本试跑")
	}
	var schema struct {
		Properties map[string]struct{ Format, Title string }
		Required   []string
	}
	var values map[string]string
	if json.Unmarshal(raw, &schema) != nil || len(schema.Properties) == 0 || json.Unmarshal(input, &values) != nil || values == nil {
		return nil, Invalid("请按输入定义填写任务")
	}
	for key, spec := range schema.Properties {
		if spec.Format != "" {
			return nil, Invalid("文件字段尚未接入试跑：" + key)
		}
	}
	for key := range values {
		if _, ok := schema.Properties[key]; !ok {
			return nil, Invalid("未知输入字段：" + key)
		}
	}
	var missing []MissingField
	for _, key := range schema.Required {
		if strings.TrimSpace(values[key]) == "" {
			title := schema.Properties[key].Title
			if title == "" {
				title = key
			}
			missing = append(missing, MissingField{Key: key, Title: title})
		}
	}
	return missing, nil
}

func CheckTrialFields(raw, input json.RawMessage) error {
	missing, err := MissingTrialFields(raw, input)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return Invalid("请填写：" + missing[0].Key)
	}
	return nil
}
