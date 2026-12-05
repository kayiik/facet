package toolbox

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestObjectiveReviewPairedControls(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is required")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is required")
	}
	dir := t.TempDir()
	makeClip := func(name, video, audio string, filters ...string) string {
		t.Helper()
		output := filepath.Join(dir, name+".mp4")
		args := []string{"-v", "error", "-f", "lavfi", "-i", video, "-f", "lavfi", "-i", audio}
		args = append(args, filters...)
		args = append(args, "-c:v", "libx264", "-threads", "1", "-pix_fmt", "yuv420p", "-c:a", "aac", output)
		if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", name, err, out)
		}
		return output
	}
	const motion = "testsrc2=s=144x256:r=20:d=4"
	const music = "aevalsrc=0.25*sin(2*PI*440*t)*gte(t\\,1):s=48000:d=4"
	good := makeClip("good", motion, music)
	blank := makeClip("blank", motion, music, "-vf", "drawbox=c=black:t=fill:enable='eq(n,0)'")
	frozen := makeClip("frozen", motion, music, "-vf", "trim=duration=0.8,tpad=stop_mode=clone:stop_duration=3.2")
	silent := makeClip("silent", motion, "anullsrc=r=48000:cl=mono:d=4")
	loud := makeClip("loud", motion, "aevalsrc=sin(2*PI*440*t):s=48000:d=4")
	shortAudio := makeClip("short-audio", motion, "sine=d=3")
	block := reviewText{Text: "read this title", Start: .1, RevealEnd: .2, End: 1.2, X: 10, Y: 50, Width: 70, Height: 20, FontSize: 12}
	base := objectiveReview{Text: []reviewText{block}, AudioCues: []float64{1}, DeliveredFile: good}
	for _, tc := range []struct {
		name, input, failedGate string
		change                  func(*objectiveReview)
	}{
		{name: "all gates pass", input: good},
		{"reading time", good, "reading_time", func(r *objectiveReview) { r.Text[0].End = .4 }},
		{"social overlays", good, "safe_zones_9x16", func(r *objectiveReview) { r.Text[0].Y = 230 }},
		{"layout overlap", good, "layout_hygiene", func(r *objectiveReview) { r.Text = append(r.Text, block) }},
		{"blank poster", blank, "dead_air_and_poster", func(r *objectiveReview) { r.DeliveredFile = blank }},
		{"frozen tail", frozen, "dead_air_and_poster", func(r *objectiveReview) { r.DeliveredFile = frozen }},
		{"silent audio", silent, "audio_loudness_and_sync", func(r *objectiveReview) { r.DeliveredFile = silent }},
		{"clipped audio", loud, "audio_loudness_and_sync", func(r *objectiveReview) { r.DeliveredFile = loud }},
		{"duration mismatch", shortAudio, "audio_loudness_and_sync", func(r *objectiveReview) { r.DeliveredFile = shortAudio }},
		{"late attack", good, "audio_loudness_and_sync", func(r *objectiveReview) { r.AudioCues = []float64{.95} }},
		{"different delivery", good, "byte_chain", func(r *objectiveReview) { r.DeliveredFile = blank }},
		{"social warning", good, "safe_zones_9x16", func(r *objectiveReview) { r.Text[0].Y = 220; r.Text[0].Height = 12; r.SafeZones = "warn" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objective := base
			objective.Text = []reviewText{block}
			if tc.change != nil {
				tc.change(&objective)
			}
			data, err := json.Marshal(reviewRequest{Input: tc.input, EvidenceDir: t.TempDir(), Objective: &objective})
			if err != nil {
				t.Fatal(err)
			}
			value, warnings, err := doOutputReviewContext(context.Background(), "run", data)
			if err != nil {
				t.Fatal(err)
			}
			result := value.(map[string]any)
			want := "pass"
			if tc.failedGate != "" {
				want = "fail"
			}
			if objective.SafeZones == "warn" {
				want = "warn"
			}
			gates := result["gates"].([]map[string]any)
			if result["review_status"] != want {
				t.Errorf("want %s, got %v (gates: %v, warnings: %v)", want, result["review_status"], gates, warnings)
			}
			for _, g := range gates[len(gates)-6:] {
				status := "pass"
				if g["name"] == tc.failedGate {
					status = want
				}
				if g["status"] != status {
					t.Errorf("want %s for %v", status, g)
				}
			}
		})
	}
}
