package skillfile

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// Local indexes names at startup and reads only the requested file at invocation.
// As with SKILL.md, the host owns the filesystem and must keep it trusted.
type Local struct {
	assets fs.FS
	root   string
	paths  []string
}

// NewLocal returns nil when a Skill has no attachments. Never follow links or
// expose hidden files such as .env from a developer's working directory.
func NewLocal(assets fs.FS, root string) (*Local, error) {
	if assets == nil || !fs.ValidPath(root) || !regularPath(assets, root, true) {
		return nil, errors.New("invalid Skill directory")
	}
	local := &Local{assets: assets, root: root}
	err := fs.WalkDir(assets, root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == root {
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		relative := strings.TrimPrefix(name, root+"/")
		if entry.Type().IsRegular() && ValidPath(relative) {
			local.paths = append(local.paths, relative)
		}
		return nil
	})
	if err != nil || len(local.paths) == 0 {
		return nil, err
	}
	return local, nil
}

// Check every component, including the Skill root and any nested directories.
// A link must not become readable by replacing an indexed file after startup.
func regularPath(assets fs.FS, name string, dir bool) bool {
	prefix := "."
	for part := range strings.SplitSeq(name, "/") {
		prefix = path.Join(prefix, part)
		info, err := fs.Lstat(assets, prefix)
		if err != nil {
			return false
		}
		if prefix == name && !dir {
			return info.Mode().IsRegular()
		}
		if !info.IsDir() {
			return false
		}
	}
	return true
}

// LocalTool binds only the attachments of the current model node.
func LocalTool(files map[string]*Local) Tool {
	return Tool{Read: func(ctx context.Context, req Request) (string, error) {
		local := files[req.Skill]
		if local == nil {
			return "", errors.New("当前节点未绑定该 Skill 的附件")
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !slices.Contains(local.paths, req.Path) {
			return "", &MissingPath{Paths: slices.Clone(local.paths)}
		}
		name := path.Join(local.root, req.Path)
		if !regularPath(local.assets, name, false) {
			return "", errors.New("Skill 附件不可用")
		}
		file, err := local.assets.Open(name)
		if err != nil {
			return "", errors.New("无法打开 Skill 附件")
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, MaxBytes+1))
		if err != nil {
			return "", errors.New("无法读取 Skill 附件")
		}
		if !ValidText(data) {
			return "", errors.New("Skill 附件必须是 1 MiB 以内的 UTF-8 文本")
		}
		return string(data), nil
	}}
}
