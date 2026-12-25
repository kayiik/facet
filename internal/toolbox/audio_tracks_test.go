package toolbox

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAudioMixTimedTracks(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	tone := filepath.Join(dir, "tone.wav")
	ffmpeg(t, "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=0.4", tone)
	out := filepath.Join(dir, "mix.wav")
	r := mixRequest{Tracks: []timedAudioTrack{{Src: tone, AtSeconds: 0}, {Src: tone, AtSeconds: 1, GainDB: -6}, {Src: tone, AtSeconds: 2}}, DurationSeconds: 2.2, Output: out}
	data, _ := json.Marshal(r)
	if _, _, err := doAudioMix("estimate", data); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("estimate created output")
	}
	result, warnings, err := doAudioMix("run", data)
	if err != nil {
		t.Fatal(err)
	}
	facts := result.(map[string]any)["output_facts"].(map[string]any)
	if facts["input"] != out || len(warnings) != 0 || len(facts["warnings"].([]string)) != 0 {
		t.Fatalf("expected the published audio path and no warnings; got %q, %v, %v", facts["input"], warnings, facts["warnings"])
	}
	pcm, err := exec.Command("ffmpeg", "-v", "error", "-i", out, "-f", "s16le", "-ar", "48000", "-ac", "1", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	if len(pcm) != 2*48000*22/10 {
		t.Fatalf("expected 2.2 seconds, got %d bytes", len(pcm))
	}
	rms := func(from, to float64) float64 {
		var sum float64
		a, b := int(from*48000), int(to*48000)
		for i := a; i < b; i++ {
			v := float64(int16(binary.LittleEndian.Uint16(pcm[2*i:])))
			sum += v * v
		}
		return math.Sqrt(sum / float64(b-a))
	}
	first, second, third := rms(.1, .3), rms(1.1, 1.3), rms(2.05, 2.15)
	if first < 100 || math.Abs(second/first-math.Pow(10, -6.0/20)) > .02 || math.Abs(third/first-1) > .02 || rms(.5, .8) > 1 || rms(1.5, 1.8) > 1 {
		t.Fatalf("unexpected timed mix levels: %f %f %f", first, second, third)
	}
	r.Output = tone
	r.Overwrite = true
	data, _ = json.Marshal(r)
	if _, _, err := doAudioMix("estimate", data); err == nil {
		t.Fatal("allowed replacing an input track")
	}
	r.Output = out
	r.Tracks[0].AtSeconds = r.DurationSeconds
	data, _ = json.Marshal(r)
	if _, _, err := doAudioMix("estimate", data); err == nil {
		t.Fatal("accepted a cue outside the mix")
	}
}
