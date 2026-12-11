package toolbox

import (
	"context"
	"encoding/binary"
	"math"
	"os/exec"
	"path/filepath"
	"testing"
)

// pcmWithBursts builds 8 kHz s16le audio: silence except the given
// [start,end) second spans, which carry a loud alternating signal.
func pcmWithBursts(duration float64, spans ...[2]float64) []byte {
	samples := int(duration * 8000)
	pcm := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		t := float64(i) / 8000
		for _, span := range spans {
			if t >= span[0] && t < span[1] {
				v := int16(8000)
				if i%2 == 1 {
					v = -8000
				}
				binary.LittleEndian.PutUint16(pcm[2*i:], uint16(v))
			}
		}
	}
	return pcm
}

// #93: the measured onset is where speech first sounds, not where the
// clip (or the spread word timing) starts. A lone click in the leading
// silence must not become the anchor, and silence has no onset.
func TestFirstOnsetMeasuresAudibleStart(t *testing.T) {
	for _, tc := range []struct {
		name string
		pcm  []byte
		want float64
		ok   bool
	}{
		{"150 ms leading silence", pcmWithBursts(1, [2]float64{0.150, 0.8}), 0.150, true},
		{"onset at clip start", pcmWithBursts(1, [2]float64{0, 0.8}), 0, true},
		{"click then speech", pcmWithBursts(1, [2]float64{0.020, 0.022}, [2]float64{0.300, 0.8}), 0.300, true},
		{"all silence", pcmWithBursts(1), 0, false},
	} {
		got, ok := firstOnset(tc.pcm, 8000)
		if ok != tc.ok || (ok && math.Abs(got-tc.want) > 0.004) {
			t.Errorf("%s: got %.3f,%v want %.3f,%v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

// #93: re-anchoring shifts the whole line by the onset error, refuses
// negligible or implausible shifts, and keeps words inside the clip.
func TestReanchorWordsShiftsLineToOnset(t *testing.T) {
	words := []timedWord{{Word: "hello", Start: 0, End: 0.4}, {Word: "world", Start: 0.4, End: 0.9}}
	anchored, shift, applied := reanchorWords(words, 0.150, 1.0)
	if !applied || math.Abs(shift-0.150) > 1e-9 {
		t.Fatalf("shift=%v applied=%v", shift, applied)
	}
	if anchored[0].Start != 0.150 || anchored[1].Start != 0.550 || anchored[1].End != 1.0 {
		t.Errorf("anchored words: %+v", anchored)
	}
	if _, _, applied := reanchorWords(words, 0.002, 1.0); applied {
		t.Error("negligible shift applied")
	}
	if _, _, applied := reanchorWords(words, 0.900, 1.0); applied {
		t.Error("implausible shift applied")
	}
	// Provider timings that start after the audible onset move earlier.
	late := []timedWord{{Word: "hello", Start: 0.300, End: 0.7}}
	anchored, shift, applied = reanchorWords(late, 0.150, 1.0)
	if !applied || anchored[0].Start != 0.150 || shift >= 0 {
		t.Errorf("late provider timing: %+v shift=%v applied=%v", anchored, shift, applied)
	}
}

// #93 end to end at the cue layer: a decoded clip with 150 ms of leading
// silence measures that onset, and the caption cue built from the
// re-anchored words starts at the onset instead of the line start. The
// paired control is the unanchored cue, which starts 150 ms early —
// exactly the defect. The sync gate itself is untouched; its existing
// late-attack paired control still fails a misplaced cue.
func TestMeasuredOnsetAnchorsCaptionCue(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is required")
	}
	clip := filepath.Join(t.TempDir(), "line.wav")
	// 150 ms silence, then a 0.7 s tone standing in for the first word.
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "aevalsrc=0.3*sin(2*PI*440*t)*gte(t\\,0.15):s=44100:d=1",
		"-ac", "1", "-c:a", "pcm_s16le", clip).CombinedOutput(); err != nil {
		t.Fatalf("build clip: %v\n%s", err, out)
	}
	onset, ok := measureFirstOnset(context.Background(), clip)
	if !ok || math.Abs(onset-0.150) > 0.010 {
		t.Fatalf("measured onset %.3f ok=%v, want ~0.150", onset, ok)
	}
	words := spreadWords("hello world", 0, 1.0)
	anchored, _, applied := reanchorWords(words, onset, 1.0)
	if !applied {
		t.Fatal("re-anchor not applied")
	}
	segments := []transcriptSegment{{Start: 0, End: 1.0, Text: "hello world"}}
	for _, w := range anchored {
		segments[0].Words = append(segments[0].Words, wordTimestamp{Word: w.Word, Start: w.Start, End: w.End})
	}
	cues := buildSubtitleCues(segments, 8, 42)
	if len(cues) != 1 || math.Abs(cues[0].Start-onset) > 0.002 {
		t.Errorf("caption cue starts at %v, want measured onset %.3f", cues, onset)
	}
}
