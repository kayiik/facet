package freemodels

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Mock llmgw-extension: Zen catalog with free + paid entries, invoke that
// 429s like Zen anonymous did in the 2026-12-11 evaluation (#101).
func mockExtension(t *testing.T, invokeStatus int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /extension/v1/opencode_zen_anonymous/models", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"id": "deepseek-v4.1-flash-free", "tags": []string{"free"}},
			{"id": "big-pickle"},
			{"id": "some-paid-model", "pricing": map[string]any{"prompt": "0.001"}},
		}})
	})
	mux.HandleFunc("POST /extension/v1/opencode_zen_anonymous/invoke", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Model") == "" || r.Header.Get("X-Surface") != "chat_completions" {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":"missing X-Model/X-Surface"}`))
			return
		}
		if invokeStatus != http.StatusOK {
			w.WriteHeader(invokeStatus)
			w.Write([]byte(`{"error":{"type":"FreeUsageLimitError","message":"free usage limit reached"}}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{
			{"message": map[string]string{"content": "ok"}}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestDetectExtensionCatalogListsFreeFirst(t *testing.T) {
	srv := mockExtension(t, http.StatusTooManyRequests)
	cat, err := Client{}.Detect(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if cat.Kind != KindExtension || cat.Free != 2 || len(cat.Models) != 3 {
		t.Fatalf("catalog = %+v", cat)
	}
	if cat.Models[2].ID != "some-paid-model" || cat.Models[2].Free {
		t.Fatalf("paid model not last/unfree: %+v", cat.Models)
	}
}

func TestTestSurfaces429AsRateLimit(t *testing.T) {
	srv := mockExtension(t, http.StatusTooManyRequests)
	cat, err := Client{}.Detect(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	res := Client{}.Test(context.Background(), cat, "deepseek-v4.1-flash-free")
	if res.OK || res.Kind != "rate_limited" || res.Status != 429 ||
		!strings.Contains(res.Detail, "FreeUsageLimitError") {
		t.Fatalf("result = %+v; want honest rate_limited", res)
	}
}

func TestTestRefusesNonFreeAndAnswersFree(t *testing.T) {
	srv := mockExtension(t, http.StatusOK)
	cat, err := Client{}.Detect(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if res := (Client{}).Test(context.Background(), cat, "some-paid-model"); res.Kind != "refused_not_free" {
		t.Fatalf("paid test = %+v; want refusal before any call", res)
	}
	res := Client{}.Test(context.Background(), cat, "big-pickle")
	if !res.OK || res.Reply != "ok" {
		t.Fatalf("free test = %+v", res)
	}
}

func TestDetectOpenAIGateway(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"id": "gateway-free-1", "pricing": map[string]any{"prompt": 0, "completion": 0}},
			{"id": "gateway-paid", "pricing": map[string]any{"prompt": 1}},
		}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cat, err := Client{}.Detect(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if cat.Kind != KindOpenAI || cat.Endpoint != srv.URL+"/v1" || cat.Free != 1 {
		t.Fatalf("catalog = %+v", cat)
	}
}

func TestValidateEndpoint(t *testing.T) {
	for _, ok := range []string{"http://127.0.0.1:18888", "http://localhost:18888", "https://gw.example/v1"} {
		if err := ValidateEndpoint(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://example.com", "127.0.0.1:18888", ""} {
		if err := ValidateEndpoint(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
