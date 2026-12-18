package luban

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lubanAgent/luban/internal/logging"
)

const maxModelResponseBytes = 16 << 20

type modelTransportError struct{ cause error }

func (e modelTransportError) Error() string { return "model HTTP transport failed" }
func (e modelTransportError) Unwrap() error { return e.cause }

func (m *protocolModel) post(ctx *gin.Context, endpoint string, payload any, response any) (resultErr error) {
	started := time.Now()
	status := 0
	defer func() {
		logging.Emit(Context(ctx), slog.LevelDebug, "model.completed", slog.String("run_id", RunID(ctx)), slog.Int("status", status), logging.Duration(started), slog.Bool("ok", resultErr == nil))
	}()
	defer func() {
		if recovered := recover(); recovered != nil {
			resultErr = fmt.Errorf("model HTTPDoer panicked")
		}
	}()
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode model request: %w", err)
	}
	stdCtx, err := contextForGin(ctx)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(stdCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("construct model request")
	}
	request.Header.Set("Content-Type", "application/json")
	if m.connection.Protocol == "anthropic" {
		request.Header.Set("x-api-key", m.connection.APIKey)
		request.Header.Set("anthropic-version", "2023-06-01")
	} else {
		request.Header.Set("Authorization", "Bearer "+m.connection.APIKey)
	}
	result, err := m.doer.Do(request)
	if err != nil {
		if result != nil && result.Body != nil {
			_ = result.Body.Close()
		}
		// Doers may include credentials or request dumps in their errors.
		// Preserve cancellation semantics without copying transport diagnostics.
		if cancelErr := stdCtx.Err(); cancelErr != nil {
			return fmt.Errorf("model HTTP request: %w", cancelErr)
		}
		return modelTransportError{cause: err}
	}
	if result == nil || result.Body == nil {
		return fmt.Errorf("model HTTP response is empty")
	}
	defer result.Body.Close()
	status = result.StatusCode
	if result.StatusCode < 200 || result.StatusCode >= 300 {
		return gatewayStatusError(result.StatusCode, result.Body)
	}
	raw, err := io.ReadAll(io.LimitReader(result.Body, maxModelResponseBytes+1))
	if err != nil {
		return fmt.Errorf("read model HTTP response")
	}
	if len(raw) > maxModelResponseBytes {
		return fmt.Errorf("model HTTP response exceeds %d bytes", maxModelResponseBytes)
	}
	if err := json.Unmarshal(raw, response); err != nil {
		return fmt.Errorf("invalid model JSON response")
	}
	return nil
}

// Map common gateway errors to fixed diagnostics. Provider messages may contain
// credentials or parts of the prompt and must never appear in a Run or its Trace.
func gatewayStatusError(status int, body io.Reader) error {
	problem := fmt.Errorf("model HTTP status %d", status)
	if status != http.StatusBadRequest && status != http.StatusNotFound {
		return problem
	}
	raw, err := io.ReadAll(io.LimitReader(body, 8192))
	if err != nil {
		return problem
	}
	detail := strings.ToLower(string(raw))
	for _, category := range []struct {
		hint    string
		markers []string
	}{
		{"网关未提供或未授权此模型，请核对模型名及该 Key 可用的模型", []string{"model_not_found", "unknown model", "invalid model", "unsupported model", "model not found", "no available channel", "model does not exist", "not allowed to use", "model is not supported", "模型不存在", "无可用渠道", "不支持的模型", "不是可用模型", "无权访问该模型"}},
		{"网关拒绝思考参数，请核对模型思考设置", []string{"thinking", "reasoning_effort"}},
		{"网关拒绝工具定义或调用参数，请核对模型的工具调用能力", []string{"tool_choice", "function.parameters", "function calling", "tools["}},
		{"模型上下文超过限制，请缩短输入", []string{"context_length_exceeded", "maximum context length"}},
	} {
		for _, marker := range category.markers {
			if strings.Contains(detail, marker) {
				return fmt.Errorf("%w：%s", problem, category.hint)
			}
		}
	}
	return problem
}

func modelEndpoint(baseURL, protocol string) string {
	if protocol == "anthropic" {
		base := strings.TrimRight(baseURL, "/")
		if strings.HasSuffix(base, "/messages") {
			return base
		}
		if strings.HasSuffix(base, "/v1") {
			return base + "/messages"
		}
		return base + "/v1/messages"
	}
	return baseURL
}
