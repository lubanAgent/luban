package run

import (
	"bytes"
	"encoding/json"
	"net/url"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	sdk "github.com/lubanAgent/luban/sdk"
)

type inputTrace struct {
	sdk.TraceWriter
	cleaner redactions
}

type urlRedaction struct {
	plain, redacted []byte
	nested, safe    []byte
}

// ProtectInputURLs keeps a signed input URL usable by the downloader while
// removing credentials before the inputs are written into Run history and Trace.
func ProtectInputURLs(w sdk.TraceWriter, input json.RawMessage) sdk.TraceWriter {
	cleaner, ok := inputCleaner(input)
	if !ok {
		return w
	}
	return inputTrace{TraceWriter: w, cleaner: cleaner}
}

// RedactInputURLs applies the same signed URL redaction to a persisted task payload.
func RedactInputURLs(input, payload json.RawMessage) json.RawMessage {
	if cleaner, ok := inputCleaner(input); ok {
		return cleaner.clean(payload)
	}
	return payload
}

type redactions []urlRedaction

func inputCleaner(input json.RawMessage) (redactions, bool) {
	// Replay material may be a Request with URLs in nested message parts.
	// Walk its JSON values rather than assuming the old flat form payload.
	fields := map[string]bool{}
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.UseNumber()
	for {
		v, err := dec.Token()
		if err != nil {
			break
		}
		if s, ok := v.(string); ok {
			fields[s] = true
		}
	}
	var rules redactions
	for raw := range fields {
		value := strings.TrimSpace(raw)
		if !strings.HasPrefix(value, "https://") && !strings.HasPrefix(value, "http://") {
			continue
		}
		u, err := url.Parse(value)
		if err != nil || u.Host == "" || (u.RawQuery == "" && u.User == nil && u.Fragment == "") {
			continue
		}
		u.RawQuery, u.User, u.Fragment, u.ForceQuery = "", nil, "", false
		encode := func(value string) []byte { quoted, _ := json.Marshal(value); return quoted[1 : len(quoted)-1] }
		plain, redacted := encode(value), encode(u.String())
		rules = append(rules, urlRedaction{plain: plain, redacted: redacted, nested: encode(string(plain)), safe: encode(string(redacted))})
	}
	sort.Slice(rules, func(i, j int) bool { return len(rules[i].plain) > len(rules[j].plain) })
	return rules, len(rules) > 0
}

func (rules redactions) clean(raw json.RawMessage) json.RawMessage {
	for _, w := range rules {
		raw = bytes.ReplaceAll(bytes.ReplaceAll(raw, w.nested, w.safe), w.plain, w.redacted)
	}
	return raw
}

func (w inputTrace) WriteTrace(ctx *gin.Context, event sdk.TraceEvent) {
	event.Input, event.Output = w.cleaner.clean(event.Input), w.cleaner.clean(event.Output)
	w.TraceWriter.WriteTrace(ctx, event)
}
