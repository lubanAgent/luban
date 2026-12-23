package mysql

import (
	"fmt"
	"strings"
)

type FlowStep struct {
	NodeUID         string         `json:"node_uid,omitempty"`
	MCPConnections  []uint64       `json:"mcp_connections,omitempty"`
	Name            string         `json:"name"`
	Type            string         `json:"type"`
	Func            string         `json:"func,omitempty"`
	FunctionID      uint64         `json:"function_id,omitempty"`
	Model           string         `json:"modelName,omitempty"`
	ReasoningEffort string         `json:"reasoningEffort,omitempty"`
	Prompt          string         `json:"systemPrompt,omitempty"`
	Temperature     *float64       `json:"temperature,omitempty"`
	MaxLoopCount    *int           `json:"maxLoopCount,omitempty"`
	Skills          []SkillBinding `json:"skills,omitempty"`
	Tools           []uint64       `json:"tools,omitempty"`
}

// Flat model fields are read only for legacy revisions. New writes use Flow.
type agentSettings struct {
	Artifacts       []string   `json:"artifacts,omitempty"`
	BaseURL         string     `json:"baseUrl,omitempty"`
	ModelKeyCipher  string     `json:"modelKeyCipher,omitempty"`
	MaxLoopCount    *int       `json:"maxLoopCount,omitempty"`
	ProjectKey      string     `json:"projectKey,omitempty"`
	SourceAppKey    string     `json:"sourceAppKey,omitempty"`
	Mode            string     `json:"mode"`
	Flow            []FlowStep `json:"flow,omitempty"`
	Prompt          string     `json:"prompt,omitempty"`
	Model           string     `json:"model,omitempty"`
	ReasoningEffort string     `json:"reasoningEffort,omitempty"`
}

func validReasoningEffort(effort string) bool {
	switch effort {
	case "", "off", "low", "medium", "high":
		return true
	default:
		return false
	}
}

// Steps normalizes the flat Loop input used by older clients and revisions.
// Persisted nodes take precedence over any compatibility fields.
func (d Definition) Steps() []FlowStep {
	if len(d.Flow) > 0 || d.Mode != "loop" {
		return d.Flow
	}
	return []FlowStep{{Type: "model", Name: d.Name, Model: d.Model, Prompt: d.Prompt,
		ReasoningEffort: d.ReasoningEffort, MaxLoopCount: d.MaxLoopCount,
		Skills: d.Skills, Tools: d.Tools, MCPConnections: d.MCPConnections}}
}

// Keep the original single-model API response without storing a second copy.
func (d *Definition) projectLoop() {
	step := d.Flow[0]
	d.Prompt, d.Model, d.ReasoningEffort, d.MaxLoopCount = step.Prompt, step.Model, step.ReasoningEffort, step.MaxLoopCount
}

// NeedsModel also covers legacy Loop revisions with top-level model settings.
func (d Definition) NeedsModel() bool {
	if d.Mode == "loop" {
		return true
	}
	for _, step := range d.Flow {
		if step.Type == "model" {
			return true
		}
	}
	return false
}

func (d Definition) TextLoop() bool {
	return d.Mode == "loop" && TrialTextSchema(d.InputSchema)
}

// When nodes are supplied, derive execution mode and revision bindings from
// the nodes. Keep the flat Loop contract for older clients without a flow.
func (d *Definition) validateAgent() error {
	if d.Mode != "" && d.Mode != "loop" && d.Mode != "workflow" {
		return Invalid("无效的执行方式")
	}
	if d.Flow == nil && d.Mode != "workflow" {
		d.Mode = "loop"
		if d.MaxLoopCount != nil && *d.MaxLoopCount < 1 {
			return Invalid("最大轮次必须为正整数")
		}
		d.Model = strings.TrimSpace(d.Model)
		if d.Model == "" {
			return Invalid("请填写模型名")
		}
		if !validReasoningEffort(d.ReasoningEffort) {
			return Invalid("请选择有效的思考程度")
		}
		if strings.TrimSpace(d.Prompt) == "" {
			return Invalid("请填写 Agent 指令")
		}
		return nil
	}
	if len(d.Flow) == 0 || len(d.Flow) > 64 {
		return Invalid("请配置 1 至 64 个节点")
	}
	if err := ensureNodeIDs(d.Flow); err != nil {
		return err
	}
	d.Mode = "workflow"
	d.Skills, d.Tools, d.MCPConnections = nil, nil, nil
	d.Prompt, d.Model, d.ReasoningEffort, d.MaxLoopCount = "", "", "", nil
	connections := map[uint64]bool{}
	revisions := make(map[uint64]uint64)
	tools := make(map[uint64]bool)
	for i, step := range d.Flow {
		at := fmt.Sprintf("第 %d 步", i+1)
		if strings.TrimSpace(step.Name) == "" {
			return Invalid(at + "需要名称")
		}
		switch step.Type {
		case "function":
			if !validKey.MatchString(step.Func) {
				return Invalid(at + "需要有效的函数标识")
			}
			if step.Prompt != "" || step.Model != "" || step.ReasoningEffort != "" || step.Temperature != nil || step.MaxLoopCount != nil || len(step.Skills)+len(step.Tools)+len(step.MCPConnections) > 0 {
				return Invalid(at + "函数节点包含模型设置")
			}
		case "model":
			d.Flow[i].Model = strings.TrimSpace(step.Model)
			if d.Flow[i].Model == "" {
				return Invalid(at + "请填写模型名")
			}
			if !validReasoningEffort(step.ReasoningEffort) {
				return Invalid(at + "请选择有效的思考程度")
			}
			if step.Temperature != nil && (*step.Temperature < 0 || *step.Temperature > 2) {
				return Invalid(at + "温度取值为 0 至 2")
			}
			if step.MaxLoopCount != nil && *step.MaxLoopCount < 1 {
				return Invalid(at + "循环上限须为正整数")
			}
			if strings.TrimSpace(step.Prompt) == "" || step.Func != "" || step.FunctionID != 0 {
				return Invalid(at + "请核对模型指令")
			}
		default:
			return Invalid(at + "的节点类型无效")
		}
		seen := map[uint64]bool{}
		for _, id := range step.MCPConnections {
			if id == 0 || seen[id] {
				return Invalid(at + "MCP 连接无效或重复")
			}
			seen[id] = true
			if !connections[id] {
				d.MCPConnections = append(d.MCPConnections, id)
				connections[id] = true
			}
		}
		for _, b := range step.Skills {
			if b.ID == 0 || b.Revision == 0 || b.DraftID != "" {
				return Invalid(at + "的 Skill 修订无效")
			}
			if n, exists := revisions[b.ID]; exists {
				if n != b.Revision {
					return Invalid(at + "与其他步骤绑定了同一 Skill 的不同修订")
				}
			} else {
				revisions[b.ID] = b.Revision
				d.Skills = append(d.Skills, b)
			}
		}
		for _, id := range step.Tools {
			if id == 0 {
				return Invalid(at + "的 Tool 标识无效")
			}
			if !tools[id] {
				tools[id] = true
				d.Tools = append(d.Tools, id)
			}
		}
	}
	if len(d.Flow) == 1 && d.Flow[0].Type == "model" {
		d.Mode = "loop"
		d.projectLoop()
	}
	return nil
}
