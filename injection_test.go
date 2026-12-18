package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	luban "github.com/lubanAgent/luban/sdk"
	"github.com/lubanAgent/luban/server"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Injection tests own their connection config and must not load deployment
// credentials.
func injectionAssets(t *testing.T) fs.FS {
	t.Helper()
	files := fstest.MapFS{
		"conf/luban.yaml": {Data: []byte("llm:\n  demo:\n    - baseUrl: https://fake.test/v1\n      apiKey: test-key\n")},
	}
	source := os.DirFS(".")
	err := fs.WalkDir(source, "agents", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || (!strings.HasSuffix(name, "/agent.json") && !strings.HasSuffix(name, "/SKILL.md")) {
			return nil
		}
		data, err := fs.ReadFile(source, name)
		if err != nil {
			return err
		}
		files[name] = &fstest.MapFile{Data: data}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// 注入测试使用固定模型名，避免开发者修改 summary 示例后误走其他调用器。
	// 真实 Agent 配置的加载和执行由 main_test.go 的根二进制测试覆盖。
	files["agents/summary/agent.json"] = &fstest.MapFile{
		Data: []byte(`{"flow":[{"modelName":"deepseek-chat","systemPrompt":"test summary"}]}`),
	}
	return files
}

type modelHTTP struct {
	requests int
}

type injectedModel struct{ calls int }

type failingModel struct{}

func (*failingModel) Name() string { return "host-gateway" }
func (*failingModel) Invoke(*gin.Context, luban.ModelRequest) (luban.ModelResponse, error) {
	return luban.ModelResponse{}, errors.New("host gateway failed")
}

type loggerRecorder struct{ errors int }

func (*loggerRecorder) Debugf(*gin.Context, string, ...any) {}
func (*loggerRecorder) Infof(*gin.Context, string, ...any)  {}
func (*loggerRecorder) Warnf(*gin.Context, string, ...any)  {}
func (logger *loggerRecorder) Errorf(*gin.Context, string, ...any) {
	logger.errors++
}

func (*injectedModel) Name() string { return "host-gateway" }
func (model *injectedModel) Invoke(_ *gin.Context, request luban.ModelRequest) (luban.ModelResponse, error) {
	model.calls++
	if request.ModelName != "deepseek-chat" {
		return luban.ModelResponse{}, io.ErrUnexpectedEOF
	}
	return luban.ModelResponse{Content: []luban.ModelPart{{Type: luban.PartText, Text: "host gateway response"}}}, nil
}

func (client *modelHTTP) Do(request *http.Request) (*http.Response, error) {
	client.requests++
	var input struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
		return nil, err
	}
	text := "summary"
	if len(input.Messages) > 0 {
		text = "summary: " + input.Messages[len(input.Messages)-1].Content
	}
	body, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{
			"message":       map[string]any{"content": text},
			"finish_reason": "stop",
		}},
	})
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewReader(body)),
	}, nil
}

func TestHostModelInvokerOverridesLubanHTTPForItsProject(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("LUBAN_API_KEY", "test-key")
	invoker := &injectedModel{}
	httpClient := &modelHTTP{}
	app, err := server.New(server.Options{Assets: injectionAssets(t),
		HTTPDoer: httpClient,
		ProjectModels: map[string]map[string]luban.ModelInvoker{
			"demo": {"deepseek-chat": invoker},
		},
		Stdout: io.Discard,
		Stderr: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	engine := gin.New()
	if err := app.RegisterHTTP(engine); err != nil {
		t.Fatal(err)
	}

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/luban/ai/agent/summary", strings.NewReader(`{"userPrompt":"hello"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "host gateway response") {
		t.Fatalf("host model response %d: %s", response.Code, response.Body.String())
	}
	if invoker.calls != 1 || httpClient.requests != 0 {
		t.Fatalf("custom calls=%d built-in HTTP calls=%d", invoker.calls, httpClient.requests)
	}
}

func TestHostLoggerAndRendererAreUsed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("LUBAN_API_KEY", "test-key")
	logger := &loggerRecorder{}
	renderCalls := 0
	app, err := server.New(server.Options{Assets: injectionAssets(t),
		Logger: logger,
		ProjectModels: map[string]map[string]luban.ModelInvoker{
			"demo": {"deepseek-chat": &failingModel{}},
		},
		Renderer: func(ctx *gin.Context, _ any, err error) {
			renderCalls++
			if err == nil {
				t.Error("Renderer received nil error")
			}
			ctx.JSON(http.StatusBadGateway, gin.H{"hostError": true})
		},
		Stdout: io.Discard,
		Stderr: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	engine := gin.New()
	if err := app.RegisterHTTP(engine); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/luban/ai/agent/summary", strings.NewReader(`{"userPrompt":"hello"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(response, request)
	if response.Code != http.StatusBadGateway || renderCalls != 1 || logger.errors != 1 {
		t.Fatalf("status=%d renderer=%d loggerErrors=%d body=%s", response.Code, renderCalls, logger.errors, response.Body.String())
	}
}

func TestGenericDependenciesAreInjectedAndOwnedByHost(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("LUBAN_API_KEY", "test-key")

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	modelClient := &modelHTTP{}
	app, err := server.New(server.Options{Assets: injectionAssets(t),
		HTTPDoer: modelClient,
		Databases: map[string]*gorm.DB{
			"catalog": db,
		},
		ExcludeHTTPAgents: []string{"chat"},
		Stdout:            io.Discard,
		Stderr:            io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	if err := app.RegisterHTTP(engine); err != nil {
		t.Fatal(err)
	}

	routes := make(map[string]bool)
	for _, route := range engine.Routes() {
		routes[route.Method+" "+route.Path] = true
	}
	if routes["POST /luban/ai/agent/chat"] || !routes["POST /luban/ai/agent/summary"] {
		t.Fatalf("unexpected Agent routes: %v", routes)
	}
	if selected, ok := app.Database("catalog"); !ok || selected != db {
		t.Fatal("injected database not available")
	}

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/luban/ai/agent/summary", strings.NewReader(`{"userPrompt":"部署和联调"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "summary: 部署和联调") {
		t.Fatalf("summary response %d: %s", response.Code, response.Body.String())
	}
	if modelClient.requests != 1 {
		t.Fatalf("model HTTP requests = %d, want 1", modelClient.requests)
	}

	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("injected database was closed by Luban: %v", err)
	}
	_ = sqlDB.Close()
}

// A host may share the server shutdown sequence without giving up ownership
// of its database pool. Running callbacks twice must not close a worker twice.
func TestHostAndAppShareShutdown(t *testing.T) {
	var shutdown func()
	app, err := server.New(server.Options{Assets: injectionAssets(t), RegisterShutdown: func(name string, stop func()) {
		if name != "example" {
			t.Errorf("unexpected component %q", name)
		}
		shutdown = stop
	}})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	app.OnShutdown("example", func() { count++ })
	if shutdown == nil {
		t.Fatal("shutdown callback missing")
	}
	shutdown()
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("cleanup called %d times", count)
	}
}
