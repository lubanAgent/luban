package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/lubanAgent/luban/internal/logging"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	sdk "github.com/lubanAgent/luban/sdk"
)

type taskOutput struct {
	Format    string          `json:"_luban_task_format"`
	Output    json.RawMessage `json:"output"`
	Artifacts []sdk.Artifact  `json:"artifacts"`
}

func (t taskRun) output() (json.RawMessage, []sdk.Artifact) {
	var envelope taskOutput
	if json.Unmarshal(t.ResultJSON, &envelope) == nil && envelope.Format == "artifact-references-v1" && len(envelope.Artifacts) > 0 {
		ids := t.traces()
		for _, ref := range envelope.Artifacts {
			if !slices.Contains(ids, ref.RunID) || ref.Key != sdk.ArtifactObjectKey(ref) {
				return t.ResultJSON, nil
			}
		}
		return envelope.Output, envelope.Artifacts
	}
	return t.ResultJSON, nil
}

type artifactLink struct {
	RunID  string `json:"run_id"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
}

func artifactLinks(refs []sdk.Artifact) []artifactLink {
	var links []artifactLink
	for _, ref := range refs {
		links = append(links, artifactLink{ref.RunID, ref.Name, ref.Path, ref.Size, ref.SHA256})
	}
	return links
}

func (p *Platform) taskArtifact(c *gin.Context) {
	task, _ := p.requestTask(c)
	if c.IsAborted() {
		return
	}
	index, err := strconv.Atoi(c.Param("index"))
	if err != nil || index < 0 || task == nil || task.Status != "success" || p.Objects == nil {
		fail(c, store.Missing)
		return
	}
	_, refs := task.output()
	if index >= len(refs) {
		fail(c, store.Missing)
		return
	}
	ref := refs[index]
	data, err := p.Objects.Read(c.Request.Context(), ref.Bucket, ref.Key)
	digest := sha256.Sum256(data)
	if err != nil || len(data) != ref.Size || hex.EncodeToString(digest[:]) != ref.SHA256 {
		c.AbortWithStatusJSON(http.StatusBadGateway, gin.H{"error": "暂时无法下载产物"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": ref.Name}))
	c.Data(http.StatusOK, "application/octet-stream", data)
}

func (p *Platform) discardUnpublishedArtifacts(ctx context.Context, id uint64, refs []sdk.Artifact) {
	remover, ok := p.Objects.(sdk.ArtifactRemover)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
	defer cancel()
	var row taskRun
	if err := p.DB.WithContext(ctx).Table(taskTable).Select("result_json", "trace_ids").Where("id=?", id).Take(&row).Error; err != nil {
		logging.Error("cannot.verify.artifact.publication")
		return
	}
	_, published := row.output()
	for _, ref := range refs {
		if slices.ContainsFunc(published, func(candidate sdk.Artifact) bool {
			return candidate.Bucket == ref.Bucket && candidate.Key == ref.Key
		}) {
			continue
		}
		if err := remover.DeleteArtifact(ctx, ref); err != nil {
			logging.Error("artifact.cleanup.failed")
		}
	}
}
