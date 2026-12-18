package app

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	driver "github.com/go-sql-driver/mysql"
	"github.com/lubanAgent/luban/agents"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/internal/app/run"
	"github.com/lubanAgent/luban/internal/app/web"
	sdk "github.com/lubanAgent/luban/sdk"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type objects struct {
	key  string
	data []byte
}

func (o *objects) Upload(_ context.Context, key string, b []byte) error {
	o.key, o.data = key, b
	return nil
}
func (o *objects) Read(context.Context, string) ([]byte, error) { return o.data, nil }
func (o *objects) GetURL(context.Context, string, time.Duration) (string, error) {
	return "https://example.org/object", nil
}
func (o *objects) Delete(context.Context, string) error { return nil }

func configFile(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	name := filepath.Join(dir, "test.yaml")
	if err := os.WriteFile(name, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUBAN_CONFIG", name)
}
func TestInvalidOptions(t *testing.T) {
	var nilStore *objects
	var nilClient *http.Client
	for _, opt := range []Option{nil, WithCOS(nilStore), WithModelHTTPClient(nilClient), WithLogger(nil), WithDB(nil)} {
		if _, err := collect([]Option{opt}); err == nil {
			t.Fatal("accepted nil")
		}
	}
	for _, opt := range []Option{WithCOS(&objects{}), WithModelHTTPClient(http.DefaultClient), WithLogger(slog.Default().LogAttrs), WithDB(&gorm.DB{})} {
		if _, err := collect([]Option{opt}); err != nil {
			t.Fatal(err)
		}
		if _, err := collect([]Option{opt, opt}); err == nil {
			t.Fatal("accepted duplicate")
		}
	}
	for _, cfg := range []string{"unknown: true", "http: {base_path: /../etc}", "http: {address: '0.0.0.0:8080', local_workbench: true}"} {
		configFile(t, cfg)
		if _, err := New(); err == nil {
			t.Fatal("invalid config accepted")
		}
	}
}
func TestCOSOverride(t *testing.T) {
	configFile(t, "cos: {bucket: private, secret_key_file: does-not-exist}")
	fake := new(objects)
	a, err := New(WithCOS(fake))
	if err != nil {
		t.Fatal(err)
	}
	s, release, err := a.objects()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx := context.Background()
	b, k, _, digest, err := s.Put(ctx, []byte("sample"))
	if err != nil || b != "private" || !strings.HasPrefix(k, "luban/skills/") || k != fake.key || len(digest) != 32 {
		t.Fatalf("upload %v", err)
	}
	if _, err := s.Download(ctx, "other", k); err == nil {
		t.Fatal("cross-bucket access")
	}
	if _, err := s.Download(ctx, b, "luban/skills/../secret"); err == nil {
		t.Fatal("unsafe key")
	}
	if _, err := s.Download(ctx, b, k); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(ctx, b, k); err != nil {
		t.Fatal(err)
	}
	fake.data = make([]byte, (1<<20)+1)
	if _, err := s.Read(ctx, b, k); err == nil {
		t.Fatal("oversized read")
	}
}
func TestExistingRuntimeAndWebUseLatestLogger(t *testing.T) {
	configFile(t, "http: {base_path: /lab}")
	var mu sync.Mutex
	var events []string
	logger := func(_ context.Context, _ slog.Level, name string, attrs ...slog.Attr) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, fmt.Sprint(name, attrs))
	}
	a, err := New(WithLogger(func(context.Context, slog.Level, string, ...slog.Attr) {}))
	if err != nil {
		t.Fatal(err)
	}
	h := a.handler(&web.Platform{})
	derived := slog.Default().With("source", "derived")
	funcs, _ := agents.Workbench()
	d := store.Definition{Key: "example", Mode: "workflow", Flow: []store.FlowStep{{Type: "function", Name: "normalize", Func: "normalize_text"}}}
	rt, err := run.Build(d, nil, "", nil, nil, run.TrialToolSet{}, funcs, 0, sdk.Options{WorkspaceRoot: filepath.Join(a.dir, "work")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(WithLogger(logger)); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/lab/ready?token=privateValue", nil))
	if w.Code != 200 || w.Header().Get("X-Request-ID") == "" {
		t.Fatal(w.Code)
	}
	input, err := run.Input(store.Definition{InputSchema: []byte(`{"type":"string"}`)}, []byte(`"privateValue   example"`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := rt.Run(&gin.Context{}, d.Key, input)
	if err != nil || got != "privateValue example" {
		t.Fatalf("function %v %v", got, err)
	}
	log.Print("standard-event")
	derived.Info("derived-event")
	mu.Lock()
	defer mu.Unlock()
	out := strings.Join(events, " ")
	for _, word := range []string{"standard-event", "derived-event", "http.access", "request_id", "run.started", "run.finished"} {
		if !strings.Contains(out, word) {
			t.Fatal("missing " + word)
		}
	}
	if strings.Contains(out, "privateValue") {
		t.Fatal("log contains request data")
	}
}

type modelClient struct{ calls int }

func (m *modelClient) Do(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	m.calls++
	if r.URL.String() != "https://example.org/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer example" {
		return nil, fmt.Errorf("incorrect model request")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`))}, nil
}

func TestModelOnlyOverride(t *testing.T) {
	configFile(t, "{}")
	client := &modelClient{}
	a, err := New(WithModelHTTPClient(client))
	if err != nil {
		t.Fatal(err)
	}
	if s, _, err := a.objects(); s != nil || err != nil {
		t.Fatal("unexpected storage")
	}
	for _, mode := range []string{"loop", "workflow"} {
		d := store.Definition{Key: "sample", Name: "sample", Mode: mode, Model: "ignored-legacy-model", Prompt: "ignored", BaseURL: "https://example.org/v1", Flow: []store.FlowStep{{Name: "first", Type: "model", Model: "fixture", Prompt: "hello"}}}
		rt, err := run.Build(d, []store.Model{{Name: "fixture", Type: "openai"}}, "example", nil, nil, run.TrialToolSet{}, nil, time.Minute, sdk.Options{HTTPDoer: a.opts.model, WorkspaceRoot: filepath.Join(a.dir, "work")})
		if err != nil {
			t.Fatal(err)
		}
		got, err := rt.Run(&gin.Context{}, d.Key, sdk.Request{Messages: []sdk.Message{{Role: sdk.RoleUser, Content: []sdk.Part{{Type: sdk.PartText, Text: "hello"}}}}})
		if err != nil || got != "done" {
			t.Fatalf("%s %v %v", mode, got, err)
		}
	}
	if client.calls != 2 {
		t.Fatal("expected two model requests")
	}
}

func TestAllHookCombinationsMySQL(t *testing.T) {
	dsn := os.Getenv("LUBAN_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("requires isolated migrated MySQL")
	}
	ds, err := driver.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	root, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := root.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx := root.Begin()
	if _, err := platformSession(tx); err == nil {
		t.Error("transaction accepted")
	}
	tx.Rollback()
	if _, err := platformSession(root.Where("id=1")); err == nil {
		t.Error("scoped query accepted")
	}
	t.Setenv("TEST_MYSQL_PASS", ds.Passwd)
	t.Setenv("TEST_COS_SECRET", "dummy")
	gin.SetMode(gin.ReleaseMode)
	for mask := 0; mask < 16; mask++ {
		t.Run(fmt.Sprintf("%04b", mask), func(t *testing.T) {
			var opts []Option
			var cfg string
			if mask&1 != 0 {
				opts = append(opts, WithDB(root))
			} else {
				cfg = fmt.Sprintf("mysql: {address: %q, database: %q, user: %q", ds.Addr, ds.DBName, ds.User)
				if ds.Passwd != "" {
					cfg += ", password_env: TEST_MYSQL_PASS"
				}
				cfg += "}\n"
			}
			if mask&2 != 0 {
				opts = append(opts, WithCOS(new(objects)))
				cfg += "cos: {bucket: private}\n"
			} else {
				cfg += "cos: {bucket: example-1234, region: ap-beijing, secret_id_env: TEST_COS_SECRET, secret_key_env: TEST_COS_SECRET}\n"
			}
			client := &modelClient{}
			if mask&4 != 0 {
				opts = append(opts, WithModelHTTPClient(client))
			}
			if mask&8 != 0 {
				opts = append(opts, WithLogger(func(context.Context, slog.Level, string, ...slog.Attr) {}))
			}
			configFile(t, cfg)
			a, err := New(opts...)
			if err != nil {
				t.Fatal(err)
			}
			p, release, err := a.open(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			actual, _ := p.DB.DB()
			if (actual == pool) != (mask&1 != 0) || root.TranslateError || !p.DB.TranslateError || p.Objects == nil || (p.ModelHTTP == client) != (mask&4 != 0) || p.WorkflowFunctions["normalize_text"] == nil || p.WorkflowTools["count_text"] == nil {
				t.Fatal("incorrect selection or root modified")
			}
			w := httptest.NewRecorder()
			a.handler(p).ServeHTTP(w, httptest.NewRequest("GET", "/api/hosted/v1/me", nil))
			if w.Code != 401 {
				t.Fatalf("anonymous request: %d", w.Code)
			}
		})
		if err := pool.Ping(); err != nil {
			t.Fatal(err)
		}
	}
}
