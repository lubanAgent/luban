package run

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"reflect"
	"strings"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/internal/runworkspace"
	sdk "github.com/lubanAgent/luban/sdk"
)

// ReplayPolicy is supplied by the host for an audited function implementation.
// Version must change whenever the dependency contract changes. No browser
// request can supply paths, types or a list of keys to restore.
type ReplayPolicy struct {
	Version string
	Data    map[string]reflect.Type
	Files   []string
	// Optional codec for a function whose business input cannot round-trip
	// through JSON. Both methods must be registered with a non-empty version.
	Encode func(any) (json.RawMessage, error)
	Decode func(json.RawMessage) (any, error)
}

type replayFile struct {
	Data   []byte
	Digest [32]byte
}

type replayEnvelope struct {
	Version string                     `json:"__luban_entry_v1"`
	Value   json.RawMessage            `json:"value"`
	Data    map[string]json.RawMessage `json:"data"`
	Files   map[string]replayFile      `json:"files"`
}

type restoredEntry struct {
	input any
	data  map[string]any
	files map[string]replayFile
}

// EntryValue strips private state for display, case editing and public previews.
func EntryValue(raw json.RawMessage) json.RawMessage {
	var header struct {
		Version string          `json:"__luban_entry_v1"`
		Value   json.RawMessage `json:"value"`
	}
	if json.Unmarshal(raw, &header) == nil && header.Version != "" {
		return header.Value
	}
	return raw
}

const maxEntrySize = 1 << 20

func (w *Window) entry(c *gin.Context, e sdk.FlowEvent, i int) (json.RawMessage, string) {
	policy := w.ReplayPolicies[w.steps[i].Func]
	var raw json.RawMessage
	if policy.Encode != nil || policy.Decode != nil {
		if policy.Version == "" || policy.Encode == nil || policy.Decode == nil {
			return nil, "POLICY_REQUIRED"
		}
		var err error
		raw, err = policy.Encode(e.Value)
		if err != nil || !json.Valid(raw) {
			return nil, "UNSUPPORTED_TYPE"
		}
	} else {
		var reason string
		raw, reason = encodeEntry(e)
		if reason != "" {
			return nil, reason
		}
	}
	if len(policy.Data) == 0 && len(policy.Files) == 0 {
		if e.HasSharedData {
			return nil, "CONTEXT_REQUIRED"
		}
		if ws := runworkspace.From(c); ws != nil {
			err := ws.Use(sdk.RunID(c), func(dir string, _ *os.File) error {
				names, err := os.ReadDir(dir)
				if err != nil {
					return err
				}
				if len(names) > 0 {
					return fs.ErrInvalid
				}
				return nil
			})
			if err != nil {
				return nil, "FILES_REQUIRED"
			}
		}
		if policy.Encode == nil {
			return raw, ""
		}
	}
	if policy.Version == "" {
		return nil, "POLICY_REQUIRED"
	}
	env := replayEnvelope{Version: policy.Version, Value: raw, Data: map[string]json.RawMessage{}, Files: map[string]replayFile{}}
	total := len(raw)
	for key, t := range policy.Data {
		v, found := sdk.Get(c, key)
		if !found || t == nil || reflect.TypeOf(v) != t {
			return nil, "CONTEXT_REQUIRED"
		}
		b, reason := encodeEntry(sdk.FlowEvent{Value: v, HasValue: true})
		if reason != "" {
			return nil, reason
		}
		total += len(b)
		if total > maxEntrySize {
			return nil, "INPUT_TOO_LARGE"
		}
		env.Data[key] = b
	}
	if len(policy.Files) > 0 {
		err := useRoot(c, func(root *os.Root) error {
			for _, name := range policy.Files {
				if !legalFile(name) {
					return fs.ErrInvalid
				}
				for p := name; p != "."; p = path.Dir(p) {
					info, err := root.Lstat(p)
					if err != nil || p == name && !info.Mode().IsRegular() || p != name && !info.IsDir() {
						return fs.ErrInvalid
					}
				}
				f, err := root.Open(name)
				if err != nil {
					return err
				}
				data, err := io.ReadAll(io.LimitReader(f, int64(maxEntrySize-total+1)))
				f.Close()
				if err != nil {
					return err
				}
				total += len(data)
				if total > maxEntrySize {
					return fs.ErrInvalid
				}
				env.Files[name] = replayFile{Data: data, Digest: sha256.Sum256(data)}
			}
			return nil
		})
		if err != nil {
			return nil, "FILES_REQUIRED"
		}
	}
	b, err := json.Marshal(env)
	if err != nil || len(b) > maxEntrySize {
		return nil, "INPUT_TOO_LARGE"
	}
	return b, ""
}

func legalFile(name string) bool {
	if !fs.ValidPath(name) || len(name) > 240 || strings.ContainsAny(name, "\\\x00\r\n") {
		return false
	}
	for _, p := range strings.Split(name, "/") {
		if strings.HasPrefix(p, ".") {
			return false
		}
	}
	return true
}

func useRoot(c *gin.Context, fn func(*os.Root) error) error {
	return runworkspace.From(c).Use(sdk.RunID(c), func(dir string, _ *os.File) error {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer root.Close()
		return fn(root)
	})
}

// Context may only be restored from the authenticated, unedited envelope.
func (w *Window) Input(raw json.RawMessage, functions map[string]any) (any, error) {
	if !w.resume {
		return Input(w.Definition, raw)
	}
	if len(raw) > maxEntrySize {
		return nil, store.Invalid("节点输入超过 1 MiB")
	}
	policy := w.ReplayPolicies[w.Definition.Flow[0].Func]
	if len(policy.Data) == 0 && len(policy.Files) == 0 && policy.Encode == nil && policy.Decode == nil {
		if !bytes.Equal(EntryValue(raw), raw) {
			return nil, store.Invalid("上下文契约已变更，请重跑上游")
		}
		return w.businessInput(raw, functions)
	}
	var env replayEnvelope
	unavailable := store.Invalid("上下文或文件缺失，请从上游重跑")
	if !w.TrustedEntry || json.Unmarshal(raw, &env) != nil || env.Version == "" || env.Version != policy.Version || len(env.Data) != len(policy.Data) || len(env.Files) != len(policy.Files) {
		return nil, unavailable
	}
	var value any
	var err error
	if policy.Encode != nil || policy.Decode != nil {
		if policy.Encode == nil || policy.Decode == nil {
			return nil, unavailable
		}
		value, err = policy.Decode(env.Value)
		f := reflect.TypeOf(functions[w.Definition.Flow[0].Func])
		if err != nil || f == nil || f.Kind() != reflect.Func || f.NumIn() != 2 || reflect.TypeOf(value) == nil || !reflect.TypeOf(value).AssignableTo(f.In(1)) {
			return nil, unavailable
		}
	} else {
		value, err = w.businessInput(env.Value, functions)
	}
	if err != nil {
		return nil, err
	}
	decoded := &restoredEntry{input: value, data: map[string]any{}, files: env.Files}
	for key, t := range policy.Data {
		if t == nil {
			return nil, unavailable
		}
		v, err := decodeValue(env.Data[key], t)
		if err != nil {
			return nil, unavailable
		}
		decoded.data[key] = v
	}
	for _, name := range policy.Files {
		f, ok := env.Files[name]
		if !ok || !legalFile(name) || sha256.Sum256(f.Data) != f.Digest {
			return nil, unavailable
		}
	}
	return decoded, nil
}

func (e *restoredEntry) restore(c *gin.Context) error {
	for key, v := range e.data {
		if err := sdk.Set(c, key, v); err != nil {
			return err
		}
	}
	if len(e.files) == 0 {
		return nil
	}
	err := useRoot(c, func(root *os.Root) error {
		for name, f := range e.files {
			if err := root.MkdirAll(path.Dir(name), 0700); err != nil {
				return err
			}
			file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			_, err = file.Write(f.Data)
			if err = errors.Join(err, file.Close()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return store.Invalid("无法重建本次运行所需文件")
	}
	return nil
}
