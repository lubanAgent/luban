package tools

import (
	"github.com/gin-gonic/gin"
	"unicode/utf8"
)

type CountText struct{}
type CountInput struct {
	Text string `json:"text"`
}

func (CountText) Name() string        { return "count_text" }
func (CountText) Description() string { return "统计文本的 Unicode 码点数，包含空白。" }
func (CountText) Input() any          { return CountInput{} }
func (CountText) Invoke(_ *gin.Context, input any) (any, error) {
	return utf8.RuneCountInString(input.(CountInput).Text), nil
}
