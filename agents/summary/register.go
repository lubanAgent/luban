// Package summary exposes the example's Go implementations to the workbench.
package summary

import (
	"github.com/lubanAgent/luban/agents/summary/functions"
	"github.com/lubanAgent/luban/agents/summary/tools"
	sdk "github.com/lubanAgent/luban/sdk"
)

func Register(funcs map[string]any, local map[string]sdk.Tool) {
	funcs["normalize_text"] = functions.Normalize
	count := tools.CountText{}
	local[count.Name()] = count
}
