// Package mysql persists the hosted management catalog with GORM.
package mysql

import (
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"net/http"
)

type Problem struct {
	Status  int
	Message string
}

func (p Problem) Error() string { return p.Message }
func Invalid(s string) error    { return Problem{400, s} }

var Forbidden = Problem{403, "没有此资源的权限"}
var Missing = Problem{404, "资源或修订不存在"}
var Conflict = Problem{409, "修订已变更，请核对最新版本后再保存"}

func Status(err error) (int, string) {
	var p Problem
	switch {
	case errors.As(err, &p):
		return p.Status, p.Message
	case errors.Is(err, gorm.ErrRecordNotFound):
		return Missing.Status, Missing.Message
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return 409, "标识已存在，请更换标识"
	default:
		return http.StatusInternalServerError, "保存或读取失败，请稍后再试"
	}
}

type Member struct {
	ID        uint64 `json:"id"`
	LoginName string `json:"login_name"`
	RoleCode  string `json:"role_code"`
}

func (m Member) Admin() bool { return m.RoleCode == "admin" }

type Resource struct {
	DraftID           string `json:"draft_id,omitempty"`
	DraftVersion      uint64 `json:"draft_version,omitempty"`
	ExecutionEpoch    uint64 `json:"execution_epoch"`
	Deleted           bool   `json:"deleted,omitempty"`
	ID                uint64 `json:"id"`
	ResourceKey       string `json:"key"`
	OwnerID           uint64 `json:"owner_id"`
	Owner             string `json:"owner"`
	Name              string `json:"name"`
	Enabled           bool   `json:"enabled"`
	HeadNo            uint64 `json:"head_no"`
	ExecutionRevision uint64 `json:"execution_revision,omitempty"`
}
type Definition struct {
	Artifacts       []string        `json:"artifacts,omitempty"`
	BaseURL         string          `json:"baseUrl,omitempty"`
	HasModelKey     bool            `json:"hasModelKey,omitempty"`
	ModelKeyCipher  string          `json:"-"`
	MaxLoopCount    *int            `json:"maxLoopCount,omitempty"`
	ProjectKey      string          `json:"projectKey,omitempty"`
	SourceAppKey    string          `json:"sourceAppKey,omitempty"`
	Mode            string          `json:"mode,omitempty"`
	Flow            []FlowStep      `json:"flow,omitempty"`
	Key             string          `json:"key"`
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	Prompt          string          `json:"prompt"`
	Model           string          `json:"model"`
	ReasoningEffort string          `json:"reasoningEffort,omitempty"`
	Instructions    string          `json:"instructions"`
	Kind            string          `json:"kind"`
	ImplRef         string          `json:"impl_ref"`
	AccessMode      string          `json:"access_mode"`
	InputSchema     json.RawMessage `json:"input_schema"`
	OutputSchema    json.RawMessage `json:"output_schema"`
	Base            uint64          `json:"base"`
	Skills          []SkillBinding  `json:"skills"`
	Tools           []uint64        `json:"tools"`
	MCPConnections  []uint64        `json:"mcp_connections,omitempty"`
	Files           []FileInput     `json:"files"`
}
type SkillBinding struct {
	DraftID  string `json:"draft_id,omitempty"`
	ID       uint64 `json:"id"`
	Revision uint64 `json:"revision"`
}
type FileInput struct {
	Path       string  `json:"path"`
	SourcePath string  `json:"source_path,omitempty"`
	Content    *[]byte `json:"content,omitempty"`
}
type File struct {
	RelativePath string `json:"path"`
	SizeBytes    int    `json:"size"`
	ObjectKey    string `json:"-"`
	Bucket       string `json:"-"`
	MediaType    string `json:"media_type"`
	SHA256       string `gorm:"column:sha256" json:"sha256,omitempty"`
}
type Catalog struct {
	Singular string
	Table    string
}

var catalog = map[string]Catalog{
	"agents": {"agent", "tblLubanAgent"},
	"skills": {"skill", "tblLubanSkill"},
	"tools":  {"tool", "tblLubanTool"},
}

func Kind(name string) (Catalog, error) {
	k, ok := catalog[name]
	if !ok {
		return k, Missing
	}
	return k, nil
}
