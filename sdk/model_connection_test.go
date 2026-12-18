package luban

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type doerFunc func(*http.Request) (*http.Response, error)

func (f doerFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestProjectModelInvokerCanUseExistingHostGateway(t *testing.T) {
	hostGateway := &scriptedInvoker{responses: []ModelResponse{{
		Content: []ModelPart{{Type: PartText, Text: "company gateway response"}},
	}}}
	rt, err := New(Options{
		Config: Config{Agents: map[string]AgentConfig{
			"admissions": {
				ProjectKey: "company-admissions",
				Flow: []NodeConfig{{
					ModelName:    "qwen3.7-plus",
					SystemPrompt: "Answer briefly.",
				}},
			},
		}},
		ProjectModels: map[string]map[string]ModelInvoker{
			"company-admissions": {"qwen3.7-plus": hostGateway},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Register(nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := rt.Validate(); err != nil {
		t.Fatal(err)
	}

	result, err := rt.Run(newGinContextForAgentTest(t), "admissions", Request{
		Messages: []Message{{Role: RoleUser, Content: []Part{{Type: PartText, Text: "hello"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result != "company gateway response" {
		t.Fatalf("Run result = %#v", result)
	}
	requests := hostGateway.snapshot()
	if len(requests) != 1 || requests[0].ModelName != "qwen3.7-plus" {
		t.Fatalf("host gateway requests = %+v", requests)
	}
}

func TestServiceModelClientsOverrideConfiguredConnections(t *testing.T) {
	named := &scriptedInvoker{}
	fallback := &scriptedInvoker{}
	rt, err := New(Options{
		Projects: map[string][]ModelConnection{
			"project": {
				{BaseURL: "https://default.example/v1", APIKey: "default-key"},
				{ModelList: []string{"special"}, BaseURL: "https://special.example/v1", APIKey: "special-key"},
			},
		},
		ProjectModels:   map[string]map[string]ModelInvoker{"project": {"special": named}},
		ProjectDefaults: map[string]ModelInvoker{"project": fallback},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		want ModelInvoker
	}{{"special", named}, {"ordinary", fallback}} {
		got, err := rt.modelFor("project", test.name)
		if err != nil || got != test.want {
			t.Fatalf("modelFor(%q) = %T, %v", test.name, got, err)
		}
	}
	if got := rt.projectKeys(); len(got) != 1 || got[0] != "project" {
		t.Fatalf("project keys = %v", got)
	}
}

func TestProjectModelRoutingIsolatesConcurrentCredentials(t *testing.T) {
	var mu sync.Mutex
	seen := make(map[string]int)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		key := r.Header.Get("Authorization")
		mu.Lock()
		seen[r.URL.Path+"|"+body.Model+"|"+key]++
		mu.Unlock()
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":3}}`)
	}))
	defer gateway.Close()
	projects := map[string][]ModelConnection{
		"school":  {{BaseURL: gateway.URL + "/school/chat/completions", APIKey: "school-key"}, {ModelList: []string{"special"}, BaseURL: gateway.URL + "/special/chat/completions", APIKey: "special-key"}},
		"trustee": {{BaseURL: gateway.URL + "/trustee/chat/completions", APIKey: "trustee-key"}},
	}
	rt, err := New(Options{Projects: projects})
	if err != nil {
		t.Fatal(err)
	}
	// Mutating the source after construction must not redirect a request.
	projects["school"][0].APIKey = "changed"
	var workers sync.WaitGroup
	for i := 0; i < 12; i++ {
		for _, target := range []struct{ project, model string }{{"school", "same"}, {"trustee", "same"}, {"school", "special"}} {
			workers.Add(1)
			go func(project, model string) {
				defer workers.Done()
				invoker, err := rt.modelFor(project, model)
				if err != nil {
					t.Error(err)
					return
				}
				ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
				response, err := invoker.Invoke(ctx, ModelRequest{ModelName: model, Messages: []ModelMessage{{Role: ModelRoleUser, Content: []ModelPart{{Type: PartText, Text: "hello"}}}}})
				if err != nil {
					t.Error(err)
					return
				}
				if response.Usage == nil || response.Usage.InputTokens != 11 {
					t.Errorf("usage = %+v", response.Usage)
				}
			}(target.project, target.model)
		}
	}
	workers.Wait()
	for _, key := range []string{"/school/chat/completions|same|Bearer school-key", "/trustee/chat/completions|same|Bearer trustee-key", "/special/chat/completions|special|Bearer special-key"} {
		if seen[key] != 12 {
			t.Errorf("request %s count = %d", key, seen[key])
		}
	}
	if len(seen) != 3 {
		t.Fatalf("unexpected credential routing: %+v", seen)
	}
	if _, err := rt.modelFor("", "same"); err == nil {
		t.Fatal("ambiguous project must fail")
	}
	if _, err := rt.modelFor("missing", "same"); err == nil {
		t.Fatal("unknown project must fail")
	}
}

func TestWorkflowNodesSharingDeepSeekKeepTheirThinkingSettings(t *testing.T) {
	const modelName = "deepseek-v4.1-flash"
	const reply = `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`
	var sent []struct {
		Model    string            `json:"model"`
		Thinking map[string]string `json:"thinking"`
	}
	doer := doerFunc(func(r *http.Request) (*http.Response, error) {
		var request struct {
			Model    string            `json:"model"`
			Thinking map[string]string `json:"thinking"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			return nil, err
		}
		sent = append(sent, request)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	input := func(text string) Request {
		return Request{Messages: []Message{{Role: RoleUser, Content: []Part{{Type: PartText, Text: text}}}}}
	}
	rt, err := NewIsolated(Options{
		Config: Config{Agents: map[string]AgentConfig{"workflow": {Flow: []NodeConfig{
			{ModelName: modelName, SystemPrompt: "First node", DisableDeepSeekThinking: true},
			{Func: "bridge"},
			{ModelName: modelName, SystemPrompt: "Second node"},
		}}}},
		Projects: map[string][]ModelConnection{"default": {{BaseURL: "https://example.test/v1", APIKey: "test-key"}}},
		HTTPDoer: doer,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Register(map[string]any{"bridge": func(_ *gin.Context, text string) Request { return input(text) }}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Run(newGinContextForAgentTest(t), "workflow", input("test")); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || sent[0].Model != modelName || sent[1].Model != modelName ||
		sent[0].Thinking["type"] != "disabled" || sent[1].Thinking != nil {
		t.Fatalf("unexpected model requests: %+v", sent)
	}
}

func TestAnthropicRoundTripPreservesToolsSystemAndUsage(t *testing.T) {
	var got map[string]any
	doer := doerFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "secret" || r.Header.Get("anthropic-version") == "" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		if _, ok := GinContext(r.Context()); !ok {
			t.Error("HTTPDoer lost Gin context")
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"type":"message","content":[{"type":"text","text":"thinking"},{"type":"tool_use","id":"a","name":"query","input":{"id":1}},{"type":"tool_use","id":"b","name":"query","input":{"id":2}}],"stop_reason":"tool_use","usage":{"input_tokens":10,"cache_read_input_tokens":20,"cache_creation_input_tokens":30,"output_tokens":4}}`))}, nil
	})
	rt, err := New(Options{Projects: map[string][]ModelConnection{"project": {{BaseURL: "https://example.test/v1", APIKey: "secret", Protocol: "anthropic"}}}, HTTPDoer: doer})
	if err != nil {
		t.Fatal(err)
	}
	invoker, _ := rt.modelFor("", "claude")
	response, err := invoker.Invoke(newGinContextForAgentTest(t), ModelRequest{
		ModelName: "claude", Tools: []ToolDefinition{{Name: "query", Parameters: json.RawMessage(`{"type":"object"}`)}},
		Messages: []ModelMessage{
			{Role: ModelRoleSystem, Content: []ModelPart{{Type: PartText, Text: "system"}}},
			{Role: ModelRoleUser, Content: []ModelPart{{Type: PartImage, URL: "https://example.test/a.png"}}},
			{Role: ModelRoleAssistant, ToolCalls: []ToolCall{{ID: "one", Name: "query", Arguments: `{}`}, {ID: "two", Name: "query", Arguments: `{}`}}},
			{Role: ModelRoleTool, ToolCallID: "one", Content: []ModelPart{{Type: PartText, Text: "first"}}},
			{Role: ModelRoleTool, ToolCallID: "two", Content: []ModelPart{{Type: PartText, Text: "second"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.ToolCalls) != 2 || response.ToolCalls[1].ID != "b" || response.Usage == nil || response.Usage.InputTokens != 60 ||
		response.Usage.CachedInputTokens == nil || *response.Usage.CachedInputTokens != 20 {
		t.Fatalf("response = %+v", response)
	}
	if got["max_tokens"] != float64(4096) || len(got["system"].([]any)) != 1 {
		t.Fatalf("payload = %+v", got)
	}
	messages := got["messages"].([]any)
	if len(messages) != 3 || len(messages[2].(map[string]any)["content"].([]any)) != 2 {
		t.Fatalf("tool results were not merged: %+v", messages)
	}
}

func TestOpenAIWirePreservesMediaAndParallelToolCalls(t *testing.T) {
	doer := doerFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("request path = %q", r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["model"] != "real-model" || body["tool_choice"] != "auto" || len(body["tools"].([]any)) != 1 {
			t.Fatalf("payload = %+v", body)
		}
		messages := body["messages"].([]any)
		parts := messages[0].(map[string]any)["content"].([]any)
		if len(parts) != 3 || parts[1].(map[string]any)["type"] != "image_url" || parts[2].(map[string]any)["type"] != "video_url" {
			t.Fatalf("media = %+v", parts)
		}
		if messages[2].(map[string]any)["tool_call_id"] != "old" {
			t.Fatalf("tool linkage = %+v", messages)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":null,"tool_calls":[{"id":"one","type":"function","function":{"name":"query","arguments":"{}"}},{"id":"two","type":"function","function":{"name":"query","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`))}, nil
	})
	rt, err := New(Options{Projects: map[string][]ModelConnection{"project": {{BaseURL: "https://example.test/v1/chat/completions", APIKey: "secret"}}}, HTTPDoer: doer})
	if err != nil {
		t.Fatal(err)
	}
	invoker, _ := rt.modelFor("", "real-model")
	response, err := invoker.Invoke(newGinContextForAgentTest(t), ModelRequest{ModelName: "real-model", Tools: []ToolDefinition{{Name: "query"}}, Messages: []ModelMessage{
		{Role: ModelRoleUser, Content: []ModelPart{{Type: PartText, Text: "hello"}, {Type: PartImage, URL: "https://a.test/image"}, {Type: PartVideo, URL: "https://a.test/video"}}},
		{Role: ModelRoleAssistant, ToolCalls: []ToolCall{{ID: "old", Name: "query", Arguments: `{}`}}},
		{Role: ModelRoleTool, ToolCallID: "old", Content: []ModelPart{{Type: PartText, Text: "result"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.ToolCalls) != 2 || response.Usage != nil {
		t.Fatalf("response = %+v", response)
	}
}

func TestOpenAIWirePreservesCacheUsage(t *testing.T) {
	cases := []struct {
		name, usage string
		cached      *int
	}{
		{"standard zero", `,"prompt_tokens_details":{"cached_tokens":0}`, intPointer(0)},
		{"deepseek hits", `,"prompt_cache_hit_tokens":12`, intPointer(12)},
		{"unknown", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doer := doerFunc(func(*http.Request) (*http.Response, error) {
				raw := `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":20,"completion_tokens":3` + tc.usage + `}}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
			})
			invoker, err := NewProtocolInvoker(ModelConnection{BaseURL: "https://example.test/v1", APIKey: "demo"}, doer)
			if err != nil {
				t.Fatal(err)
			}
			result, err := invoker.Invoke(newGinContextForAgentTest(t), ModelRequest{ModelName: "test"})
			if err != nil {
				t.Fatal(err)
			}
			u := result.Usage
			if u == nil || u.InputTokens != 20 || u.OutputTokens != 3 ||
				!reflect.DeepEqual(u.CachedInputTokens, tc.cached) {
				t.Fatalf("unexpected usage: %+v", u)
			}
		})
	}
}

func TestOpenAIWireToolChoice(t *testing.T) {
	for _, tc := range []struct {
		choice ToolChoice
		want   string
	}{{ToolChoiceRequired, "required"}, {ToolChoiceAllowed, "auto"}, {"", "auto"}} {
		t.Run(tc.want+"-"+string(tc.choice), func(t *testing.T) {
			doer := doerFunc(func(r *http.Request) (*http.Response, error) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body["tool_choice"] != tc.want {
					t.Fatalf("tool_choice=%v want=%s", body["tool_choice"], tc.want)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`))}, nil
			})
			rt, err := New(Options{Projects: map[string][]ModelConnection{"project": {{BaseURL: "https://example.test/v1/chat/completions", APIKey: "secret"}}}, HTTPDoer: doer})
			if err != nil {
				t.Fatal(err)
			}
			invoker, err := rt.modelFor("", "real-model")
			if err != nil {
				t.Fatal(err)
			}
			_, err = invoker.Invoke(newGinContextForAgentTest(t), ModelRequest{
				ModelName: "real-model", Tools: []ToolDefinition{{Name: runtimeOutputToolName}}, ToolChoice: tc.choice,
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOpenAIRequiredRejectedDoesNotRetryAsAuto(t *testing.T) {
	var calls int
	doer := doerFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["tool_choice"] != "required" {
			t.Fatalf("unexpected fallback: %v", body["tool_choice"])
		}
		return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(`{"error":"unsupported"}`))}, nil
	})
	rt, err := New(Options{Projects: map[string][]ModelConnection{"project": {{BaseURL: "https://example.test/v1/chat/completions", APIKey: "secret"}}}, HTTPDoer: doer})
	if err != nil {
		t.Fatal(err)
	}
	invoker, err := rt.modelFor("", "real-model")
	if err != nil {
		t.Fatal(err)
	}
	_, err = invoker.Invoke(newGinContextForAgentTest(t), ModelRequest{
		ModelName: "real-model", Tools: []ToolDefinition{{Name: runtimeOutputToolName}}, ToolChoice: ToolChoiceRequired,
	})
	if err == nil || !strings.Contains(err.Error(), "tool_choice=required") ||
		!strings.Contains(err.Error(), "HTTP status 400") || calls != 1 {
		t.Fatalf("error=%v calls=%d", err, calls)
	}
}

func TestAnthropicWireRequiredToolChoice(t *testing.T) {
	doer := doerFunc(func(r *http.Request) (*http.Response, error) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		choice, ok := body["tool_choice"].(map[string]any)
		if !ok || choice["type"] != "any" {
			t.Fatalf("tool_choice=%v", body["tool_choice"])
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"type":"message","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`))}, nil
	})
	rt, err := New(Options{Projects: map[string][]ModelConnection{"project": {{BaseURL: "https://example.test", APIKey: "secret", Protocol: "anthropic"}}}, HTTPDoer: doer})
	if err != nil {
		t.Fatal(err)
	}
	invoker, err := rt.modelFor("", "real-model")
	if err != nil {
		t.Fatal(err)
	}
	_, err = invoker.Invoke(newGinContextForAgentTest(t), ModelRequest{
		ModelName: "real-model", Tools: []ToolDefinition{{Name: runtimeOutputToolName}}, ToolChoice: ToolChoiceRequired,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestModelFailuresAreRedactedAndPreserveErrorChain(t *testing.T) {
	cause := errors.New("authorization: secret-key")
	rt, err := New(Options{Projects: map[string][]ModelConnection{"p": {{BaseURL: "https://example.test", APIKey: "secret-key"}}}, HTTPDoer: doerFunc(func(*http.Request) (*http.Response, error) { return nil, cause })})
	if err != nil {
		t.Fatal(err)
	}
	invoker, _ := rt.modelFor("p", "m")
	_, err = invoker.Invoke(newGinContextForAgentTest(t), ModelRequest{ModelName: "m"})
	if err == nil || strings.Contains(err.Error(), "secret-key") || !errors.Is(err, cause) {
		t.Fatalf("error = %v", err)
	}
	for _, protocol := range []string{"openai", "anthropic"} {
		model := &protocolModel{connection: ModelConnection{Protocol: protocol}}
		_, err := model.Invoke(newGinContextForAgentTest(t), ModelRequest{Messages: []ModelMessage{{Role: ModelRoleUser, Content: []ModelPart{{Type: PartAudio, URL: "https://a.test/a.wav"}}}}})
		if err == nil || !strings.Contains(err.Error(), "unsupported") {
			t.Fatalf("%s audio error = %v", protocol, err)
		}
	}
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	ctx := newGinContextForAgentTest(t)
	ctx.Request = ctx.Request.WithContext(parent)
	_, err = invoker.Invoke(ctx, ModelRequest{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
}

func TestDBScopeSharesInjectedConnectionAndExpires(t *testing.T) {
	db := &gorm.DB{}
	var retained *gin.Context
	rt, err := New(Options{Config: Config{Agents: map[string]AgentConfig{"a": {Flow: []NodeConfig{{Func: "read"}}}}}, Databases: map[string]*gorm.DB{"school": db}})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Register(map[string]any{"read": func(ctx *gin.Context) error {
		retained = ctx.Copy()
		got, err := DB(ctx, "school")
		if got != db {
			return errors.New("wrong connection")
		}
		return err
	}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Run(newGinContextForAgentTest(t), "a", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := DB(retained, "school"); err == nil {
		t.Fatal("retained context exposed DB after Run")
	}
}
