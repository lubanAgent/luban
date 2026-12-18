package agents

import (
	"github.com/lubanAgent/luban/agents/summary"
	sdk "github.com/lubanAgent/luban/sdk"
)

// Workbench lists the implementations available to catalog authors. Register
// only code that every authorized author may use. Keep keys unique across packages.
func Workbench() (map[string]any, map[string]sdk.Tool) {
	funcs, local := make(map[string]any), make(map[string]sdk.Tool)
	summary.Register(funcs, local)
	return funcs, local
}
