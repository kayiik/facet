package journeys

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kayiik/facet/internal/app/toolkit"
)

func scene3dReviewProject(t *testing.T) (project, scene string) {
	t.Helper()
	project = t.TempDir()
	scene = filepath.Join(project, "fixtures", "scene.json")
	mustWriteTestFile(t, scene, `{"schema_version":1}`)
	return project, scene
}

type sentScene3DReview struct {
	Operation      string            `json:"operation"`
	ScenePath      string            `json:"scene_path"`
	ProjectDir     string            `json:"project_dir"`
	CacheDir       string            `json:"cache_dir"`
	EngineVersion  string            `json:"engine_version"`
	Seed           string            `json:"seed"`
	Settings       map[string]any    `json:"settings"`
	TeamColors     map[string]string `json:"team_colors"`
	SoundSettings  map[string]any    `json:"sound_settings"`
	ShotID         string            `json:"shot_id"`
	OutputPath     string            `json:"output_path"`
	FromFrame      *int              `json:"from_frame"`
	ToFrame        *int              `json:"to_frame"`
	JobID          string            `json:"job_id"`
	ChunkSize      int               `json:"chunk_size"`
	TimeoutSeconds int               `json:"timeout_seconds"`
}

// #132 App parity: every operation the CLI and MCP expose through the shared
// scene3d_review executor is forwarded intact by the App journey, with the
// cache and any requested output confined to the project.
func TestScene3DReviewForwardsOperationsAndConfinesPaths(t *testing.T) {
	project, scene := scene3dReviewProject(t)
	canonicalProject := mustCanonical(t, project)
	canonicalScene := mustCanonical(t, scene)
	sent := []sentScene3DReview{}
	previous := runTool
	runTool = func(_ context.Context, dir, tool string, data []byte) (toolkit.Envelope, error) {
		if tool != "scene3d_review" {
			t.Fatalf("ran tool %q, want scene3d_review", tool)
		}
		if dir != canonicalProject {
			t.Fatalf("ran in %q, want %q", dir, canonicalProject)
		}
		var req sentScene3DReview
		if err := json.Unmarshal(data, &req); err != nil {
			t.Fatalf("scene3d_review request is not JSON: %v", err)
		}
		sent = append(sent, req)
		result := map[string]any{"operation": req.Operation, "status": "completed"}
		if req.Operation == "preview" || req.Operation == "frame_range" || req.Operation == "resume" {
			result["output"] = req.OutputPath
			result["output_sha256"] = "abc123"
		}
		if req.Operation == "frame_range" || req.Operation == "resume" {
			result["job_id"] = "job-1"
		}
		if req.Operation == "resume" {
			result["resumed"] = true
		}
		if req.Operation == "cancel" {
			result["cancel_requested"] = true
		}
		raw, _ := json.Marshal(result)
		return toolkit.Envelope{OK: true, Tool: tool, Operation: "run", Result: raw, Warnings: []string{}}, nil
	}
	t.Cleanup(func() { runTool = previous })

	from, to := 2, 5
	req := Scene3DReviewRequest{
		Operation: "preview", ScenePath: "fixtures/scene.json",
		EngineVersion: "scene-player@1.2.3", Seed: "seed-7",
		Settings: map[string]any{"width": 320, "height": 180}, TeamColors: map[string]string{"hero": "#ff0000"},
		SoundSettings: map[string]any{"gain_db": -3.0}, ShotID: "shot-1",
		OutputPath: "renders/preview.mp4", TimeoutSeconds: 90,
	}
	outcome, envelope, err := Scene3DReview(context.Background(), project, req)
	if err != nil || !envelope.OK || outcome == nil {
		t.Fatalf("preview = %#v, %#v, %v", outcome, envelope, err)
	}
	if outcome.File != "renders/preview.mp4" || outcome.SHA256 != "abc123" || outcome.Status != "completed" {
		t.Fatalf("preview outcome = %#v", outcome)
	}
	got := sent[0]
	if got.Operation != "preview" || got.ScenePath != canonicalScene || got.ProjectDir != canonicalProject ||
		got.OutputPath != filepath.Join(canonicalProject, "renders", "preview.mp4") ||
		got.CacheDir != filepath.Join(canonicalProject, "review", "scene3d", "cache") ||
		got.EngineVersion != "scene-player@1.2.3" || got.Seed != "seed-7" || got.ShotID != "shot-1" ||
		got.TeamColors["hero"] != "#ff0000" || got.TimeoutSeconds != 90 {
		t.Fatalf("preview forwarded = %#v", got)
	}
	if got.Settings["width"] != float64(320) || got.SoundSettings["gain_db"] != -3.0 {
		t.Fatalf("preview settings = %#v / %#v", got.Settings, got.SoundSettings)
	}

	// A generated output name lands under review/scene3d inside the project.
	req = Scene3DReviewRequest{Operation: "preview", ScenePath: scene}
	outcome, envelope, err = Scene3DReview(context.Background(), project, req)
	if err != nil || !envelope.OK || outcome.File == "" {
		t.Fatalf("default preview = %#v, %#v, %v", outcome, envelope, err)
	}
	if !strings.HasPrefix(outcome.File, "review/scene3d/preview-") || !strings.HasSuffix(outcome.File, ".mp4") {
		t.Fatalf("default preview file = %q", outcome.File)
	}

	// Each of the remaining operations reaches the same executor.
	cases := []struct {
		req  Scene3DReviewRequest
		op   string
		want func(t *testing.T, req sentScene3DReview)
	}{
		{
			req: Scene3DReviewRequest{Operation: "inspect", ScenePath: scene},
			op:  "inspect",
			want: func(t *testing.T, req sentScene3DReview) {
				if req.OutputPath != "" {
					t.Errorf("inspect carried output_path %q", req.OutputPath)
				}
			},
		},
		{
			req: Scene3DReviewRequest{Operation: "diff", ScenePath: scene, ShotID: "shot-1"},
			op:  "diff",
			want: func(t *testing.T, req sentScene3DReview) {
				if req.ShotID != "shot-1" || req.OutputPath != "" {
					t.Errorf("diff request = %#v", req)
				}
			},
		},
		{
			req: Scene3DReviewRequest{Operation: "frame_range", ScenePath: scene, ShotID: "shot-1",
				FromFrame: &from, ToFrame: &to, JobID: "job-1", ChunkSize: 2, OutputPath: "renders/range.mp4"},
			op: "frame_range",
			want: func(t *testing.T, req sentScene3DReview) {
				if req.FromFrame == nil || *req.FromFrame != 2 || req.ToFrame == nil || *req.ToFrame != 5 ||
					req.ChunkSize != 2 || req.JobID != "job-1" ||
					req.OutputPath != filepath.Join(canonicalProject, "renders", "range.mp4") {
					t.Errorf("frame_range request = %#v", req)
				}
			},
		},
		{
			req: Scene3DReviewRequest{Operation: "cancel", JobID: "job-1"},
			op:  "cancel",
			want: func(t *testing.T, req sentScene3DReview) {
				if req.JobID != "job-1" || req.ScenePath != "" || req.OutputPath != "" {
					t.Errorf("cancel request = %#v", req)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.op, func(t *testing.T) {
			before := len(sent)
			outcome, envelope, err := Scene3DReview(context.Background(), project, tc.req)
			if err != nil || !envelope.OK || outcome == nil {
				t.Fatalf("%s = %#v, %#v, %v", tc.op, outcome, envelope, err)
			}
			if outcome.Operation != tc.op || len(sent) != before+1 || sent[before].Operation != tc.op {
				t.Fatalf("%s forwarded %#v", tc.op, sent)
			}
			tc.want(t, sent[before])
		})
	}

	// Resume reads the recorded job output and refuses one edited to point
	// outside the project before the executor runs; an in-project job is
	// forwarded.
	jobDir := filepath.Join(canonicalProject, "review", "scene3d", "cache", "jobs")
	mustWriteTestFile(t, filepath.Join(jobDir, "job-1.json"), `{"output_path":"`+filepath.Join(canonicalProject, "renders", "range.mp4")+`"}`)
	before := len(sent)
	outcome, envelope, err = Scene3DReview(context.Background(), project, Scene3DReviewRequest{Operation: "resume", JobID: "job-1"})
	if err != nil || !envelope.OK || outcome == nil || len(sent) != before+1 {
		t.Fatalf("resume = %#v, %#v, %v", outcome, envelope, err)
	}
	if sent[before].Operation != "resume" || sent[before].JobID != "job-1" || sent[before].CacheDir == "" {
		t.Fatalf("resume forwarded = %#v", sent[before])
	}
	outside := t.TempDir()
	mustWriteTestFile(t, filepath.Join(jobDir, "job-outside.json"),
		`{"output_path":`+mustJSONString(t, filepath.Join(outside, "escape.mp4"))+`}`)
	before = len(sent)
	if _, _, err := Scene3DReview(context.Background(), project, Scene3DReviewRequest{Operation: "resume", JobID: "job-outside"}); !errors.Is(err, ErrOutsideProject) {
		t.Fatalf("resume outside output error = %v, want ErrOutsideProject", err)
	}
	if len(sent) != before {
		t.Fatal("resume with outside output reached the executor")
	}
}

func mustJSONString(t *testing.T, value string) string {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestScene3DReviewRefusesUnsafeRequestsBeforeRunningTheTool(t *testing.T) {
	project, scene := scene3dReviewProject(t)
	outside := t.TempDir()
	mustWriteTestFile(t, filepath.Join(outside, "scene.json"), `{}`)
	calls := stubTool(t, passingEnvelope())

	for name, tc := range map[string]struct {
		req  Scene3DReviewRequest
		want error
	}{
		"missing operation": {Scene3DReviewRequest{ScenePath: scene}, ErrInvalidRequest},
		"unknown operation": {Scene3DReviewRequest{Operation: "export", ScenePath: scene}, ErrInvalidRequest},
		"outside scene":     {Scene3DReviewRequest{Operation: "inspect", ScenePath: filepath.Join(outside, "scene.json")}, ErrOutsideProject},
		"traversal scene":   {Scene3DReviewRequest{Operation: "inspect", ScenePath: "../scene.json"}, ErrOutsideProject},
		"missing scene":     {Scene3DReviewRequest{Operation: "inspect", ScenePath: "fixtures/missing.json"}, ErrNotFound},
		"outside output":    {Scene3DReviewRequest{Operation: "preview", ScenePath: scene, OutputPath: filepath.Join(outside, "out.mp4")}, ErrOutsideProject},
		"traversal output":  {Scene3DReviewRequest{Operation: "preview", ScenePath: scene, OutputPath: "../out.mp4"}, ErrOutsideProject},
		"cancel without id": {Scene3DReviewRequest{Operation: "cancel"}, ErrInvalidRequest},
		"resume without id": {Scene3DReviewRequest{Operation: "resume"}, ErrInvalidRequest},
		"resume unsafe id":  {Scene3DReviewRequest{Operation: "resume", JobID: "../job"}, nil},
		"output directory":  {Scene3DReviewRequest{Operation: "preview", ScenePath: scene, OutputPath: "fixtures"}, ErrInvalidRequest},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := Scene3DReview(context.Background(), project, tc.req)
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Fatalf("error = %v, want %v", err, tc.want)
				}
			} else if err != nil {
				// Unsafe job ids are forwarded to the executor, which
				// refuses them; the journey itself must not open a path.
				t.Fatalf("error = %v, want forwarded refusal", err)
			}
		})
	}
	if len(*calls) != 1 || (*calls)[0].data == nil {
		// Only the unsafe job id case reaches runTool; the stub returns a
		// passing envelope here, so it is expected to be the single call.
		t.Fatalf("tool calls = %d", len(*calls))
	}
	for _, call := range *calls {
		if strings.Contains(string(call.data), outside) {
			t.Fatalf("unsafe path reached the tool: %s", call.data)
		}
	}
}

func TestScene3DReviewReturnsToolFailureInTheEnvelope(t *testing.T) {
	project, scene := scene3dReviewProject(t)
	failed := toolkit.Envelope{OK: false, Tool: "scene3d_review", Operation: "run",
		Error: &toolkit.ToolError{Code: "tool_failed", Message: "render failed"}, Warnings: []string{}}
	stubTool(t, failed)
	outcome, envelope, err := Scene3DReview(context.Background(), project, Scene3DReviewRequest{Operation: "preview", ScenePath: scene})
	if err != nil {
		t.Fatalf("tool failure reported as a request error: %v", err)
	}
	if outcome != nil || envelope.OK || envelope.Error == nil || envelope.Error.Code != "tool_failed" {
		t.Fatalf("tool failure = %#v %#v", outcome, envelope)
	}
}

func TestScene3DReviewRefusesOutputSymlink(t *testing.T) {
	project, scene := scene3dReviewProject(t)
	outside := t.TempDir()
	target := filepath.Join(outside, "escape.mp4")
	mustWriteTestFile(t, target, "outside")
	link := filepath.Join(project, "preview.mp4")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	calls := stubTool(t, passingEnvelope())
	if _, _, err := Scene3DReview(context.Background(), project,
		Scene3DReviewRequest{Operation: "preview", ScenePath: scene, OutputPath: "preview.mp4"}); !errors.Is(err, ErrOutsideProject) {
		t.Fatalf("symlink output error = %v, want ErrOutsideProject", err)
	}
	if len(*calls) != 0 {
		t.Fatal("symlink output reached the executor")
	}
}
