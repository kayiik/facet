package toolbox

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Regression tests for facet#120: adaptive scene selection alongside the
// explicit threshold, shared between scene_detect and reference_analyze,
// with confidence, frame times, keyframes, accent colours and editable
// annotations. The football reference is private and never committed;
// the football-shape control below is a shareable synthetic equivalent
// with cuts at the same frame numbers (109, 704, 864).

func sceneDetectResult(t *testing.T, path, method string) map[string]any {
	t.Helper()
	req, _ := json.Marshal(map[string]any{
		"input_path": path, "method": method,
		"threshold": 0.3, "min_scene_length_seconds": 0.5,
	})
	res, _, err := doSceneDetect("run", req)
	if err != nil {
		t.Fatalf("scene_detect %s %s: %v", method, path, err)
	}
	return res.(map[string]any)
}

func cutFrames(res map[string]any) []int {
	frames := []int{}
	for _, c := range res["cuts"].([]map[string]any) {
		frames = append(frames, c["frame"].(int))
	}
	return frames
}

func lavfiClip(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	ffmpeg(t, append([]string{"-v", "error", "-y"}, append(args, path)...)...)
	return path
}

func TestSceneDetectAdaptiveControls(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()

	flash := lavfiClip(t, dir, "flash.mp4",
		"-f", "lavfi", "-i", "color=c=red:s=64x64:r=10:d=3",
		"-vf", "drawbox=x=0:y=0:w=64:h=64:color=white:t=fill:enable='eq(n,15)'",
		"-c:v", "libx264", "-pix_fmt", "yuv420p")
	dark := lavfiClip(t, dir, "dark.mp4",
		"-f", "lavfi", "-i", "color=c=0x0a0a2e:s=64x64:r=10:d=1.5",
		"-f", "lavfi", "-i", "color=c=0x2e0a0a:s=64x64:r=10:d=1.5",
		"-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0[v]",
		"-map", "[v]", "-c:v", "libx264", "-pix_fmt", "yuv420p")
	pan := lavfiClip(t, dir, "pan.mp4",
		"-f", "lavfi", "-i", "smptebars=s=1280x720:r=30:d=3",
		"-vf", "crop=320:180:x='(in_w-320)*t/1.5':y=270",
		"-c:v", "libx264", "-pix_fmt", "yuv420p")
	continuous := lavfiClip(t, dir, "continuous.mp4",
		"-f", "lavfi", "-i", "testsrc2=s=160x90:r=30:d=3",
		"-c:v", "libx264", "-pix_fmt", "yuv420p")

	// Zero false cuts in adaptive mode on flash, fast pan and a
	// continuous take.
	for name, path := range map[string]string{"flash": flash, "pan": pan, "continuous": continuous} {
		res := sceneDetectResult(t, path, "adaptive")
		if got := cutFrames(res); len(got) != 0 {
			t.Errorf("adaptive %s: cuts at frames %v, want none", name, got)
		}
		if res["scene_count"].(int) != 1 {
			t.Errorf("adaptive %s: scene_count = %v, want 1", name, res["scene_count"])
		}
	}

	// Controlled difference, both directions: the explicit threshold
	// cuts on the flash and misses the dark edit; adaptive does the
	// opposite.
	if got := cutFrames(sceneDetectResult(t, flash, "threshold")); len(got) != 1 || got[0] != 15 {
		t.Errorf("threshold flash: cuts at %v, want [15]", got)
	}
	if got := cutFrames(sceneDetectResult(t, dark, "threshold")); len(got) != 0 {
		t.Errorf("threshold dark edit: cuts at %v, want none (score under 0.3)", got)
	}
	darkRes := sceneDetectResult(t, dark, "adaptive")
	if got := cutFrames(darkRes); len(got) != 1 || math.Abs(float64(got[0]-15)) > 1 {
		t.Errorf("adaptive dark edit: cuts at %v, want [15±1]", got)
	}
	if conf := darkRes["cuts"].([]map[string]any)[0]["confidence"].(float64); conf <= 0.5 || conf > 1 {
		t.Errorf("adaptive dark edit confidence = %v, want (0.5, 1]", conf)
	}
}

// The acceptance shape on a shareable synthetic equivalent: moving
// pitch, cut to dark stands, cut back to a different pitch, with cuts
// at frames 109, 704 and 864 at 25 fps.
func TestSceneDetectFootballShape(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	clip := lavfiClip(t, dir, "football-shape.mp4",
		"-f", "lavfi", "-i", "color=c=0x1a7a1a:s=160x90:r=25:d=4.36",
		"-f", "lavfi", "-i", "color=c=0x14141e:s=160x90:r=25:d=23.8",
		"-f", "lavfi", "-i", "color=c=0x2a9a2a:s=160x90:r=25:d=6.4",
		"-f", "lavfi", "-i", "color=c=0x101828:s=160x90:r=25:d=3",
		"-filter_complex",
		"[0:v]drawgrid=w=20:h=90:t=2:c=white@0.5,scroll=h=0.02[v0];"+
			"[1:v]noise=alls=12:allf=t[v1];"+
			"[2:v]drawgrid=w=20:h=90:t=2:c=white@0.5,scroll=h=-0.03[v2];"+
			"[3:v]noise=alls=8:allf=t[v3];"+
			"[v0][v1][v2][v3]concat=n=4:v=1:a=0[v]",
		"-map", "[v]", "-c:v", "libx264", "-pix_fmt", "yuv420p")

	for _, method := range []string{"adaptive", "threshold"} {
		got := cutFrames(sceneDetectResult(t, clip, method))
		want := []int{109, 704, 864}
		if len(got) != len(want) {
			t.Fatalf("%s football-shape: cuts at %v, want %v", method, got, want)
		}
		for i := range want {
			if math.Abs(float64(got[i]-want[i])) > 1 {
				t.Errorf("%s football-shape: cut %d at frame %d, want %d±1", method, i, got[i], want[i])
			}
		}
	}
}

func TestSceneDetectLandmarks(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	clip := lavfiClip(t, dir, "cuts.mp4",
		"-f", "lavfi", "-i", "color=c=red:s=64x64:r=10:d=1",
		"-f", "lavfi", "-i", "color=c=white:s=64x64:r=10:d=1",
		"-f", "lavfi", "-i", "color=c=blue:s=64x64:r=10:d=1",
		"-filter_complex", "[0:v][1:v][2:v]concat=n=3:v=1:a=0[v]",
		"-map", "[v]", "-c:v", "libx264", "-pix_fmt", "yuv420p")

	res := sceneDetectResult(t, clip, "adaptive")
	if res["mode"] != "adaptive" || res["method"] != "ffmpeg" {
		t.Fatalf("mode/method = %v/%v", res["mode"], res["method"])
	}
	scenes := res["scenes"].([]map[string]any)
	if len(scenes) != 3 {
		t.Fatalf("scenes = %v, want 3", scenes)
	}
	first := scenes[0]
	if first["start_frame"].(int) != 0 || first["end_frame"].(int) != 10 {
		t.Errorf("first scene frames = %v..%v, want 0..10", first["start_frame"], first["end_frame"])
	}
	if _, ok := first["cut"]; ok {
		t.Errorf("first scene must not carry a cut: %v", first["cut"])
	}
	second := scenes[1]
	cut := second["cut"].(map[string]any)
	if cut["frame"].(int) != 10 || math.Abs(cut["time_seconds"].(float64)-1) > 0.05 {
		t.Errorf("second scene cut = %v, want frame 10 at 1s", cut)
	}
	if conf := cut["confidence"].(float64); conf <= 0.5 || conf > 1 {
		t.Errorf("cut confidence = %v, want (0.5, 1]", conf)
	}
	keyframe := second["keyframe"].(map[string]any)
	if kf := keyframe["frame"].(int); kf < 10 || kf >= 20 {
		t.Errorf("keyframe frame = %d, want inside [10,20)", kf)
	}
	colours := second["accent_colours"].([]string)
	if len(colours) == 0 || colours[0] != "#f0f0f0" {
		t.Errorf("white scene accent colours = %v, want #f0f0f0 first", colours)
	}
	annotations := second["annotations"].([]map[string]any)
	if len(annotations) != 2 {
		t.Fatalf("annotations = %v, want subject + contact", annotations)
	}
	kinds := map[string]bool{}
	for _, a := range annotations {
		kinds[a["kind"].(string)] = true
		if a["editable"] != true || a["source"] != "template" {
			t.Errorf("annotation must be an editable template: %v", a)
		}
		if a["start_frame"].(int) != 10 || a["end_frame"].(int) != 20 {
			t.Errorf("annotation range = %v..%v, want 10..20", a["start_frame"], a["end_frame"])
		}
	}
	if !kinds["subject"] || !kinds["contact"] {
		t.Errorf("annotation kinds = %v, want subject and contact", kinds)
	}
	// The whole result round-trips through JSON unchanged in shape.
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip map[string]any
	if err := json.Unmarshal(data, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if roundTrip["scene_count"].(float64) != 3 {
		t.Errorf("round-tripped scene_count = %v", roundTrip["scene_count"])
	}
}

// reference_analyze shares the scene core: its brief carries the same
// cuts scene_detect reports, plus the scene landmarks.
func TestReferenceAnalyzeSharesSceneLogic(t *testing.T) {
	requireFFmpeg(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available")
	}
	dir := t.TempDir()
	clip := lavfiClip(t, dir, "cuts.mp4",
		"-f", "lavfi", "-i", "color=c=red:s=64x64:r=10:d=1",
		"-f", "lavfi", "-i", "color=c=white:s=64x64:r=10:d=1",
		"-f", "lavfi", "-i", "color=c=blue:s=64x64:r=10:d=1",
		"-filter_complex", "[0:v][1:v][2:v]concat=n=3:v=1:a=0[v]",
		"-map", "[v]", "-c:v", "libx264", "-pix_fmt", "yuv420p")

	outDir := filepath.Join(dir, "reference")
	req, _ := json.Marshal(map[string]any{"input": clip, "output_dir": outDir})
	if _, _, err := referenceAnalyze(context.Background(), "run", req); err != nil {
		t.Fatalf("reference_analyze: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(outDir, "reference-brief.json"))
	if err != nil {
		t.Fatal(err)
	}
	var brief struct {
		SceneCuts []float64        `json:"scene_cuts"`
		Scenes    []map[string]any `json:"scenes"`
		SceneMode string           `json:"scene_mode"`
	}
	if err := json.Unmarshal(data, &brief); err != nil {
		t.Fatal(err)
	}
	if len(brief.SceneCuts) != 2 || math.Abs(brief.SceneCuts[0]-1) > 0.05 || math.Abs(brief.SceneCuts[1]-2) > 0.05 {
		t.Errorf("brief scene_cuts = %v, want [1 2]", brief.SceneCuts)
	}
	if len(brief.Scenes) != 3 || brief.SceneMode != "threshold" {
		t.Errorf("brief scenes/mode = %d/%q, want 3/threshold", len(brief.Scenes), brief.SceneMode)
	}
	if _, ok := brief.Scenes[1]["keyframe"]; !ok {
		t.Errorf("brief scene landmarks missing keyframe: %v", brief.Scenes[1])
	}
}

func TestSelectAdaptiveCutsBusyBaseline(t *testing.T) {
	// A busy continuous take: scores around 0.05 with no outlier must
	// not cut, while a 0.5 spike in the same footage must.
	var scores []frameScore
	for i := 0; i < 250; i++ {
		s := 0.04 + 0.02*math.Sin(float64(i))
		if i == 150 {
			s = 0.5
		}
		scores = append(scores, frameScore{Frame: i, Time: float64(i) / 25, Score: s})
	}
	cuts := selectAdaptiveCuts(scores)
	if len(cuts) != 1 || cuts[0].Frame != 150 {
		t.Fatalf("adaptive cuts = %v, want only frame 150", cuts)
	}
	if got := selectThresholdCuts(scores, 0.3); len(got) != 1 || got[0].Frame != 150 {
		t.Fatalf("threshold cuts = %v, want only frame 150", got)
	}
}
