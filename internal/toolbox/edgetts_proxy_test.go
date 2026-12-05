package toolbox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestEdgeTTSSynthesisUsesHTTPSProxy(t *testing.T) {
	// ProxyFromEnvironment caches its environment on first use.
	const child = "FACET_TEST_EDGE_TTS_PROXY"
	if os.Getenv(child) == "1" {
		_, _, err := synthesizeEdgeTTSContext(context.Background(), "hello", "en-US-ChristopherNeural", "+0%", "+0%", 3*time.Second)
		if err == nil || !strings.Contains(err.Error(), "Proxy Authentication Required") {
			t.Fatalf("expected proxy error, got %v", err)
		}
		return
	}

	requests := make(chan string, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Method + " " + r.Host
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()

	cmd := exec.Command(os.Args[0], "-test.run=^TestEdgeTTSSynthesisUsesHTTPSProxy$")
	cmd.Env = append(os.Environ(), child+"=1", "HTTPS_PROXY="+proxy.URL, "NO_PROXY=localhost", "FACET_EDGE_TTS_CA_FILE=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("synthesis subprocess: %v\n%s", err, out)
	}
	select {
	case request := <-requests:
		if request != "CONNECT api.msedgeservices.com:443" {
			t.Fatalf("unexpected proxy request %q", request)
		}
	default:
		t.Fatal("synthesis never reached the proxy")
	}
}
