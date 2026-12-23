// Package app assembles the Web platform. Change the root main.go to override
// individual infrastructure dependencies without importing a second service.
package app

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/lubanAgent/luban/internal/app/run"
	"github.com/lubanAgent/luban/internal/app/skill"
	"github.com/lubanAgent/luban/internal/logging"
	sdk "github.com/lubanAgent/luban/sdk"
	"gorm.io/gorm"
)

type COS = skill.Store
type LogFunc = logging.Func

type options struct {
	policies map[string]run.ReplayPolicy
	log      LogFunc
	files    COS
	model    sdk.HTTPDoer
	db       *gorm.DB
}
type Option func(*options) error

// WithLogger replaces the process-wide log sink, including existing SDK runtimes.
func WithLogger(fn LogFunc) Option {
	return func(o *options) error { return set(&o.log, fn, "logger") }
}

// WithCOS replaces object operations. cos.bucket still identifies the archive.
func WithCOS(store COS) Option { return func(o *options) error { return set(&o.files, store, "COS") } }

// WithModelHTTPClient affects only SDK model requests issued by this platform.
func WithModelHTTPClient(client sdk.HTTPDoer) Option {
	return func(o *options) error { return set(&o.model, client, "model HTTP client") }
}

// WithDB borrows a MySQL root handle. The caller owns the pool.
func WithDB(db *gorm.DB) Option { return func(o *options) error { return set(&o.db, db, "DB") } }

func set[T any](dst *T, value T, name string) error {
	if !reflect.ValueOf(dst).Elem().IsZero() {
		return fmt.Errorf("duplicate %s option", name)
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Invalid:
		return fmt.Errorf("nil %s", name)
	case reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice, reflect.Chan:
		if v.IsNil() {
			return fmt.Errorf("nil %s", name)
		}
	}
	*dst = value
	return nil
}
func collect(opts []Option) (o options, err error) {
	for _, opt := range opts {
		if opt == nil {
			return o, errors.New("nil option")
		}
		if err := opt(&o); err != nil {
			return o, err
		}
	}
	return o, nil
}

// ReplayPolicy lists the workflow state a registered function may restore.
type ReplayPolicy = run.ReplayPolicy

// WithReplayPolicies declares recoverable inputs by trusted implementation name.
func WithReplayPolicies(policies map[string]ReplayPolicy) Option {
	return func(o *options) error { return set(&o.policies, policies, "replay policies") }
}
