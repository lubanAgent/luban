// Package skillfile exposes text attachments from bound Skills.
package skillfile

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/lubanAgent/luban/internal/runcontext"
)

const Name = "read_skill_file"
const Description = "读取当前节点已绑定 Skill 的文本附件。skill_key 使用 Skill 标识，path 使用 SKILL.md 引用的相对路径。"

// UsagePrompt is shared by local and hosted nodes with readable attachments.
const UsagePrompt = "【Skill 附件】需要附件时，调用 read_skill_file，传入该 Skill 的标识和正文引用的原始相对路径。读取成功后直接使用返回内容，不要把标题当作文件名或重复读取。若返回 invalid_path，仅从返回的路径清单中核对路径。不要猜测路径或未读到的内容，无需创建目录或下载文件。"

const MaxBytes = 1 << 20

// ValidPath describes an attachment relative to its Skill, in either store.
func ValidPath(name string) bool {
	return fs.ValidPath(name) && name != "." && name != "SKILL.md" && len(name) <= 255 &&
		!strings.ContainsAny(name, "\\:") && strings.IndexFunc(name, unicode.IsControl) < 0
}

func ValidText(data []byte) bool {
	return len(data) <= MaxBytes && utf8.Valid(data) && bytes.IndexByte(data, 0) < 0
}

type Request struct {
	Skill string `json:"skill_key"`
	Path  string `json:"path"`
}

// MissingPath lets a model correct its input without aborting the Run.
type MissingPath struct {
	Paths []string
}

func (*MissingPath) Error() string {
	return "该路径不在已绑定 Skill 的附件清单中，请从 paths 选择"
}

type Tool struct {
	Read func(context.Context, Request) (string, error)
}

func (Tool) Name() string        { return Name }
func (Tool) Description() string { return Description }
func (Tool) Input() any          { return Request{} }
func (t Tool) Invoke(c *gin.Context, input any) (any, error) {
	req, ok := input.(Request)
	if !ok || req.Skill == "" || !ValidPath(req.Path) {
		return nil, errors.New("无效的 Skill 或附件相对路径")
	}
	content, err := t.Read(runcontext.Context(c), req)
	var missing *MissingPath
	if errors.As(err, &missing) {
		return map[string]any{"status": "invalid_path", "message": missing.Error(), "paths": missing.Paths}, nil
	}
	return content, err
}
