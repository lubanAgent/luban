package run

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/lubanAgent/luban/internal/app/mcpclient"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/internal/app/skill"
	sdk "github.com/lubanAgent/luban/sdk"

	"github.com/lubanAgent/luban/tools/skillfile"

	"gorm.io/gorm"
)

type checkedTool struct {
	sdk.Tool
	check func(context.Context) error
}

type TrialToolSet struct {
	mcpTools        map[uint64][]string
	missingMCP      map[uint64]string
	boundLocalTools int
	runnable        []sdk.Tool
	DisplayNames    map[string]string
	localTools      map[uint64]string
	readOnly        map[string]bool
}

func (t checkedTool) Invoke(c *gin.Context, input any) (any, error) {
	if err := t.check(sdk.Context(c)); err != nil {
		return nil, err
	}
	return t.Tool.Invoke(c, input)
}

// TrialTools builds only bound capabilities. Frozen draft attachments never fall back to head.
func TrialTools(db *gorm.DB, actor store.Member, d store.Definition, objects skill.Objects, mcpConfig mcpclient.Config, registered map[string]sdk.Tool, frozen ...store.TrialSkill) (TrialToolSet, error) {
	tools := TrialToolSet{readOnly: map[string]bool{}, DisplayNames: make(map[string]string), localTools: make(map[uint64]string), mcpTools: map[uint64][]string{}, missingMCP: map[uint64]string{}}
	catalog, _ := store.Kind("tools")
	for _, id := range d.Tools {
		item, err := store.Get(db, catalog, actor, id, 0)
		if err != nil {
			return TrialToolSet{}, err
		}
		var supplied sdk.Tool
		if item.Definition.Kind == "go" {
			supplied = registered[item.ResourceKey]
			if supplied != nil && supplied.Name() != item.ResourceKey {
				return TrialToolSet{}, store.Invalid("工作流工具标识不匹配")
			}
		}
		if !item.Enabled {
			return TrialToolSet{}, store.Invalid("绑定的工具已停用：" + item.Name)
		}
		if item.Definition.ImplRef != item.ResourceKey || !(item.Definition.Kind == "system" || supplied != nil) {
			return TrialToolSet{}, store.Invalid("当前试跑尚未接入绑定的业务工具：" + item.Name)
		}
		var impl sdk.Tool
		switch item.ResourceKey {
		case skillfile.Name:
			if objects == nil {
				return TrialToolSet{}, store.Invalid("当前实例尚未配置附件存储")
			}
			impl = skillfile.Tool{Read: func(ctx context.Context, in skillfile.Request) (string, error) {
				skills, _ := store.Kind("skills")
				for _, binding := range d.Skills {
					if binding.DraftID != "" {
						for _, doc := range frozen {
							if skillBinding(doc) != binding || doc.Key != in.Skill {
								continue
							}
							var row struct{ OwnerID uint64 }
							if err := db.WithContext(ctx).Table("tblLubanSkill").Select("owner_id").Where("id=? AND skill_key=? AND enabled=1 AND is_deleted=0", binding.ID, in.Skill).Take(&row).Error; err != nil || !actor.Admin() && row.OwnerID != actor.ID {
								return "", store.Forbidden
							}
							return readBoundText(ctx, objects, doc.Files, in.Path)
						}
						continue
					}
					info, err := store.Get(db.WithContext(ctx), skills, actor, binding.ID, binding.Revision)
					if err != nil {
						return "", err
					}
					if info.ResourceKey != in.Skill {
						continue
					}
					if !info.Enabled {
						return "", store.Invalid("绑定的 Skill 已停用")
					}
					return readBoundText(ctx, objects, info.Attachments, in.Path)
				}
				return "", store.Invalid("本次 Run 未绑定该 Skill")
			}}
		default:
			if supplied != nil {
				impl = supplied
				break
			}
			return TrialToolSet{}, store.Invalid("找不到工具实现")
		}
		tools.boundLocalTools++
		tools.readOnly[impl.Name()] = item.Definition.AccessMode == "read"
		tools.DisplayNames[impl.Name()] = item.Name
		tools.localTools[id] = impl.Name()
		tools.runnable = append(tools.runnable, checkedTool{impl, func(ctx context.Context) error {
			current, err := store.Get(db.WithContext(ctx), catalog, actor, id, 0)
			if err != nil {
				return err
			}
			if !current.Enabled || current.Definition.Kind != item.Definition.Kind || current.Definition.AccessMode != item.Definition.AccessMode || current.Definition.ImplRef != item.Definition.ImplRef {
				return store.Invalid("工具已停用或配置已变更")
			}
			return nil
		}})
	}
	for _, id := range d.MCPConnections {
		conn, err := store.GetMCPConnection(db, actor, id)
		if err != nil {
			return TrialToolSet{}, err
		}
		tools.mcpTools[id] = nil
		if !conn.Enabled {
			tools.missingMCP[id] = conn.ConnectionKey + "（MCP 已停用）"
			continue
		}
		ctx := db.Statement.Context
		specs, err := mcpConfig.Discover(ctx, conn)
		if err != nil || len(specs) == 0 {
			tools.missingMCP[id] = conn.ConnectionKey + "（MCP 无可用的只读工具）"
			continue
		}
		for _, spec := range specs {
			tool := remoteTool{spec: spec, conn: conn, actor: actor, db: db, config: mcpConfig}
			tools.mcpTools[id] = append(tools.mcpTools[id], tool.Name())
			tools.DisplayNames[tool.Name()] = conn.ConnectionKey + " / " + spec.Name
			tools.runnable = append(tools.runnable, tool)
		}
	}
	return tools, nil
}

// Only expose the tools of this model node, even though the Run discovers
// each distinct connection once and registers a shared set of implementations.
func (t TrialToolSet) forNode(step store.FlowStep) (names, unavailable []string, err error) {
	for _, id := range step.Tools {
		name := t.localTools[id]
		if name == "" {
			return nil, nil, store.Invalid("绑定的工具不可用")
		}
		names = append(names, name)
	}
	for _, id := range step.MCPConnections {
		specs, ok := t.mcpTools[id]
		if !ok {
			return nil, nil, store.Invalid("未绑定此 MCP 连接")
		}
		if reason := t.missingMCP[id]; reason != "" {
			unavailable = append(unavailable, reason)
			continue
		}
		names = append(names, specs...)
	}
	return names, unavailable, nil
}

func readBoundText(ctx context.Context, objects skill.Objects, files []store.File, path string) (string, error) {
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.RelativePath)
		if f.RelativePath == path {
			return store.ReadReferenceText(ctx, objects, f)
		}
	}
	return "", &skillfile.MissingPath{Paths: paths}
}

type guardedTool struct {
	sdk.Tool
	kind string
}

func currentWindow(c *gin.Context) *Window {
	v, _ := c.Get(windowKey)
	w, _ := v.(*Window)
	return w
}

func (t guardedTool) Invoke(c *gin.Context, input any) (any, error) {
	w := currentWindow(c)
	if w == nil || w.Authorize == nil {
		return t.Tool.Invoke(c, input)
	}
	scope, ok := sdk.CurrentAgent(c)
	if !ok {
		return nil, store.Forbidden
	}
	return w.dispatch(c, scope.FlowIndex, t.kind, t.Name(), input, func() (any, error) {
		return t.Tool.Invoke(c, input)
	})
}
