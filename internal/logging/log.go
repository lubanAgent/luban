// Package logging routes all platform and SDK events through one process-wide sink.
package logging

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

type Func func(context.Context, slog.Level, string, ...slog.Attr)

var sink atomic.Pointer[Func]
var bridge sync.Once
var Level slog.LevelVar
var fallback = slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: &Level}))

// Install deliberately outlives any one App. A sink must write to an independent
// logger, never to the standard default logger (which forwards back here).
func Install(fn Func) {
	sink.Store(&fn)
	bridge.Do(func() { slog.SetDefault(slog.New(forward{})) })
}

type requestKey struct{}

func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestKey{}, id)
}

func Emit(ctx context.Context, l slog.Level, name string, attrs ...slog.Attr) {
	if ctx == nil {
		ctx = context.Background()
	}
	if id, ok := ctx.Value(requestKey{}).(string); ok {
		attrs = append(attrs, slog.String("request_id", id))
	}
	if target := sink.Load(); target != nil {
		defer func() {
			if recover() != nil {
				fallback.Error("logger.failed")
			}
		}()
		(*target)(ctx, l, name, attrs...)
		return
	}
	fallback.LogAttrs(ctx, l, name, attrs...)
}

func Error(name string) { Emit(context.Background(), slog.LevelError, name) }
func Duration(start time.Time) slog.Attr {
	return slog.Int64("cost_ms", time.Since(start).Milliseconds())
}

// Keep derived loggers live across replacements. Stdlib messages are opaque;
// application code should use fixed event names and safe scalar fields.
type forward struct {
	prefix string
	attrs  []slog.Attr
}

func (f forward) Enabled(context.Context, slog.Level) bool { return true }
func (f forward) Handle(ctx context.Context, r slog.Record) error {
	attrs := append([]slog.Attr(nil), f.attrs...)
	r.Attrs(func(a slog.Attr) bool { a.Key = f.prefix + a.Key; attrs = append(attrs, a); return true })
	Emit(ctx, r.Level, r.Message, attrs...)
	return nil
}
func (f forward) WithAttrs(a []slog.Attr) slog.Handler {
	f.attrs = append([]slog.Attr(nil), f.attrs...)
	for _, v := range a {
		v.Key = f.prefix + v.Key
		f.attrs = append(f.attrs, v)
	}
	return f
}
func (f forward) WithGroup(name string) slog.Handler {
	if name != "" {
		f.prefix += name + "."
	}
	return f
}

func Installed() bool { return sink.Load() != nil }
