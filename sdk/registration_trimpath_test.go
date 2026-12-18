package luban_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRegistrationSurvivesTrimpathBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("build subprocess")
	}
	// Build an external consumer with the legacy registration convention. The
	// fixture's module path supplies the Agent key independently of its disk path.
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	sum, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	for name, source := range map[string]string{
		"go.mod": fmt.Sprintf("module example.org/agents/echo\n\ngo 1.25\nrequire github.com/lubanAgent/luban v0.0.0\nreplace github.com/lubanAgent/luban => %q\n", root),
		"go.sum": string(sum),
		"echo.go": `package echo
import (
	"github.com/gin-gonic/gin"
	luban "github.com/lubanAgent/luban/sdk"
)
func Echo(_ *gin.Context, in string) string { return in }
func init() { luban.RegisterFuncs(Echo) }
`,
		"cmd/main.go": `package main
import (
	"fmt"
	"net/http"
	_ "example.org/agents/echo"
	"github.com/gin-gonic/gin"
	luban "github.com/lubanAgent/luban/sdk"
)
func main() {
	rt, err := luban.New(luban.Options{Config: luban.Config{Agents: map[string]luban.AgentConfig{
		"echo": {Flow: []luban.NodeConfig{{Func: "Echo"}}},
	}}})
	if err != nil { panic(err) }
	if err = rt.Register(nil, nil, nil); err != nil { panic(err) }
	out, err := rt.Run(&gin.Context{Request: &http.Request{}}, "echo", "hello")
	if err != nil { panic(err) }
	fmt.Print(out)
}
`,
	} {
		dest := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	command := exec.Command("go", "run", "-mod=mod", "-trimpath", "./cmd")
	command.Dir = dir
	if out, err := command.CombinedOutput(); err != nil || string(out) != "hello" {
		t.Fatalf("trimpath external consumer: %v\n%s", err, out)
	}
}
