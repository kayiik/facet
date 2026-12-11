package window

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Issue #101: the App lists free models from a mock llmgw-extension and a
// 429 test call surfaces as rate_limited, not a generic failure.
func TestFreeModelsEndpoints(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /extension/v1/opencode_zen_anonymous/models", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"mimo-v2.6-flash-free","tags":["free"]},{"id":"paid-1"}]}`)
	})
	mux.HandleFunc("POST /extension/v1/opencode_zen_anonymous/invoke", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"type":"FreeUsageLimitError"}}`)
	})
	ext := httptest.NewServer(mux)
	defer ext.Close()

	_, base := start(t, &fakeHost{})
	code, out := call(t, "POST", base+"/api/free-models",
		fmt.Sprintf(`{"endpoint":%q}`, ext.URL), authed())
	if code != 200 {
		t.Fatalf("free-models = %d %v", code, out)
	}
	cat := out["catalog"].(map[string]any)
	if cat["kind"] != "llmgw-extension" || cat["free_count"] != float64(1) {
		t.Fatalf("catalog = %v", cat)
	}
	code, out = call(t, "POST", base+"/api/free-models/test",
		fmt.Sprintf(`{"endpoint":%q,"model":"mimo-v2.6-flash-free"}`, ext.URL), authed())
	if code != 200 || out["test"].(map[string]any)["kind"] != "rate_limited" {
		t.Fatalf("test = %d %v; want rate_limited", code, out)
	}
	code, out = call(t, "POST", base+"/api/free-models/test",
		fmt.Sprintf(`{"endpoint":%q,"model":"paid-1"}`, ext.URL), authed())
	if code != 200 || out["test"].(map[string]any)["kind"] != "refused_not_free" {
		t.Fatalf("paid test = %d %v; want refused_not_free", code, out)
	}
}
