package window

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kayiik/facet/internal/app/toolkit"
)

// reviewList is the tools list with scene3d_review, the direct local tool
// the 3D player review route runs, added to the fake facet's tools.
var reviewList = strings.Replace(fakeToolsList, `{"name":"output_review"`,
	`{"name":"scene3d_review","capability":"cached 3D player review","configured":true,"cost":{"currency":"USD","amount":0,"known":true},
  "dependencies":[{"name":"node","available":true,"path":"node","type":"binary","resolution":"satisfied"}],
  "may_charge":false,"network":false,"external_write":false},
 {"name":"output_review"`, 1)

// #132 App parity: the window route forwards inspect, preview, diff,
// frame_range, cancel and resume to the shared scene3d_review executor with
// the project and cache confined inside the named project, and reports the
// published file as a project media URL.
func TestScene3DReviewRouteForwardsOperationsAndReportsOutput(t *testing.T) {
	f := startProjects(t, reviewList)
	writeFile(t, filepath.Join(f.demo, "fixtures", "scene.json"), `{"schema_version":1}`)
	route := f.base + "/api/projects/demo/scene3d-review"

	if code, _, _ := do(t, "POST", route, strings.NewReader(`{"operation":"inspect"}`), nil); code != http.StatusUnauthorized {
		t.Fatalf("review route without token: %d, want 401", code)
	}

	// Preview with an explicit output path writes inside the project and
	// returns a media URL for it.
	code, out := jsonCall(t, "POST", route, map[string]any{
		"operation": "preview", "scene_path": "fixtures/scene.json",
		"output_path": "review/scene3d/preview.mp4", "shot_id": "shot-1",
		"settings": map[string]any{"width": 160, "height": 90},
	})
	if code != http.StatusOK || out["envelope"].(map[string]any)["ok"] != true {
		t.Fatalf("preview route: %d %v", code, out)
	}
	if got := get(out, "output", "file"); got != "review/scene3d/preview.mp4" {
		t.Fatalf("preview file = %v", got)
	}
	if got := get(out, "output", "url"); got != "/api/media/projects/demo/review/scene3d/preview.mp4" {
		t.Fatalf("preview url = %v", got)
	}
	if get(out, "output", "sha256") != "abc123" || get(out, "output", "status") != "completed" {
		t.Fatalf("preview output = %v", out["output"])
	}
	if b, err := os.ReadFile(filepath.Join(f.demo, "review", "scene3d", "preview.mp4")); err != nil || string(b) != "review bytes" {
		t.Fatalf("preview file = %q, %v", b, err)
	}
	runs := f.facet.runs("scene3d_review")
	if len(runs) != 1 {
		t.Fatalf("scene3d_review ran %d times, want 1", len(runs))
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(runs[0].args[4]), &sent); err != nil {
		t.Fatalf("forwarded request: %v", err)
	}
	canonicalDemo := canonical(t, f.demo)
	if sent["operation"] != "preview" || sent["project_dir"] != canonicalDemo ||
		sent["scene_path"] != filepath.Join(canonicalDemo, "fixtures", "scene.json") ||
		sent["cache_dir"] != filepath.Join(canonicalDemo, "review", "scene3d", "cache") ||
		sent["output_path"] != filepath.Join(canonicalDemo, "review", "scene3d", "preview.mp4") ||
		sent["shot_id"] != "shot-1" {
		t.Fatalf("forwarded preview request = %#v", sent)
	}

	// A preview without an output path generates one under review/scene3d.
	code, out = jsonCall(t, "POST", route, map[string]any{"operation": "preview", "scene_path": "fixtures/scene.json"})
	if code != http.StatusOK {
		t.Fatalf("generated preview: %d %v", code, out)
	}
	file, _ := get(out, "output", "file").(string)
	if !strings.HasPrefix(file, "review/scene3d/preview-") || !strings.HasSuffix(file, ".mp4") {
		t.Fatalf("generated preview file = %q", file)
	}
	if _, err := os.Stat(filepath.Join(f.demo, file)); err != nil {
		t.Fatalf("generated preview was not written: %v", err)
	}
	if got := get(out, "output", "url"); !strings.HasPrefix(got.(string), "/api/media/projects/demo/") {
		t.Fatalf("generated preview url = %v", got)
	}

	// Inspect and diff forward without output.
	for _, operation := range []string{"inspect", "diff"} {
		before := len(f.facet.runs("scene3d_review"))
		code, out = jsonCall(t, "POST", route, map[string]any{"operation": operation, "scene_path": "fixtures/scene.json"})
		if code != http.StatusOK || out["envelope"].(map[string]any)["ok"] != true {
			t.Fatalf("%s route: %d %v", operation, code, out)
		}
		if get(out, "output", "operation") != operation {
			t.Fatalf("%s outcome = %v", operation, out["output"])
		}
		runs := f.facet.runs("scene3d_review")
		if len(runs) != before+1 {
			t.Fatalf("%s did not run the tool", operation)
		}
	}

	// Frame-range jobs forward their range, chunk size, id and output.
	code, out = jsonCall(t, "POST", route, map[string]any{
		"operation": "frame_range", "scene_path": "fixtures/scene.json",
		"shot_id": "shot-1", "from_frame": 0, "to_frame": 3, "chunk_size": 2,
		"job_id": "job-1", "output_path": "review/scene3d/range.mp4",
	})
	if code != http.StatusOK || get(out, "output", "job_id") != "job-1" || get(out, "output", "file") != "review/scene3d/range.mp4" {
		t.Fatalf("frame_range route: %d %v", code, out)
	}
	runs = f.facet.runs("scene3d_review")
	if err := json.Unmarshal([]byte(runs[len(runs)-1].args[4]), &sent); err != nil {
		t.Fatal(err)
	}
	if sent["operation"] != "frame_range" || sent["from_frame"] != float64(0) || sent["to_frame"] != float64(3) ||
		sent["chunk_size"] != float64(2) || sent["job_id"] != "job-1" {
		t.Fatalf("forwarded frame_range request = %#v", sent)
	}

	// Cancel and resume use the shared job state under the project cache.
	code, out = jsonCall(t, "POST", route, map[string]any{"operation": "cancel", "job_id": "job-1"})
	if code != http.StatusOK || get(out, "output", "cancelled") != true || get(out, "output", "job_id") != "job-1" {
		t.Fatalf("cancel route: %d %v", code, out)
	}
	resumedFile := filepath.Join(canonical(t, f.demo), "review", "scene3d", "resumed.mp4")
	writeFile(t, filepath.Join(f.demo, "review", "scene3d", "cache", "jobs", "job-1.json"),
		`{"output_path":`+strconvQuote(t, resumedFile)+`}`)
	code, out = jsonCall(t, "POST", route, map[string]any{"operation": "resume", "job_id": "job-1"})
	if code != http.StatusOK || get(out, "output", "file") != "review/scene3d/resumed.mp4" ||
		get(out, "output", "url") != "/api/media/projects/demo/review/scene3d/resumed.mp4" {
		t.Fatalf("resume route: %d %v", code, out)
	}
	if _, err := os.Stat(resumedFile); err != nil {
		t.Fatalf("resumed output missing: %v", err)
	}

	// Paths outside the project and unsafe requests are refused as bad
	// requests before the executor runs.
	before := len(f.facet.runs("scene3d_review"))
	outside := f.outside
	for name, tc := range map[string]struct {
		body map[string]any
		want int
	}{
		"outside scene":  {map[string]any{"operation": "inspect", "scene_path": filepath.Join(outside, "secret.png")}, http.StatusForbidden},
		"outside output": {map[string]any{"operation": "preview", "scene_path": "fixtures/scene.json", "output_path": filepath.Join(outside, "out.mp4")}, http.StatusForbidden},
		"traversal":      {map[string]any{"operation": "preview", "scene_path": "../fixtures/scene.json", "output_path": "../out.mp4"}, http.StatusForbidden},
		"unknown op":     {map[string]any{"operation": "render", "scene_path": "fixtures/scene.json"}, http.StatusBadRequest},
		"cancel no job":  {map[string]any{"operation": "cancel"}, http.StatusBadRequest},
		"resume no job":  {map[string]any{"operation": "resume"}, http.StatusBadRequest},
	} {
		code, out := jsonCall(t, "POST", route, tc.body)
		if code != tc.want {
			t.Errorf("%s: %d %v, want %d", name, code, out, tc.want)
		}
	}
	if len(f.facet.runs("scene3d_review")) != before {
		t.Fatalf("unsafe requests reached the executor: %d -> %d", before, len(f.facet.runs("scene3d_review")))
	}
	if _, err := os.Stat(filepath.Join(outside, "out.mp4")); !os.IsNotExist(err) {
		t.Fatal("refused output was written outside the project")
	}
}

// #132 App parity: the project page ships real in-window controls for all six
// scene3d_review operations, and app.js sends each to the shared App route
// and replays a returned output URL through mediaSrc.
func TestScene3DReviewWindowExposesControlsAndWiresOperations(t *testing.T) {
	f := startProjects(t, reviewList)
	code, _, html := do(t, "GET", f.base+"/", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("GET /: %d", code)
	}
	page := string(html)
	for _, want := range []string{
		`id="scene3d-review"`, `id="s3d-form"`, `id="s3d-scene"`, `id="s3d-shot"`,
		`id="s3d-seed"`, `id="s3d-output"`, `id="s3d-job"`, `id="s3d-from"`, `id="s3d-to"`,
		`id="s3d-chunk"`, `id="s3d-width"`, `id="s3d-height"`, `id="s3d-team-color"`,
		`id="s3d-inspect"`, `id="s3d-preview"`, `id="s3d-diff"`, `id="s3d-range"`,
		`id="s3d-cancel"`, `id="s3d-resume"`, `id="s3d-video"`, `id="s3d-components"`,
		`id="s3d-jobs"`, `id="s3d-result"`, `id="s3d-error"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html missing %s", want)
		}
	}
	if strings.Contains(page, "onclick=") {
		t.Error("index.html has an inline handler; the App CSP allows only script-src 'self'")
	}
	code, _, js := do(t, "GET", f.base+"/app.js", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("GET /app.js: %d", code)
	}
	script := string(js)
	for _, want := range []string{
		`/scene3d-review`, `"inspect"`, `"preview"`, `"diff"`, `"frame_range"`, `"cancel"`, `"resume"`,
		`s3d-json`, `mediaSrc(output.url)`, `renderScene3DResponse`, `runScene3DAction`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js missing %q", want)
		}
	}
}

// #132 App parity: a named tool refusal (for example camera framing on
// released scene-player@0.2.0) reaches the window as the shared error
// envelope with HTTP 200 so the page can show it, not as a transport error.
func TestScene3DReviewRouteSurfacesNamedRefusalEnvelope(t *testing.T) {
	f := startProjects(t, reviewList)
	writeFile(t, filepath.Join(f.demo, "fixtures", "scene.json"), `{"schema_version":1}`)
	f.facet.mu.Lock()
	f.facet.forcedError = map[string]*toolkit.ToolError{
		"scene3d_review": {
			Code: "dependency_missing",
			Message: "shot \"shot-1\" asks camera \"cam-a\" for explicit framing, but the installed " +
				"scene-player@0.2.0 recipe lacks the cuts/lens director props needed to honor it; " +
				"camera framing requires scene-player@0.3.0 (candidate recipes PR #18)",
			Details: map[string]any{
				"feature": "camera_framing", "refusal": "camera_framing_requires_scene_player_0.3.0",
				"installed_engine": "scene-player@0.2.0", "required_engine": "scene-player@0.3.0",
			},
		},
	}
	f.facet.mu.Unlock()
	code, out := jsonCall(t, "POST", f.base+"/api/projects/demo/scene3d-review", map[string]any{
		"operation": "preview", "scene_path": "fixtures/scene.json", "output_path": "review/refused.mp4",
	})
	if code != http.StatusOK {
		t.Fatalf("refusal status = %d, want 200 envelope: %v", code, out)
	}
	envelope, _ := out["envelope"].(map[string]any)
	if envelope["ok"] != false {
		t.Fatalf("refusal envelope ok = %v, want false", envelope["ok"])
	}
	errObj, _ := envelope["error"].(map[string]any)
	if errObj["code"] != "dependency_missing" {
		t.Fatalf("refusal code = %v", errObj["code"])
	}
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "scene-player@0.2.0") || !strings.Contains(msg, "scene-player@0.3.0") {
		t.Fatalf("refusal message = %q", msg)
	}
	_, hasOutput := out["output"]
	if hasOutput {
		t.Fatalf("refusal unexpectedly reported output: %v", out["output"])
	}
	if _, err := os.Stat(filepath.Join(f.demo, "review", "refused.mp4")); !os.IsNotExist(err) {
		t.Fatal("refused App preview wrote an output")
	}
}

func strconvQuote(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
