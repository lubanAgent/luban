// Package run assembles explicitly selected hosted revisions for synchronous trials.
package run

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	sdk "github.com/lubanAgent/luban/sdk"
	"github.com/lubanAgent/luban/tools/skillfile"
)

func request(text string) sdk.Request {
	return sdk.Request{Messages: []sdk.Message{{Role: sdk.RoleUser, Content: []sdk.Part{{Type: sdk.PartText, Text: text}}}}}
}

func inputText(d store.Definition, raw json.RawMessage) (string, error) {
	if store.TrialTextSchema(d.InputSchema) {
		var input string
		if json.Unmarshal(raw, &input) != nil || strings.TrimSpace(input) == "" {
			return "", store.Invalid("请输入任务文本")
		}
		return input, nil
	}
	if err := store.CheckTrialFields(d.InputSchema, raw); err != nil {
		return "", err
	}
	var fields map[string]string
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(fields)
	return string(encoded), err
}

// Build preflights every declared dependency before the first model request.
func Build(d store.Definition, models []store.Model, key string, documents []store.TrialSkill, trace sdk.TraceWriter, tools TrialToolSet, functions map[string]any, workflowModelTimeout time.Duration, workspace ...sdk.Options) (*sdk.Runtime, error) {
	if len(d.OutputSchema) > 0 && string(d.OutputSchema) != "null" {
		return nil, store.Invalid("当前试跑仅支持文本输出")
	}
	if len(d.Tools) != tools.boundLocalTools {
		return nil, store.Invalid("当前试跑尚未接入绑定的业务工具")
	}
	bound := make(map[store.SkillBinding]string)
	allowed := map[int]map[string]bool{}
	if len(documents) != len(d.Skills) {
		return nil, store.Invalid("绑定的 Skill 修订已不可用")
	}
	skills := make([]sdk.Skill, 0, len(documents))
	for _, doc := range documents {
		bound[store.SkillBinding{ID: doc.SkillID, Revision: doc.Revision}] = doc.Key
		description := strings.TrimSpace(doc.Description)
		if description == "" {
			description = doc.Name
		}
		skills = append(skills, sdk.Skill{Name: doc.Key, Description: description, Content: doc.Instructions})

	}
	steps := d.Flow
	if d.Mode == "loop" {
		// Legacy revisions only have top-level fields. The worker may append
		// clarification instructions to the effective prompt for a text Loop.
		step := store.FlowStep{Type: "model", Name: d.Name, Model: d.Model, Prompt: d.Prompt, ReasoningEffort: d.ReasoningEffort, MaxLoopCount: d.MaxLoopCount, Skills: d.Skills, Tools: d.Tools, MCPConnections: d.MCPConnections}
		if len(d.Flow) == 1 {
			step.Name = d.Flow[0].Name
			step.Temperature = d.Flow[0].Temperature
		}
		steps = []store.FlowStep{step}
	}
	protocols := map[string]string{}
	for _, m := range models {
		protocols[m.Name] = m.Type
	}
	invokers := map[string]sdk.ModelInvoker{}
	var modelClient sdk.HTTPDoer
	if len(workspace) > 0 {
		modelClient = workspace[0].HTTPDoer
	}
	if modelClient == nil && d.Mode == "workflow" && workflowModelTimeout > 0 {
		modelClient = &http.Client{Timeout: workflowModelTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
	}
	fn := map[string]any{}
	maps.Copy(fn, functions)
	cfg := sdk.AgentConfig{Artifacts: d.Artifacts, Description: d.Description}
	for i, step := range steps {
		if step.Type != "model" {
			if fn[step.Func] == nil {
				return nil, store.Invalid(fmt.Sprintf("第 %d 步的业务函数 %s 尚未接入执行端", i+1, step.Func))
			}
			cfg.Flow = append(cfg.Flow, sdk.NodeConfig{Func: step.Func, Description: step.Name})
			continue
		}
		protocol := protocols[step.Model]
		disableThinking := step.ReasoningEffort == "off" && protocol == "openai" && strings.HasPrefix(strings.ToLower(step.Model), "deepseek-")
		if step.ReasoningEffort != "" && !disableThinking {
			return nil, store.Invalid(fmt.Sprintf("第 %d 步的思考程度尚未接入试跑", i+1))
		}
		if protocol == "" {
			return nil, store.Invalid("模型未登记：" + step.Model)
		}
		if protocol == "anthropic" && step.Temperature != nil && *step.Temperature > 1 {
			return nil, store.Invalid("Claude 协议温度需在 0 至 1 之间")
		}
		if invokers[step.Model] == nil {
			base := d.BaseURL
			if u, err := url.Parse(base); err == nil && protocol == "openai" && (u.Path == "" || u.Path == "/") {
				base = strings.TrimRight(base, "/") + "/v1"
			}
			if protocol == "openai" && !strings.HasSuffix(strings.TrimRight(base, "/"), "/chat/completions") {
				base = strings.TrimRight(base, "/") + "/chat/completions"
			}
			inv, err := sdk.NewProtocolInvoker(sdk.ModelConnection{BaseURL: base, APIKey: key, Protocol: protocol}, modelClient)
			if err != nil {
				return nil, store.Invalid("请核对模型网关、协议及 API Key")
			}
			invokers[step.Model] = inv
		}
		if needsTextBridge(steps, i) {
			const bridge = "hosted_text_to_request"
			if functions[bridge] != nil {
				return nil, store.Invalid("Workflow 函数使用了平台保留的标识：" + bridge)
			}
			fn[bridge] = func(_ *gin.Context, text string) sdk.Request { return request(text) }
			cfg.Flow = append(cfg.Flow, sdk.NodeConfig{Func: bridge, Description: "将上一步答复传给下一步"})
		}
		var nodeSkills []string
		names := map[string]bool{}
		for _, ref := range step.Skills {
			key := bound[ref]
			if key == "" {
				return nil, store.Invalid("节点绑定的 Skill 修订不可用")
			}
			nodeSkills = append(nodeSkills, key)
			names[key] = true
		}
		allowed[len(cfg.Flow)] = names
		nodeTools, unavailable, err := tools.forNode(step)
		if err != nil {
			return nil, store.Invalid(fmt.Sprintf("第 %d 步%s", i+1, err))
		}
		if len(unavailable) > 0 {
			step.Prompt += "\n\n【本次 Run 的工具状态】以下工具不可用：" + strings.Join(unavailable, "、") + "。请使用已有材料，说明尚未取得的证据，不要声称查询过这些数据源。"
		}
		cfg.Flow = append(cfg.Flow, sdk.NodeConfig{
			Description: step.Name, ModelName: step.Model, SystemPrompt: step.Prompt,
			MaxLoopCount: step.MaxLoopCount, Temperature: step.Temperature, Skills: nodeSkills, Tools: nodeTools,
			DisableDeepSeekThinking: disableThinking,
		})
	}
	if len(tools.mcpTools) > 0 && trace != nil {
		trace = mcpTrace{trace}
	}
	opts := sdk.Options{Models: invokers, Config: sdk.Config{Agents: map[string]sdk.AgentConfig{d.Key: cfg}}, TraceWriter: trace}
	if len(workspace) != 0 {
		opts.WorkspaceRoot = workspace[0].WorkspaceRoot
		opts.ArtifactStore = workspace[0].ArtifactStore
	}
	rt, err := sdk.NewIsolated(opts)
	if err != nil {
		return nil, err
	}
	for i, t := range tools.runnable {
		if t.Name() == skillfile.Name {
			tools.runnable[i] = scopedReader{t, allowed}
		}
	}
	if err = rt.Register(fn, tools.runnable, skills); err != nil {
		return nil, err
	}
	return rt, rt.Validate()
}

func needsTextBridge(steps []store.FlowStep, index int) bool {
	return index > 0 && steps[index].Type == "model" && steps[index-1].Type == "model"
}

// WorkflowNodeIndices maps Runtime flow positions back to the authored nodes.
// Positions occupied by an internal text adapter are omitted.
func WorkflowNodeIndices(steps []store.FlowStep) map[int]int {
	indices := make(map[int]int, len(steps))
	index := 0
	for i := range steps {
		if needsTextBridge(steps, i) {
			index++
		}
		indices[index] = i
		index++
	}
	return indices
}

func Input(d store.Definition, raw json.RawMessage) (sdk.Request, error) {
	if len(raw) > 128<<10 {
		return sdk.Request{}, store.Invalid("任务输入超过 128 KiB")
	}
	text, err := inputText(d, raw)
	return request(text), err
}

// The skill file reader is shared across nodes. Check the caller's actual
// runtime position, including any internal text bridges inserted by Build.
type scopedReader struct {
	sdk.Tool
	allowed map[int]map[string]bool
}

func (t scopedReader) Invoke(c *gin.Context, in any) (any, error) {
	scope, ok := sdk.CurrentAgent(c)
	req, valid := in.(skillfile.Request)
	if !ok || !valid || scope.IsSubAgent || !t.allowed[scope.FlowIndex][req.Skill] {
		return nil, store.Forbidden
	}
	return t.Tool.Invoke(c, in)
}
