package window

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func strconvQuote(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
