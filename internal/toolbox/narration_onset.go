package toolbox

import (
	"context"
	"encoding/binary"
	"math"
	"time"
)

// Cue re-anchoring to measured first-word onsets (#93, C3-5).
//
// Caption cues derived from narration word timings ran ~150 ms early
// against the decoded film: TTS clips carry leading near-silence before
// the first word actually sounds, and spread word timings (Piper) start
// the first word at the line's start regardless, while provider timings
// are anchored to the synthesis timeline, not to audible energy. The
// audio_loudness_and_sync gate that caught this is right and untouched;
// the fix is on the generation side: measure each decoded line clip's
// first audible onset and shift the line's word timings so the first
// word starts where it is first heard. Every downstream consumer —
// subtitle_gen cues, cues.json beats, audio_cues a caller derives from
// the timing record — inherits the correction.
//
// Downstream encoder priming (e.g. AAC in a caller's final mux) is not
// measurable here and remains that encode's responsibility (edit lists
// exist for it); what this removes is the leading-silence error facet
// itself baked into the timing record.

// onsetThresholdDBFS is the level a 2 ms window must exceed to count as
// audible speech. It matches the -50 dB silence definition trimTail
// already uses for the same clips.
const onsetThresholdDBFS = -50.0

// maxReanchorShift bounds a correction: a larger disagreement between the
// measured onset and the first word means one of them is not describing
// this line's speech, and guessing would move every cue wrongly.
const maxReanchorShift = 0.5

// measureFirstOnset decodes a voice clip and returns the start of the
// first sustained audible window, in seconds from the clip's start.
func measureFirstOnset(ctx context.Context, clip string) (float64, bool) {
	pcm, _, err := runCommandDirOutput(ctx, 20*time.Second, "", "ffmpeg",
		"-v", "error", "-i", clip, "-map", "0:a:0",
		"-af", "aresample=8000:first_pts=0", "-ac", "1", "-f", "s16le", "-")
	if err != nil || len(pcm) < 64 {
		return 0, false
	}
	return firstOnset(pcm, 8000)
}

// firstOnset finds the first 2 ms window whose RMS exceeds the onset
// threshold and is sustained by the windows after it, so a lone click in
// the leading silence does not become the anchor.
func firstOnset(pcm []byte, sampleRate int) (float64, bool) {
	const window = 16 // 2 ms at 8 kHz
	samples := len(pcm) / 2
	threshold := 32768 * math.Pow(10, onsetThresholdDBFS/20)
	rms := func(start int) float64 {
		end := min(start+window, samples)
		if end <= start {
			return 0
		}
		sum := 0.0
		for i := start; i < end; i++ {
			s := float64(int16(binary.LittleEndian.Uint16(pcm[2*i:])))
			sum += s * s
		}
		return math.Sqrt(sum / float64(end-start))
	}
	for start := 0; start+window <= samples; start += window {
		if rms(start) <= threshold {
			continue
		}
		sustained := 0.0
		n := 0
		for next := start + window; next < samples && n < 3; next += window {
			sustained += rms(next)
			n++
		}
		if n == 0 || sustained/float64(n) > threshold/2 {
			return float64(start) / float64(sampleRate), true
		}
	}
	return 0, false
}

// reanchorWords shifts a line's word timings so the first word starts at
// the measured onset. It reports the shift applied; a negligible or
// implausibly large shift leaves the timings untouched.
func reanchorWords(words []timedWord, onset, duration float64) ([]timedWord, float64, bool) {
	if len(words) == 0 || onset < 0 || math.IsNaN(onset) {
		return words, 0, false
	}
	shift := onset - words[0].Start
	if math.Abs(shift) < 0.005 || math.Abs(shift) > maxReanchorShift {
		return words, 0, false
	}
	out := make([]timedWord, len(words))
	for i, w := range words {
		w.Start = round3(math.Max(0, w.Start+shift))
		w.End = round3(w.End + shift)
		if duration > 0 && w.End > duration {
			w.End = round3(duration)
		}
		if w.End < w.Start {
			w.End = w.Start
		}
		out[i] = w
	}
	return out, shift, true
}
