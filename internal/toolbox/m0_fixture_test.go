package toolbox

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The M0 regression fixture lock (facet#115). tests/fixtures/m0/fixture.json
// records the baseline source revisions, the five recipe pack versions and
// hashes, runtime versions, the three reported failures as named inputs
// with expected vs observed behaviour, and a shareable synthetic control.
// The football reference stays private: only the cut frame numbers already
// published in facet#120 are recorded. These tests keep the lock honest
// and run the synthetic control through the normal render path; the
// known-failure cases are asserted as records, not as passing behaviour,
// so each M0 fix flips its own case when it lands.

type m0Fixture struct {
	SourceRevisions map[string]struct {
		Repo   string `json:"repo"`
		Branch string `json:"branch"`
		Commit string `json:"commit"`
	} `json:"source_revisions"`
	Packs []struct {
		ID        string `json:"id"`
		Version   string `json:"version"`
		SHA256    string `json:"sha256"`
		SizeBytes int64  `json:"size_bytes"`
	} `json:"packs"`
	Synthetic struct {
		Width    int     `json:"width"`
		Height   int     `json:"height"`
		FPS      float64 `json:"fps"`
		Duration float64 `json:"duration_seconds"`
		Frames   int     `json:"frames"`
		Beats    []struct {
			AtSeconds float64 `json:"at_seconds"`
			Color     string  `json:"color"`
		} `json:"beats"`
		Audio struct {
			ToneHz       float64   `json:"tone_hz"`
			SampleRate   int       `json:"sample_rate"`
			Amplitude    float64   `json:"amplitude"`
			Duration     float64   `json:"duration_seconds"`
			ImpulseTimes []float64 `json:"impulse_times_seconds"`
			ImpulseWidth float64   `json:"impulse_width_seconds"`
			ImpulseAmp   float64   `json:"impulse_amplitude"`
		} `json:"audio"`
	} `json:"synthetic_composition"`
	ReportedFailures []struct {
		ID         string `json:"id"`
		Status     string `json:"status"`
		FixIssue   string `json:"fix_issue"`
		NamedInput string `json:"named_input"`
		Expected   string `json:"expected"`
		Observed   string `json:"observed_at_baseline"`
	} `json:"reported_failures"`
}

func loadM0Fixture(t *testing.T) m0Fixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "m0", "fixture.json"))
	if err != nil {
		t.Fatalf("read M0 fixture: %v", err)
	}
	var fx m0Fixture
	if err := json.Unmarshal(data, &fx); err != nil {
		t.Fatalf("parse M0 fixture: %v", err)
	}
	return fx
}

func TestM0RegressionFixtureLock(t *testing.T) {
	fx := loadM0Fixture(t)
	for _, key := range []string{"facet", "facet_recipes"} {
		rev, ok := fx.SourceRevisions[key]
		if !ok || len(rev.Commit) != 40 {
			t.Errorf("source_revisions[%q] = %+v, want a full 40-char commit", key, rev)
		}
	}
	if len(fx.Packs) != 5 {
		t.Fatalf("packs = %d, want the five locked packs", len(fx.Packs))
	}
	seen := map[string]bool{}
	for _, p := range fx.Packs {
		if p.ID == "" || p.Version == "" || len(p.SHA256) != 64 || p.SizeBytes <= 0 {
			t.Errorf("pack %+v is not fully locked (id, version, sha256, size)", p)
		}
		if seen[p.ID] {
			t.Errorf("pack %q locked twice", p.ID)
		}
		seen[p.ID] = true
	}
	s := fx.Synthetic
	if got := int(math.Round(s.Duration * s.FPS)); got != s.Frames {
		t.Errorf("synthetic frames = %d, want duration*fps = %d", s.Frames, got)
	}
	if len(s.Beats) != 4 || s.Beats[0].AtSeconds != 0 {
		t.Errorf("beats = %+v, want four beats starting at 0", s.Beats)
	}
	for i := 1; i < len(s.Beats); i++ {
		if s.Beats[i].AtSeconds <= s.Beats[i-1].AtSeconds || s.Beats[i].AtSeconds >= s.Duration {
			t.Errorf("beat %d at %v is not increasing inside the duration", i, s.Beats[i].AtSeconds)
		}
	}
	if s.Audio.ToneHz != 733 || s.Audio.Duration != s.Duration || len(s.Audio.ImpulseTimes) == 0 {
		t.Errorf("audio definition = %+v, want the 733 Hz tone spanning the composition with impulses", s.Audio)
	}
	if len(fx.ReportedFailures) != 3 {
		t.Fatalf("reported_failures = %d, want the three reported failures", len(fx.ReportedFailures))
	}
	for _, f := range fx.ReportedFailures {
		if f.ID == "" || f.NamedInput == "" || f.Expected == "" || f.Observed == "" {
			t.Errorf("failure %+v must name its input, expected and observed behaviour", f)
		}
		if !strings.Contains(f.FixIssue, "github.com/kayiik/") {
			t.Errorf("failure %q fix issue = %q, want its fix issue", f.ID, f.FixIssue)
		}
		// facet#118 fixed the remotion-route audio drop and facet#120
		// fixed adaptive scene cuts; both cases are now passing
		// regression records. The #119 case stays a known-failure
		// record until its fix lands.
		want := "known_failure"
		if f.ID == "m0-audio-remotion-route" || f.ID == "m0-scene-cuts-football" {
			want = "fixed"
		}
		if f.Status != want {
			t.Errorf("failure %q status = %q, want %q", f.ID, f.Status, want)
		}
		}
	}
}

// m0ToneWAV renders the fixture's generated tone/impulse definition to a
// 16-bit PCM WAV. Deterministic: same definition, same bytes.
func m0ToneWAV(t *testing.T, fx m0Fixture, path string) {
	t.Helper()
	a := fx.Synthetic.Audio
	n := int(math.Round(a.Duration * float64(a.SampleRate)))
	samples := make([]int16, n)
	for i := range samples {
		ts := float64(i) / float64(a.SampleRate)
		v := a.Amplitude * math.Sin(2*math.Pi*a.ToneHz*ts)
		for _, at := range a.ImpulseTimes {
			if ts >= at && ts < at+a.ImpulseWidth {
				v += a.ImpulseAmp
			}
		}
		if v > 1 {
			v = 1
		}
		if v < -1 {
			v = -1
		}
		samples[i] = int16(v * 32767)
	}
	var buf []byte
	put := func(v any) {
		var b [8]byte
		switch x := v.(type) {
		case uint32:
			binary.LittleEndian.PutUint32(b[:4], x)
			buf = append(buf, b[:4]...)
		case uint16:
			binary.LittleEndian.PutUint16(b[:2], x)
			buf = append(buf, b[:2]...)
		}
	}
	dataBytes := uint32(n * 2)
	buf = append(buf, "RIFF"...)
	put(36 + dataBytes)
	buf = append(buf, "WAVEfmt "...)
	put(uint32(16))
	put(uint16(1)) // PCM
	put(uint16(1)) // mono
	put(uint32(a.SampleRate))
	put(uint32(a.SampleRate * 2))
	put(uint16(2))
	put(uint16(16))
	buf = append(buf, "data"...)
	put(dataBytes)
	for _, s := range samples {
		put(uint16(s))
	}
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}
}

// goertzelPower is the single-bin DFT power at freq for mono samples.
func goertzelPower(samples []float64, sampleRate int, freq float64) float64 {
	w := 2 * math.Pi * freq / float64(sampleRate)
	coeff := 2 * math.Cos(w)
	var s1, s2 float64
	for _, x := range samples {
		s := x + coeff*s1 - s2
		s2, s1 = s1, s
	}
	return s1*s1 + s2*s2 - coeff*s1*s2
}

// The passing control: the synthetic composition through the normal
// canvas_compose render path, with decoded picture and sound assertions.
func TestM0SyntheticCompositionRender(t *testing.T) {
	if _, err := lookPath("node"); err != nil {
		t.Skip("node not available")
	}
	requireFFmpeg(t)
	if findBrowserExecutable() == "" {
		t.Skip("chromium browser not available")
	}
	fx := loadM0Fixture(t)
	dir := t.TempDir()
	audio := filepath.Join(dir, "tone.wav")
	m0ToneWAV(t, fx, audio)
	out := filepath.Join(dir, "m0.mp4")
	recipeDir, err := filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "m0"))
	if err != nil {
		t.Fatal(err)
	}
	req, _ := json.Marshal(map[string]any{
		"operation":   "render",
		"recipe_dir":  recipeDir,
		"output_path": out,
		"audio_path":  audio,
		"width":       fx.Synthetic.Width,
		"height":      fx.Synthetic.Height,
		"fps":         fx.Synthetic.FPS,
		"duration":    fx.Synthetic.Duration,
	})
	if _, _, err := doCanvasCompose("run", req); err != nil {
		if strings.Contains(err.Error(), "ERR_BLOCKED_BY_ADMINISTRATOR") {
			t.Skipf("sandbox Chromium policy blocks loopback navigation: %v", err)
		}
		t.Fatalf("synthetic render failed: %v", err)
	}
	facts, _, err := probe(out, 10*time.Second)
	if err != nil {
		t.Fatalf("probe rendered output: %v", err)
	}
	if !hasAudio(facts) {
		t.Fatalf("rendered output has no audio stream: %v", facts)
	}
	if got := facts["format"].(map[string]any)["duration"].(float64); math.Abs(got-fx.Synthetic.Duration) > 0.15 {
		t.Fatalf("rendered duration = %v, want %v", got, fx.Synthetic.Duration)
	}
	// Decoded sound: the 733 Hz tone must dominate each second.
	pcm, err := fixtureCommand(t, "ffmpeg", "-v", "error", "-i", out,
		"-map", "0:a:0", "-ac", "1", "-ar", "8000", "-f", "s16le", "-").Output()
	if err != nil {
		t.Fatalf("decode rendered audio: %v", err)
	}
	for sec := 0; sec < int(fx.Synthetic.Duration); sec++ {
		var samples []float64
		for i := sec * 8000; i < (sec+1)*8000 && 2*i+1 < len(pcm); i++ {
			samples = append(samples, float64(int16(binary.LittleEndian.Uint16(pcm[2*i:])))/32768)
		}
		if len(samples) < 4000 {
			t.Fatalf("second %d decoded only %d samples", sec, len(samples))
		}
		tone := goertzelPower(samples, 8000, fx.Synthetic.Audio.ToneHz)
		for _, neighbour := range []float64{633, 833} {
			if other := goertzelPower(samples, 8000, neighbour); tone < 4*other {
				t.Fatalf("second %d: 733 Hz power %v does not dominate %v Hz power %v", sec, tone, neighbour, other)
			}
		}
	}
	// Decoded picture: first beat is blue-dominant, last beat red-dominant.
	for _, tc := range []struct {
		at      string
		channel int // 0=R, 2=B in rgb24
		other   int
	}{{"0.2", 2, 0}, {"3.2", 0, 2}} {
		frame, err := fixtureCommand(t, "ffmpeg", "-v", "error", "-ss", tc.at, "-i", out,
			"-frames:v", "1", "-vf", "scale=1:1", "-f", "rawvideo", "-pix_fmt", "rgb24", "-").Output()
		if err != nil || len(frame) < 3 {
			t.Fatalf("decode frame at %ss: %v (%d bytes)", tc.at, err, len(frame))
		}
		if frame[tc.channel] <= frame[tc.other] {
			t.Fatalf("frame at %ss average rgb = %v, want channel %d dominant", tc.at, frame[:3], tc.channel)
		}
	}
}

// Synthetic scene controls that pass at baseline: hard cuts are found and
// a continuous take reports no cuts. The flash/pan/dark-edit controls
// reserved for facet#120 are asserted in scene_detect_test.go.
func TestM0SyntheticSceneControls(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	cuts := filepath.Join(dir, "cuts.mp4")
	ffmpeg(t, "-v", "error",
		"-f", "lavfi", "-i", "color=c=red:s=64x64:r=10:d=1",
		"-f", "lavfi", "-i", "color=c=white:s=64x64:r=10:d=1",
		"-f", "lavfi", "-i", "color=c=blue:s=64x64:r=10:d=1",
		"-filter_complex", "[0:v][1:v][2:v]concat=n=3:v=1:a=0[v]",
		"-map", "[v]", "-c:v", "libx264", "-pix_fmt", "yuv420p", cuts)
	continuous := filepath.Join(dir, "continuous.mp4")
	ffmpeg(t, "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=64x64:r=10:d=3",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", continuous)

	detect := func(path string) []map[string]any {
		t.Helper()
		req, _ := json.Marshal(map[string]any{
			"input_path": path, "threshold": 0.3, "min_scene_length_seconds": 0.5,
		})
		res, _, err := doSceneDetect("run", req)
		if err != nil {
			t.Fatalf("scene_detect %s: %v", path, err)
		}
		return res.(map[string]any)["scenes"].([]map[string]any)
	}
	scenes := detect(cuts)
	if len(scenes) != 3 {
		t.Fatalf("hard-cut control scenes = %v, want 3", scenes)
	}
	for i, want := range []float64{0, 1, 2} {
		if got := scenes[i]["start_seconds"].(float64); math.Abs(got-want) > 0.15 {
			t.Errorf("scene %d starts at %v, want %v", i, got, want)
		}
	}
	if scenes := detect(continuous); len(scenes) != 1 {
		t.Fatalf("continuous control scenes = %v, want 1 (no false cuts)", scenes)
	}
}
