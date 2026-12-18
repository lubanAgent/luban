package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/lubanAgent/luban/agents"
	"github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/internal/app/web"
	"github.com/lubanAgent/luban/internal/logging"
	migration "github.com/lubanAgent/luban/sql/hosted"
	trace "github.com/lubanAgent/luban/sql/trace"
)

type App struct {
	opts      options
	cfg       config
	dir       string
	masterKey []byte
}

// New validates options before touching process logging. Resources are opened
// only by Run or Migrate and released by the operation that opened them.
func New(opts ...Option) (*App, error) {
	o, err := collect(opts)
	if err != nil {
		return nil, err
	}
	filename := os.Getenv("LUBAN_CONFIG")
	if filename == "" {
		filename = "conf/platform.local.yaml"
	}
	a := &App{opts: o}
	if err = a.load(filename); err != nil {
		return nil, err
	}
	if o.log != nil {
		logging.Install(o.log)
	}
	return a, nil
}

// Migrate is an explicit deployment step. Normal service startup needs no DDL.
func (a *App) Migrate() error {
	db, release, err := a.database(context.Background())
	if err != nil {
		return err
	}
	defer release()
	for _, name := range a.cfg.Models {
		if _, err := mysql.NormalizeModelName(name); err != nil {
			return errors.New("invalid initial model name")
		}
	}
	if err := migration.Migrate(db, a.cfg.Models...); err != nil {
		return fmt.Errorf("management schema: %w", err)
	}
	if err := trace.Install(db); err != nil {
		return fmt.Errorf("trace schema: %w", err)
	}
	if err := mysql.Bootstrap(db, a.path("luban-admin.token"), os.Getenv("LUBAN_BOOTSTRAP_TOKEN")); err != nil {
		return err
	}
	if err := mysql.SeedTools(db); err != nil {
		return err
	}
	logging.Emit(context.Background(), slog.LevelInfo, "platform.migrated")
	return nil
}

func (a *App) open(ctx context.Context) (*web.Platform, func(), error) {
	objects, releaseFiles, err := a.objects()
	if err != nil {
		return nil, nil, err
	}
	db, releaseDB, err := a.database(ctx)
	if err != nil {
		releaseFiles()
		return nil, nil, err
	}
	closeAll := func() { releaseDB(); releaseFiles() }
	var version int
	if err := db.WithContext(ctx).Raw("SELECT MAX(version_no) FROM tblLubanSchemaMigration").Scan(&version).Error; err != nil || version != 15 || !trace.Ready(db.WithContext(ctx)) {
		closeAll()
		return nil, nil, errors.New("platform schema missing or incompatible; check platform migrate")
	}
	p := &web.Platform{DB: db, Objects: objects, ModelHTTP: a.opts.model, WorkspaceRoot: a.cfg.Workspace,
		ModelKeyPath: a.path("luban-model.masterkey"), ModelMasterKey: a.masterKey,
		GatewayHosts: a.cfg.GatewayHosts, MCPHosts: a.cfg.MCPHosts, WorkflowModelTimeout: a.cfg.WorkflowTimeout}
	p.WorkflowFunctions, p.WorkflowTools = agents.Workbench()
	if a.cfg.HTTP.Local {
		token, err := a.secret("", "LUBAN_BOOTSTRAP_TOKEN")
		if err != nil {
			token, err = a.secret("luban-admin.token", "")
		}
		member, e := mysql.Authenticate(db.WithContext(ctx), token)
		if err != nil || e != nil || !member.Admin() {
			closeAll()
			return nil, nil, errors.New("local workbench needs its bootstrap admin credential")
		}
		p.LocalToken = token
	}
	return p, closeAll, nil
}

func (a *App) Run() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return a.serve(ctx)
}

func (a *App) handler(p *web.Platform) http.Handler {
	h := web.New(p)
	if prefix := a.cfg.HTTP.BasePath; prefix != "" {
		mux := http.NewServeMux()
		mux.Handle(prefix+"/", http.StripPrefix(prefix, h))
		return mux
	}
	return h
}

type serverErrors struct{}

func (serverErrors) Write(b []byte) (int, error) {
	logging.Error("http.server_error")
	return len(b), nil
}

func (a *App) serve(ctx context.Context) error {
	p, release, err := a.open(ctx)
	if err != nil {
		return err
	}
	defer release()
	listener, err := net.Listen("tcp", a.cfg.HTTP.Address)
	if err != nil {
		return err
	}
	defer listener.Close()
	worker, stop := context.WithCancel(ctx)
	join := p.StartTaskWorker(worker)
	defer join()
	defer stop()

	handler := a.handler(p)
	// Refuse new work before waiting, even when a shutdown timeout forces
	// connections closed while their handlers still hold database references.
	var gate sync.Mutex
	var active sync.WaitGroup
	draining := false
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(serverErrors{}, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gate.Lock()
			if draining {
				gate.Unlock()
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			active.Add(1)
			gate.Unlock()
			defer active.Done()
			handler.ServeHTTP(w, r)
		})}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	logging.Emit(ctx, slog.LevelInfo, "platform.listening", slog.String("address", listener.Addr().String()))
	select {
	case err = <-done:
	case <-ctx.Done():
	}
	gate.Lock()
	draining = true
	gate.Unlock()
	stop()
	grace, cancel := context.WithTimeout(context.Background(), a.cfg.HTTP.Shutdown)
	defer cancel()
	if e := srv.Shutdown(grace); e != nil {
		_ = srv.Close()
		err = e
	}
	active.Wait()
	return err
}
