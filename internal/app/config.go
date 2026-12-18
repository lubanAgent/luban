package app

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/lubanAgent/luban/internal/app/skill"
	"github.com/lubanAgent/luban/internal/logging"
	"gopkg.in/yaml.v2"
)

type config struct {
	HTTP struct {
		Address  string        `yaml:"address"`
		BasePath string        `yaml:"base_path"`
		Local    bool          `yaml:"local_workbench"`
		Shutdown time.Duration `yaml:"shutdown_timeout"`
	} `yaml:"http"`
	Log struct {
		Level string `yaml:"level"`
	} `yaml:"log"`
	MySQL *mysqlConfig `yaml:"mysql"`
	COS   *struct {
		Bucket  string `yaml:"bucket"`
		Region  string `yaml:"region"`
		IDFile  string `yaml:"secret_id_file"`
		KeyFile string `yaml:"secret_key_file"`
		IDEnv   string `yaml:"secret_id_env"`
		KeyEnv  string `yaml:"secret_key_env"`
	} `yaml:"cos"`
	Workspace       string        `yaml:"workspace_root"`
	KeyFile         string        `yaml:"model_master_key_file"`
	Models          []string      `yaml:"models"`
	GatewayHosts    []string      `yaml:"model_gateway_hosts"`
	MCPHosts        []string      `yaml:"mcp_allowed_hosts"`
	WorkflowTimeout time.Duration `yaml:"workflow_model_timeout"`
}

func (a *App) path(name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(a.dir, name)
}
func (a *App) secret(file, env string) (string, error) {
	if file != "" && env != "" {
		return "", errors.New("choose only one secret source")
	}
	if file != "" {
		b, err := os.ReadFile(a.path(file))
		if err != nil || len(strings.TrimSpace(string(b))) == 0 {
			return "", errors.New("secret file missing or empty")
		}
		return strings.TrimSpace(string(b)), nil
	}
	if env != "" && os.Getenv(env) == "" {
		return "", errors.New("secret environment variable missing")
	}
	return os.Getenv(env), nil
}

func (a *App) load(filename string) error {
	abs, err := filepath.Abs(filename)
	if err != nil {
		return err
	}
	a.dir = filepath.Dir(abs)
	raw, err := os.ReadFile(abs)
	if err != nil {
		return fmt.Errorf("read platform configuration: %w", err)
	}
	cfg := &a.cfg
	cfg.Workspace = "workspaces"
	cfg.HTTP.Address = "127.0.0.1:8080"
	cfg.HTTP.Shutdown = 30 * time.Second
	if err = yaml.UnmarshalStrict(raw, cfg); err != nil {
		return errors.New("invalid platform YAML; check field names and types against conf/platform.example.yaml")
	}
	if cfg.HTTP.Shutdown <= 0 || cfg.WorkflowTimeout < 0 || cfg.WorkflowTimeout > 5*time.Minute {
		return errors.New("invalid shutdown or workflow timeout")
	}
	cfg.HTTP.BasePath = strings.TrimSuffix(cfg.HTTP.BasePath, "/")
	if !regexp.MustCompile("^(?:/[a-zA-Z0-9_-]+)*$").MatchString(cfg.HTTP.BasePath) {
		return errors.New("invalid http.base_path")
	}
	if cfg.HTTP.Local {
		addr, e := netip.ParseAddrPort(cfg.HTTP.Address)
		if e != nil || !addr.Addr().IsLoopback() {
			return errors.New("local_workbench requires a loopback address")
		}
	}
	if a.opts.log == nil && cfg.Log.Level != "" {
		var level slog.Level
		if err := level.UnmarshalText([]byte(cfg.Log.Level)); err != nil {
			return errors.New("invalid log.level")
		}
		logging.Level.Set(level)
	}
	if cfg.Workspace != "" {
		cfg.Workspace = a.path(cfg.Workspace)
	}
	if cfg.KeyFile != "" {
		text, err := a.secret(cfg.KeyFile, "")
		if err != nil {
			return fmt.Errorf("model master key: %w", err)
		}
		key, err := base64.StdEncoding.Strict().DecodeString(text)
		if err != nil || len(key) != 32 {
			return errors.New("model master key must be a base64 encoded 32-byte key")
		}
		a.masterKey = key
	}
	return nil
}

func (a *App) objects() (skill.Objects, func(), error) {
	release := func() {}
	c := a.cfg.COS
	if c == nil && a.opts.files == nil {
		return nil, release, nil
	}
	if c == nil || strings.TrimSpace(c.Bucket) == "" {
		return nil, nil, errors.New("cos.bucket required for object storage")
	}
	store := a.opts.files
	if store == nil {
		id, err := a.secret(c.IDFile, c.IDEnv)
		if err != nil {
			return nil, nil, fmt.Errorf("cos ID: %w", err)
		}
		key, err := a.secret(c.KeyFile, c.KeyEnv)
		if err != nil {
			return nil, nil, fmt.Errorf("cos key: %w", err)
		}
		client, err := skill.NewCOS(c.Bucket, c.Region, id, key)
		if err != nil {
			return nil, nil, err
		}
		store, release = client, client.Close
	}
	return skill.NewArchive(c.Bucket, store), release, nil
}
