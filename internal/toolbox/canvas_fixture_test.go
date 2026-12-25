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

type canvasFixture struct {
	Synthetic struct {
		Width    int     `json:"width"`
		Height   int     `json:"height"`
		FPS      float64 `json:"fps"`
		Duration float64 `json:"duration_seconds"`
		Frames   int     `json:"frames"`
		Audio    struct {
			ToneHz       float64   `json:"tone_hz"`
			SampleRate   int       `json:"sample_rate"`
			Amplitude    float64   `json:"amplitude"`
			Duration     float64   `json:"duration_seconds"`
			ImpulseTimes []float64 `json:"impulse_times_seconds"`
			ImpulseWidth float64   `json:"impulse_width_seconds"`
			ImpulseAmp   float64   `json:"impulse_amplitude"`
		} `json:"audio"`
	} `json:"synthetic_composition"`
}

func loadCanvasFixture(t *testing.T) canvasFixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "canvas", "fixture.json"))
	if err != nil {
		t.Fatalf("read canvas fixture: %v", err)
	}
	var fx canvasFixture
	if err := json.Unmarshal(data, &fx); err != nil {
		t.Fatalf("parse canvas fixture: %v", err)
	}
	return fx
}

// canvasFixtureWAV renders the fixture's generated tone/impulse definition to a
// 16-bit PCM WAV. Deterministic: same definition, same bytes.
func canvasFixtureWAV(t *testing.T, fx canvasFixture, path string) {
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
func TestCanvasFixtureRender(t *testing.T) {
	if _, err := lookPath("node"); err != nil {
		t.Skip("node not available")
	}
	requireFFmpeg(t)
	if findBrowserExecutable() == "" {
		t.Skip("chromium browser not available")
	}
	fx := loadCanvasFixture(t)
	dir := t.TempDir()
	audio := filepath.Join(dir, "tone.wav")
	canvasFixtureWAV(t, fx, audio)
	out := filepath.Join(dir, "canvas.mp4")
	recipeDir, err := filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "canvas"))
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
