// Package skillfile exposes immutable reference documents from bound Skills.
package skillfile

import (
	"context"
	"errors"

	"github.com/gin-gonic/gin"
	sdk "github.com/lubanAgent/luban/sdk"
)

const Name = "read_skill_file"
const Description = "读取本次 Run 已绑定 Skill 修订中的文本附件。skill_key 使用 Skill 标识，path 使用 SKILL.md 引用的相对路径。"

type Request struct {
	Skill string `json:"skill_key"`
	Path  string `json:"path"`
}

// MissingPath lets a model correct its input without aborting the Run.
type MissingPath struct {
	Paths []string
}

func (*MissingPath) Error() string {
	return "该路径不在绑定修订的附件清单中，请从 paths 选择"
}

type Tool struct {
	Read func(context.Context, Request) (string, error)
}

func (Tool) Name() string        { return Name }
func (Tool) Description() string { return Description }
func (Tool) Input() any          { return Request{} }
func (t Tool) Invoke(c *gin.Context, input any) (any, error) {
	content, err := t.Read(sdk.Context(c), input.(Request))
	var missing *MissingPath
	if errors.As(err, &missing) {
		return map[string]any{"status": "invalid_path", "message": missing.Error(), "paths": missing.Paths}, nil
	}
	return content, err
}
