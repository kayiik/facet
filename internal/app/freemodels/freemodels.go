// Package freemodels detects free models behind a local llm-gateway
// extension or an OpenAI-compatible gateway endpoint, lists them, and makes
// one free-lane test call. It exists because catalog detection is not
// usability (issue #101): Zen's anonymous catalog lists free models whose
// inference can still answer 429 FreeUsageLimitError, and that must surface
// as a rate limit, not a generic failure. A model the catalog does not mark
// free is never test-called, so this surface cannot spend money.
package freemodels

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Kinds of endpoint this package can detect.
const (
	KindExtension = "llmgw-extension" // kayiik/llmgw-extension, Zen anonymous provider
	KindOpenAI    = "openai-compatible"
)

// ZenProvider is the extension provider serving OpenCode Zen free models.
const ZenProvider = "opencode_zen_anonymous"

// Model is one catalog entry.
type Model struct {
	ID   string `json:"id"`
	Free bool   `json:"free"`
}

// Catalog is a detected endpoint and its models, free ones first.
type Catalog struct {
	Endpoint string  `json:"endpoint"`
	Kind     string  `json:"kind"`
	Models   []Model `json:"models"`
	Free     int     `json:"free_count"`
}

// TestResult is the outcome of one free-lane test call.
type TestResult struct {
	Model  string `json:"model"`
	OK     bool   `json:"ok"`
	Kind   string `json:"kind"` // ok | rate_limited | refused_not_free | upstream_error
	Status int    `json:"status,omitempty"`
	Detail string `json:"detail"`
	Reply  string `json:"reply,omitempty"`
}

// Client probes endpoints. The zero value is usable.
type Client struct {
	HTTP *http.Client
}

func (c Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// ValidateEndpoint accepts https anywhere, http only on this computer —
// the same rule the App's model setup applies.
func ValidateEndpoint(endpoint string) error {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Host == "" {
		return fmt.Errorf("endpoint must be a full address, such as http://127.0.0.1:18888 or https://gateway.example/v1")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1") {
		return nil
	}
	return fmt.Errorf("the endpoint must be an https:// address, or http:// on this computer")
}

func base(endpoint string) string { return strings.TrimRight(strings.TrimSpace(endpoint), "/") }

// Detect probes endpoint for an llmgw-extension Zen catalog first, then an
// OpenAI-compatible /models catalog, and returns what answered.
func (c Client) Detect(ctx context.Context, endpoint string) (*Catalog, error) {
	if err := ValidateEndpoint(endpoint); err != nil {
		return nil, err
	}
	b := base(endpoint)
	// Extension: GET /extension/v1/opencode_zen_anonymous/models
	if models, ok, err := c.catalog(ctx, b+"/extension/v1/"+ZenProvider+"/models"); err == nil && ok {
		return finish(b, KindExtension, models), nil
	}
	// OpenAI-compatible: {base}/models, or {base}/v1/models when base has
	// no version segment yet.
	candidates := []string{b + "/models"}
	if !strings.HasSuffix(b, "/v1") {
		candidates = append(candidates, b+"/v1/models")
	}
	var lastErr error
	for _, candidate := range candidates {
		models, ok, err := c.catalog(ctx, candidate)
		if err == nil && ok {
			ep := strings.TrimSuffix(candidate, "/models")
			return finish(ep, KindOpenAI, models), nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, fmt.Errorf("no extension or gateway catalog answered at %s: %w", b, lastErr)
	}
	return nil, fmt.Errorf("no extension or gateway catalog answered at %s (tried the llmgw-extension Zen catalog and /models)", b)
}

func finish(endpoint, kind string, models []Model) *Catalog {
	sort.SliceStable(models, func(i, j int) bool {
		if models[i].Free != models[j].Free {
			return models[i].Free
		}
		return models[i].ID < models[j].ID
	})
	cat := &Catalog{Endpoint: endpoint, Kind: kind, Models: models}
	for _, m := range models {
		if m.Free {
			cat.Free++
		}
	}
	if cat.Models == nil {
		cat.Models = []Model{}
	}
	return cat
}

// catalog fetches and parses one catalog URL. ok=false means the endpoint
// answered but not with a catalog (try the next shape).
func (c Client) catalog(ctx context.Context, url string) (models []Model, ok bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, err
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, false, nil
	}
	models, ok = ParseCatalog(body)
	return models, ok, nil
}

// ParseCatalog reads the catalog shapes the extension and OpenAI-compatible
// gateways return: {"data":[...]}, {"models":[...]}, or a bare list. An
// entry is free when it says so (free flag, free tag, zero pricing) or its
// id is a Zen free id (…-free, big-pickle).
func ParseCatalog(body []byte) ([]Model, bool) {
	var raw any
	if json.Unmarshal(body, &raw) != nil {
		return nil, false
	}
	var entries []any
	switch v := raw.(type) {
	case []any:
		entries = v
	case map[string]any:
		for _, key := range []string{"data", "models"} {
			if list, isList := v[key].([]any); isList {
				entries = list
				break
			}
		}
	}
	if entries == nil {
		return nil, false
	}
	models := []Model{}
	for _, entry := range entries {
		switch e := entry.(type) {
		case string:
			models = append(models, Model{ID: e, Free: IsFreeID(e)})
		case map[string]any:
			id, _ := e["id"].(string)
			if id == "" {
				id, _ = e["name"].(string)
			}
			if id == "" {
				continue
			}
			models = append(models, Model{ID: id, Free: IsFreeID(id) || entrySaysFree(e)})
		}
	}
	return models, true
}

func entrySaysFree(e map[string]any) bool {
	if free, _ := e["free"].(bool); free {
		return true
	}
	for _, key := range []string{"tags", "labels"} {
		if list, ok := e[key].([]any); ok {
			for _, tag := range list {
				if s, _ := tag.(string); strings.EqualFold(s, "free") {
					return true
				}
			}
		}
	}
	if pricing, ok := e["pricing"].(map[string]any); ok && len(pricing) > 0 {
		for _, v := range pricing {
			if !isZeroPrice(v) {
				return false
			}
		}
		return true
	}
	return false
}

func isZeroPrice(v any) bool {
	switch p := v.(type) {
	case float64:
		return p == 0
	case string:
		return p == "0" || p == "0.0" || p == ""
	}
	return false
}

// IsFreeID reports whether an id is a known free-lane id shape: Zen free
// models end in -free (plus big-pickle, which carries no suffix).
func IsFreeID(id string) bool {
	return strings.HasSuffix(id, "-free") || id == "big-pickle"
}

// Test makes one tiny chat call to model at a previously detected catalog.
// It refuses any model the catalog does not mark free. A 429 is reported as
// rate_limited with the upstream detail, never as a generic failure.
func (c Client) Test(ctx context.Context, cat *Catalog, model string) TestResult {
	free := false
	for _, m := range cat.Models {
		if m.ID == model && m.Free {
			free = true
		}
	}
	if !free {
		return TestResult{Model: model, Kind: "refused_not_free",
			Detail: "not marked free in the catalog; refusing to call it on the free lane"}
	}
	payload, _ := json.Marshal(map[string]any{
		"model":      model,
		"messages":   []map[string]string{{"role": "user", "content": "Reply with the single word: ok"}},
		"max_tokens": 8,
	})
	var url string
	var headers map[string]string
	if cat.Kind == KindExtension {
		// The extension's invoke API (documented here for direct callers,
		// #101): POST /extension/v1/<provider>/invoke with X-Model and
		// X-Surface: chat_completions, body an OpenAI chat request.
		url = cat.Endpoint + "/extension/v1/" + ZenProvider + "/invoke"
		headers = map[string]string{"X-Model": model, "X-Surface": "chat_completions"}
	} else {
		url = cat.Endpoint + "/chat/completions"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return TestResult{Model: model, Kind: "upstream_error", Detail: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return TestResult{Model: model, Kind: "upstream_error", Detail: err.Error()}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	detail := strings.TrimSpace(string(body))
	if len(detail) > 400 {
		detail = detail[:400]
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return TestResult{Model: model, Kind: "rate_limited", Status: resp.StatusCode,
			Detail: "rate/limit-blocked upstream (HTTP 429): " + detail}
	case resp.StatusCode != http.StatusOK:
		return TestResult{Model: model, Kind: "upstream_error", Status: resp.StatusCode,
			Detail: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, detail)}
	}
	return TestResult{Model: model, OK: true, Kind: "ok", Status: resp.StatusCode,
		Detail: "free model answered", Reply: replyText(body)}
}

func replyText(body []byte) string {
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(body, &parsed) == nil && len(parsed.Choices) > 0 {
		return strings.TrimSpace(parsed.Choices[0].Message.Content)
	}
	return ""
}
