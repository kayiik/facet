package toolbox

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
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
	// Flash + poster card: frame 0 is a white flash with a dark card,
	// >95% uniform yet plainly carrying content (#92).
	flashCard := makeClip("flash-card", motion, music, "-vf", "drawbox=c=white:t=fill:enable='eq(n,0)',drawbox=x=52:y=108:w=40:h=40:c=black:t=fill:enable='eq(n,0)'")
	frozen := makeClip("frozen", motion, music, "-vf", "trim=duration=0.8,tpad=stop_mode=clone:stop_duration=3.2")
	silent := makeClip("silent", motion, "anullsrc=r=48000:cl=mono:d=4")
	loud := makeClip("loud", motion, "aevalsrc=sin(2*PI*440*t):s=48000:d=4")
	shortAudio := makeClip("short-audio", motion, "sine=d=3")
	block := reviewText{Text: "read this title", Start: .1, RevealEnd: .2, End: 1.2, X: 10, Y: 50, Width: 70, Height: 20, FontSize: 12}
	base := objectiveReview{Text: []reviewText{block}, AudioCues: []float64{1}, DeliveredFile: good}
	for _, tc := range []struct {
		name, input, failedGate string
		change                  func(*objectiveReview)
		note                    string
		noteGate                string
		stated                  bool
	}{
		// No profile/checks expectations are stated in this harness, so
		// profile/duration/codec/pixel_format are assumed and the honest
		// headline is pass_with_assumptions (#99), even though every
		// objective gate passes.
		{name: "all gates pass", input: good},
		{name: "all gates pass with stated expectations", input: good, stated: true},
		{name: "reading time", input: good, failedGate: "reading_time", change: func(r *objectiveReview) { r.Text[0].End = .4 }},
		{name: "social overlays", input: good, failedGate: "safe_zones_9x16", change: func(r *objectiveReview) { r.Text[0].Y = 230 }},
		{name: "layout overlap", input: good, failedGate: "layout_hygiene", change: func(r *objectiveReview) { r.Text = append(r.Text, block) }},
		{name: "blank poster", input: blank, failedGate: "dead_air_and_poster", change: func(r *objectiveReview) { r.DeliveredFile = blank }},
		{name: "flash plus poster card", input: flashCard, change: func(r *objectiveReview) { r.DeliveredFile = flashCard }, note: "carries contrasting content", noteGate: "dead_air_and_poster"},
		{name: "frozen tail", input: frozen, failedGate: "dead_air_and_poster", change: func(r *objectiveReview) { r.DeliveredFile = frozen }},
		// The same planted freeze passes inside a declared static section
		// (C3-4), and the declaration is echoed on the gate.
		{name: "declared static section", input: frozen, change: func(r *objectiveReview) {
			r.DeliveredFile = frozen
			r.StaticSections = []staticSection{{Start: .8, End: 4}}
		}, note: "declared static sections: 0.8–4s"},
		{name: "declared static section elsewhere", input: frozen, failedGate: "dead_air_and_poster", change: func(r *objectiveReview) {
			r.DeliveredFile = frozen
			r.StaticSections = []staticSection{{Start: 0, End: .5}}
		}},
		{name: "silent audio", input: silent, failedGate: "audio_loudness_and_sync", change: func(r *objectiveReview) { r.DeliveredFile = silent }},
		{name: "clipped audio", input: loud, failedGate: "audio_loudness_and_sync", change: func(r *objectiveReview) { r.DeliveredFile = loud }},
		{name: "duration mismatch", input: shortAudio, failedGate: "audio_loudness_and_sync", change: func(r *objectiveReview) { r.DeliveredFile = shortAudio }},
		{name: "late attack", input: good, failedGate: "audio_loudness_and_sync", change: func(r *objectiveReview) { r.AudioCues = []float64{.95} }},
		// The same 50 ms-off cue passes only when the caller declares a
		// wider tolerance, and the declaration is echoed on the gate.
		{name: "declared cue tolerance", input: good, change: func(r *objectiveReview) {
			r.AudioCues = []float64{.95}
			r.AudioCueToleranceMS = 100
		}, note: "declared audio cue tolerance: 100 ms", noteGate: "audio_loudness_and_sync"},
		{name: "declared cue tolerance still catches a far attack", input: good, failedGate: "audio_loudness_and_sync", change: func(r *objectiveReview) {
			r.AudioCues = []float64{.80}
			r.AudioCueToleranceMS = 100
		}},
		{name: "absurd cue tolerance rejected", input: good, failedGate: "audio_loudness_and_sync", change: func(r *objectiveReview) { r.AudioCueToleranceMS = 5000 }},
		{name: "different delivery", input: good, failedGate: "byte_chain", change: func(r *objectiveReview) { r.DeliveredFile = blank }},
		{name: "social warning", input: good, failedGate: "safe_zones_9x16", change: func(r *objectiveReview) { r.Text[0].Y = 220; r.Text[0].Height = 12; r.SafeZones = "warn" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objective := base
			objective.Text = []reviewText{block}
			if tc.change != nil {
				tc.change(&objective)
			}
			req := reviewRequest{Input: tc.input, EvidenceDir: t.TempDir(), Objective: &objective}
			if tc.stated {
				req.Profile.Width, req.Profile.Height, req.Profile.FPS = 144, 256, 20
				req.Checks.Duration = &struct {
					Expected  float64 `json:"expected,omitempty"`
					Tolerance float64 `json:"tolerance,omitempty"`
				}{Expected: 4, Tolerance: .5}
				req.Checks.VideoCodec = "h264"
				req.Checks.PixelFormat = "yuv420p"
			}
			data, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			value, warnings, err := doOutputReviewContext(context.Background(), "run", data)
			if err != nil {
				t.Fatal(err)
			}
			result := value.(map[string]any)
			want := "pass_with_assumptions"
			if tc.stated {
				want = "pass"
			}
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
				noteGate := tc.noteGate
				if noteGate == "" {
					noteGate = "dead_air_and_poster"
				}
				if tc.note != "" && g["name"] == noteGate {
					note, _ := g["note"].(string)
					if !strings.Contains(note, tc.note) {
						t.Errorf("dead_air gate note = %q, want it to echo %q", note, tc.note)
					}
				}
			}
		})
	}
}

// #99: the headline must not claim more than the gates verified. Assumed
// gates (expectation taken from the file) verified nothing, so a review
// whose measured gates all pass headlines pass_with_assumptions, and plain
// pass is reserved for reviews where every gate measured a stated
// expectation. Fail and warn still outrank it.
func TestObjectiveReviewStatusHeadlineHonesty(t *testing.T) {
	g := func(status string) map[string]any { return map[string]any{"name": "x", "status": status} }
	for _, tc := range []struct {
		name     string
		gates    []map[string]any
		warnings []string
		want     string
	}{
		{"all measured pass", []map[string]any{g("pass"), g("pass")}, nil, "pass"},
		{"assumed gates", []map[string]any{g("pass"), g("assumed"), g("assumed")}, nil, "pass_with_assumptions"},
		{"assumed plus warn gate", []map[string]any{g("assumed"), g("warn")}, nil, "warn"},
		{"assumed plus warnings", []map[string]any{g("assumed")}, []string{"w"}, "warn"},
		{"assumed plus fail", []map[string]any{g("assumed"), g("fail")}, nil, "fail"},
	} {
		if got := objectiveReviewStatus(tc.gates, tc.warnings); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// #99: reading_time must name the actual defect. A block ending just past
// the video's end is not "unreadable", and a genuinely short block states
// its readable span against the requirement.
func TestReadingTimeMessagesNameTheDefect(t *testing.T) {
	block := reviewText{Text: "read this", Start: 1, RevealEnd: 1, End: 3, X: 10, Y: 50, Width: 70, Height: 20, FontSize: 12}
	reading := func(b reviewText, duration float64) map[string]any {
		return objectiveTextGates(objectiveReview{Text: []reviewText{b}}, 144, 256, duration)[0]
	}
	if got := reading(block, 4); got["status"] != "pass" {
		t.Errorf("clean block: %v", got)
	}
	past := block
	past.End = 4.02
	got := reading(past, 4)
	if got["status"] != "fail" || !strings.Contains(got["message"].(string), "ends 0.020s past the end") {
		t.Errorf("past-end block: %v", got)
	}
	short := block
	short.End = 1.3
	got = reading(short, 4)
	if got["status"] != "fail" || !strings.Contains(got["message"].(string), "readable for 0.300s") || !strings.Contains(got["message"].(string), "needs 0.700s") {
		t.Errorf("short block: %v", got)
	}
	early := block
	early.Start = -0.5
	got = reading(early, 4)
	if got["status"] != "fail" || !strings.Contains(got["message"].(string), "before the video starts") {
		t.Errorf("early block: %v", got)
	}
}

// #92: uniformity alone is flash-blind. A frame that is >95% one color
// but carries a contrasting card is a poster; a blank frame, and one with
// only a sub-threshold speck, are not. The gate fails exactly when the
// uniform share exceeds 95% AND contrasting content is below the content
// gate's presence threshold.
func TestAnalyzeFrame0SeparatesFlashCardFromBlank(t *testing.T) {
	frame := func(contrastingPixels int) []byte {
		const pixels = 100 * 100
		f := make([]byte, pixels*3)
		for i := range f {
			f[i] = 255 // white flash background
		}
		for p := 0; p < contrastingPixels; p++ {
			f[p*3], f[p*3+1], f[p*3+2] = 0, 0, 0 // dark card
		}
		return f
	}
	for _, tc := range []struct {
		name              string
		contrastingPixels int
		wantBlank         bool
	}{
		{"blank frame 0", 0, true},
		{"sub-threshold speck (0.05%)", 5, true},
		{"flash plus card (3.7%, the anime-ui-punch shape)", 370, false},
		{"card at 4.3%", 430, false},
	} {
		uniform, contrasting := analyzeFrame0(frame(tc.contrastingPixels))
		blank := uniform > .95 && contrasting < blankPixelRatio
		if blank != tc.wantBlank {
			t.Errorf("%s: uniform=%.3f contrasting=%.4f blank=%v, want %v", tc.name, uniform, contrasting, blank, tc.wantBlank)
		}
	}
	// A busy frame is neither uniform nor blank.
	busy := make([]byte, 100*100*3)
	for i := range busy {
		busy[i] = byte(i * 37 % 256)
	}
	if uniform, _ := analyzeFrame0(busy); uniform > .95 {
		t.Errorf("busy frame uniform=%.3f, want <= .95", uniform)
	}
}
