package functions

import (
	"github.com/gin-gonic/gin"
	sdk "github.com/lubanAgent/luban/sdk"
	"strings"
)

// Normalize is a deterministic first step for a text workflow.
func Normalize(_ *gin.Context, in sdk.Request) string {
	var parts []string
	for _, message := range in.Messages {
		for _, block := range message.Content {
			parts = append(parts, strings.Fields(block.Text)...)
		}
	}
	return strings.Join(parts, " ")
}
