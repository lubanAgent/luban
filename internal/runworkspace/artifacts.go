package runworkspace

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

const MaxArtifactSize = 64 << 10

// ReadOutput opens only ordinary files in the output area.
func ReadOutput(root *os.Root, name string) ([]byte, error) {
	if !strings.HasPrefix(name, "output/") || !fs.ValidPath(name) || len(name) > 240 || strings.ContainsAny(name, "\\\x00\r\n") {
		return nil, ErrMismatch
	}
	for part := name; part != "."; part = path.Dir(part) {
		info, err := root.Lstat(part)
		if err != nil {
			return nil, err
		}
		if part == name && !info.Mode().IsRegular() || part != name && !info.IsDir() {
			return nil, ErrMismatch
		}
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxArtifactSize+1))
	if len(data) > MaxArtifactSize {
		return nil, errors.New("产物超过 64 KiB")
	}
	return data, err
}
