package mysql

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lubanAgent/luban/tools/skillfile"
	schema "github.com/santhosh-tekuri/jsonschema/v6"
)

type localSchemas struct{}

func (localSchemas) Load(string) (any, error) {
	return nil, errors.New("external schema reference disabled")
}
func validateSchema(raw json.RawMessage, field string) error {
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return Invalid(field + " 必须是 JSON Schema 对象")
	}
	c := schema.NewCompiler()
	c.UseLoader(localSchemas{})
	const uri = "urn:luban:schema"
	v, err := schema.UnmarshalJSON(bytes.NewReader(raw))
	if err == nil {
		err = c.AddResource(uri, v)
	}
	if err == nil {
		_, err = c.Compile(uri)
	}
	if err != nil {
		return Invalid(field + " 的 JSON Schema 定义无效")
	}
	return nil
}
func (d *Definition) validate(kind string) error {
	d.Name = strings.TrimSpace(d.Name)
	if !validKey.MatchString(d.Key) {
		return Invalid("标识需为 1 至 96 位字母、数字、点、横线或下划线")
	}
	if d.Name == "" || utf8.RuneCountInString(d.Name) > 160 {
		return Invalid("名称必填，最长 160 字")
	}
	if len(d.Description) > 60000 {
		return Invalid("说明过长")
	}
	switch kind {
	case "agents":
		if len(d.Artifacts) > 32 {
			return Invalid("每个修订最多声明 32 份产物")
		}
		for _, name := range d.Artifacts {
			if !fs.ValidPath(name) || !strings.HasPrefix(name, "output/") || len(name) > 240 || strings.ContainsAny(name, "\\:") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
				return Invalid("产物路径必须是 output/ 下的相对文件路径")
			}
		}
		if err := d.validateAgent(); err != nil {
			return err
		}
		if len(d.InputSchema) == 0 {
			d.InputSchema = json.RawMessage(`{"type":"string"}`)
		}
		if err := validateSchema(d.InputSchema, "输入声明"); err != nil {
			return err
		}
		if len(d.OutputSchema) > 0 && string(d.OutputSchema) != "null" {
			return validateSchema(d.OutputSchema, "输出声明")
		}
	case "skills":
		if strings.TrimSpace(d.Instructions) == "" {
			return Invalid("请填写 Skill 正文")
		}
		return validateSkillFiles(d.Files)
	case "tools":
		if !validKey.MatchString(d.Kind) || len(d.Kind) > 16 || strings.TrimSpace(d.ImplRef) == "" || len(d.ImplRef) > 255 {
			return Invalid("请核对工具类型和实现标识")
		}
		if d.AccessMode != "read" && d.AccessMode != "write" {
			return Invalid("请选择读或写的工具属性")
		}
		return validateSchema(d.InputSchema, "输入 Schema")
	}
	return nil
}

func validateSkillFiles(files []FileInput) error {
	seen := map[string]bool{"SKILL.md": true}
	if len(files) > 64 {
		return Invalid("每版最多 64 份附件")
	}
	for _, f := range files {
		if !skillfile.ValidPath(f.Path) || seen[f.Path] {
			return Invalid("文件路径无效、重复或与入口 SKILL.md 冲突")
		}
		if f.SourcePath != "" && f.Content != nil {
			return Invalid("复用旧文件和写入新内容只能选择一种")
		}
		if f.Content != nil && len(*f.Content) > skillfile.MaxBytes {
			return Invalid("附件大小超过 1 MiB")
		}
		seen[f.Path] = true
	}
	for name := range seen {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if seen[dir] {
				return Invalid("文件和目录不能使用同一路径：" + dir)
			}
		}
	}

	return nil
}
