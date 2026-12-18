package web

import (
	"bytes"
	"net/http"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
)

var skillMarkdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
)

func (p *Platform) markdownPreview(c *gin.Context) {
	var input struct {
		Markdown string `json:"markdown"`
	}
	if !body(c, &input) {
		return
	}
	if len(input.Markdown) > 1<<20 {
		fail(c, store.Invalid("预览文件不能超过 1 MiB"))
		return
	}
	var rendered bytes.Buffer
	if err := skillMarkdown.Convert([]byte(input.Markdown), &rendered); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"html": rendered.String()})
}
