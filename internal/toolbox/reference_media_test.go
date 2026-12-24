package toolbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func captureFixture(t *testing.T) string {
	t.Helper()
	browser := BrowserExecutable()
	if browser == "" {
		t.Skip("Chrome is unavailable")
	}
	if runtime.GOOS == "linux" {
		// Some Linux test containers disable user namespaces. This wrapper is confined to the loopback fixture.
		wrapper := filepath.Join(t.TempDir(), "fixture-chrome")
		cmd := "#!/bin/sh\nexec '" + strings.ReplaceAll(browser, "'", "'\"'\"'") + "' --no-sandbox \"$@\"\n"
		if err := os.WriteFile(wrapper, []byte(cmd), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("REMOTION_BROWSER_EXECUTABLE", wrapper)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><body style="height:150vh;background:red"><button onclick="document.body.style.background='blue'">Change</button></body>`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestPageCaptureActions(t *testing.T) {
	u := captureFixture(t)
	dir := t.TempDir()
	request := map[string]any{"url": u, "width": 160, "height": 96}
	capture := func(name string) []byte {
		t.Helper()
		request["output_path"] = filepath.Join(dir, name)
		data, _ := json.Marshal(request)
		env := RunContext(context.Background(), "page_capture", data)
		if !env.OK {
			t.Fatalf("capture: %+v", env.Error)
		}
		out, err := os.ReadFile(request["output_path"].(string))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := capture("before.png")
	request["actions"] = []map[string]any{{"type": "click", "selector": "button"}, {"type": "scroll", "y": 30, "wait_ms": 100}}
	after := capture("after.png")
	if !bytes.HasPrefix(after, []byte("\x89PNG")) || sha256.Sum256(before) == sha256.Sum256(after) {
		t.Fatal("scripted page did not change")
	}
	requireFFmpeg(t)
	request["format"] = "webm"
	video := capture("page.webm")
	if !bytes.HasPrefix(video, []byte{0x1a, 0x45, 0xdf, 0xa3}) {
		t.Fatal("expected a WebM recording")
	}
}

type loopbackSoundTransport struct{ endpoint *url.URL }

func (l loopbackSoundTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "freesound.org" && r.URL.Host != "cdn.freesound.org" {
		return nil, fmt.Errorf("unexpected host")
	}
	req := r.Clone(r.Context())
	req.URL.Scheme, req.URL.Host = l.endpoint.Scheme, l.endpoint.Host
	return (&http.Transport{DisableKeepAlives: true}).RoundTrip(req)
}

func TestFreesoundLicensedDownloads(t *testing.T) {
	t.Setenv("FREESOUND_API_KEY", "offline")
	var downloads int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/apiv2/search/" {
			if r.Header.Get("Authorization") != "Token offline" || r.URL.Query().Get("query") != "click" {
				t.Error("missing search authentication or query")
			}
			results := []map[string]any{}
			for i, license := range []string{"https://creativecommons.org/licenses/by-nc/4.0/", "https://creativecommons.org/licenses/by/4.0/", "https://creativecommons.org/publicdomain/zero/1.0/"} {
				results = append(results, map[string]any{"id": i + 1, "name": "click", "username": "Ada", "license": license, "url": "https://freesound.org/s/2/", "previews": map[string]any{"preview-hq-mp3": fmt.Sprintf("https://cdn.freesound.org/%d.mp3", i+1)}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
			return
		}
		downloads++
		if r.Header.Get("Authorization") != "" || r.URL.Path != "/2.mp3" {
			t.Errorf("unexpected preview request: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte("ID3fixture"))
	}))
	defer srv.Close()
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	endpoint, _ := url.Parse(srv.URL)
	http.DefaultTransport = loopbackSoundTransport{endpoint}
	output := filepath.Join(t.TempDir(), "sample.mp3")
	data, _ := json.Marshal(map[string]any{"query": "click", "output_path": output})
	env := RunContext(context.Background(), "sfx_search", data)
	if !env.OK || len(env.Artifacts) != 2 || downloads != 1 {
		t.Fatalf("search: %+v", env)
	}
	var credit soundCredit
	b, err := os.ReadFile(output + ".attribution.json")
	if err != nil || json.Unmarshal(b, &credit) != nil || credit.ID != 2 || credit.Author != "Ada" || !allowedSoundLicense(credit.License) {
		t.Fatalf("credit: %s %v", b, err)
	}
}

func TestMediaRequestControls(t *testing.T) {
	for _, tc := range []struct{ tool, req string }{{"page_capture", `{"url":"file:///etc/passwd"}`}, {"page_capture", `{"url":"http://localhost","actions":[{"type":"script"}]}`}, {"sfx_generate", `{"kind":"typo"}`}, {"sfx_generate", `{"kind":"chime","duration_seconds":-1}`}, {"reference_analyze", `{"input":"absent.mp4"}`}, {"sfx_search", `{"query":" "}`}} {
		env := EstimateContext(context.Background(), tc.tool, []byte(tc.req))
		if env.OK {
			t.Errorf("%s accepted %s", tc.tool, tc.req)
		}
	}
}
