package toolbox

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Shared scene-cut detection for scene_detect and reference_analyze
// (facet#120). Both tools used to run their own threshold-only ffmpeg
// `select='gt(scene,...)'` pass; they now share this core so a cut means
// the same thing in both.
//
// Two selection modes over the same per-frame ffmpeg scene scores
// (decoded once at 160px wide, the scale reference_analyze already used):
//
//   - threshold (method "content" or "threshold", the default): a cut
//     wherever the score exceeds the explicit threshold. This is the
//     historical behaviour, kept for existing callers: it will cut on a
//     single-frame flash and miss a dark edit whose score stays under
//     the threshold.
//   - adaptive (method "adaptive"): a cut where the score is a local
//     outlier against its neighbourhood — at least adaptiveFloor, at
//     least adaptiveRatio times the local median, and at least
//     median + adaptiveMADs robust standard deviations (MAD-based) over
//     a ±adaptiveWindowSeconds window — and the new content persists:
//     the frame ~0.3s after the candidate must still differ from the
//     frame before it, which rejects single-frame flashes. A dark edit
//     in quiet footage is a large local outlier even when its absolute
//     score is small, so adaptive finds cuts a fixed threshold misses,
//     while a fast pan raises the local median and produces no outlier.
//
// Every accepted cut reports its frame number, time, raw score and a
// confidence in [0,1]: 0.5 at the selection boundary, rising toward 1
// as the score clears it (threshold mode: 1 at twice the threshold;
// adaptive: 1-0.5/ratio where ratio is score over the local adaptive
// threshold). Each scene also carries a keyframe reference (the middle
// frame, by number and time, for frame_sample or an editor to extract),
// accent colours measured from that keyframe, and editable subject and
// contact annotation templates anchored to the scene range. The
// annotations are landmarks for an editor or agent to fill in — this
// tool does not detect subjects, and says so in each annotation's
// source field.

const (
	adaptiveFloor         = 0.03
	adaptiveRatio         = 6.0
	adaptiveMADs          = 10.0
	adaptiveWindowSeconds = 2.5
	adaptiveExcludeSecs   = 0.15
	adaptiveMinTimeSecs   = 0.2
	adaptiveMinHistory    = 4
	persistenceSecs       = 0.3
	// A candidate is a transient (flash) when the content after it has
	// returned to within this fraction of the pre-candidate difference.
	persistenceReturnRatio = 0.35
)

type sceneDetectRequest struct {
	Input                 string  `json:"input,omitempty"`
	InputPath             string  `json:"input_path,omitempty"`
	Method                string  `json:"method,omitempty"`
	Threshold             float64 `json:"threshold,omitempty"`
	MinSceneLengthSeconds float64 `json:"min_scene_length_seconds,omitempty"`
	OutputPath            string  `json:"output_path,omitempty"`
	TimeoutSeconds        int     `json:"timeout_seconds,omitempty"`
}

type sceneOptions struct {
	Mode           string // "threshold" or "adaptive"
	Threshold      float64
	MinSceneLength float64
}

type frameScore struct {
	Frame int
	Time  float64
	Score float64
}

type sceneCut struct {
	Frame      int
	Time       float64
	Score      float64
	Confidence float64
}

type sceneDetection struct {
	Duration float64
	FPS      float64
	Frames   int
	Mode     string
	Cuts     []sceneCut
	Scenes   []map[string]any
}

var sceneScoreRE = regexp.MustCompile(`(?m)^frame:(\d+)\s+pts:\d+\s+pts_time:([0-9]+(?:\.[0-9]+)?)\s*\nlavfi\.scene_score=([0-9]+(?:\.[0-9]+)?)`)

// frameSceneScores decodes the input once at 160px wide and returns the
// ffmpeg scene score of every frame, in decode order.
func frameSceneScores(ctx context.Context, input string, timeout time.Duration) ([]frameScore, error) {
	out, _, err := runCommandDirOutput(ctx, timeout, "", "ffmpeg",
		"-hide_banner", "-i", input,
		"-vf", "scale=160:-2,select='gte(scene,0)',metadata=mode=print:file=-",
		"-an", "-f", "null", "-")
	if err != nil {
		return nil, err
	}
	var scores []frameScore
	for _, m := range sceneScoreRE.FindAllStringSubmatch(string(out), -1) {
		scores = append(scores, frameScore{
			Frame: int(parseFloat(m[1])),
			Time:  parseFloat(m[2]),
			Score: parseFloat(m[3]),
		})
	}
	if len(scores) == 0 {
		return nil, failure("input_probe_failed", "no video frames could be decoded from the input", nil)
	}
	return scores, nil
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

// selectThresholdCuts is the historical explicit-threshold selection.
func selectThresholdCuts(scores []frameScore, threshold float64) []sceneCut {
	var cuts []sceneCut
	for _, s := range scores {
		if s.Time > 0 && s.Score > threshold {
			conf := 0.5 + 0.5*(s.Score-threshold)/threshold
			cuts = append(cuts, sceneCut{Frame: s.Frame, Time: s.Time, Score: s.Score, Confidence: clamp01(conf)})
		}
	}
	return cuts
}

// selectAdaptiveCuts returns local-outlier candidates; persistence is
// verified by the caller, which owns frame extraction.
func selectAdaptiveCuts(scores []frameScore) []sceneCut {
	var cuts []sceneCut
	for i, s := range scores {
		if s.Time < adaptiveMinTimeSecs || s.Score < adaptiveFloor || i < adaptiveMinHistory {
			continue
		}
		var neigh []float64
		localMax := true
		lo := sort.Search(len(scores), func(j int) bool {
			return scores[j].Time >= s.Time-adaptiveWindowSeconds
		})
		hi := sort.Search(len(scores), func(j int) bool {
			return scores[j].Time > s.Time+adaptiveWindowSeconds
		})
		for _, o := range scores[lo:hi] {
			d := math.Abs(o.Time - s.Time)
			if d <= adaptiveExcludeSecs {
				if o.Frame != s.Frame && o.Score > s.Score {
					localMax = false
				}
				continue
			}
			neigh = append(neigh, o.Score)
		}
		if !localMax || len(neigh) == 0 {
			continue
		}
		med := median(neigh)
		devs := make([]float64, len(neigh))
		for j, v := range neigh {
			devs[j] = math.Abs(v - med)
		}
		robustSD := 1.4826 * median(devs)
		thresh := math.Max(adaptiveFloor, math.Max(adaptiveRatio*med, med+adaptiveMADs*robustSD))
		if s.Score < thresh {
			continue
		}
		ratio := s.Score / thresh
		cuts = append(cuts, sceneCut{
			Frame: s.Frame, Time: s.Time, Score: s.Score,
			Confidence: clamp01(1 - 0.5/ratio),
		})
	}
	return cuts
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// extractFramesRGB decodes the requested frame indices (decode order) in
// one pass at the given size. Frames that cannot be extracted are absent
// from the result; callers treat landmarks as best-effort.
func extractFramesRGB(ctx context.Context, input string, timeout time.Duration, indices []int, width, height int) map[int][]byte {
	frames := map[int][]byte{}
	if len(indices) == 0 {
		return frames
	}
	sorted := append([]int(nil), indices...)
	sort.Ints(sorted)
	// The select expression passes each frame once, so duplicates would
	// misalign the raw output against the index list.
	deduped := []int{}
	for _, n := range sorted {
		if len(deduped) == 0 || n != deduped[len(deduped)-1] {
			deduped = append(deduped, n)
		}
	}
	sorted = deduped
	parts := make([]string, len(sorted))
	for i, n := range sorted {
		parts[i] = fmt.Sprintf("eq(n\\,%d)", n)
	}
	out, _, err := runCommandDirOutput(ctx, timeout, "", "ffmpeg",
		"-hide_banner", "-loglevel", "error", "-i", input,
		"-vf", fmt.Sprintf("select=%s,scale=%d:%d", strings.Join(parts, "+"), width, height),
		"-vsync", "vfr", "-pix_fmt", "rgb24", "-f", "rawvideo", "-")
	stride := width * height * 3
	if err == nil {
		for i, n := range sorted {
			if (i+1)*stride <= len(out) {
				frames[n] = out[i*stride : (i+1)*stride]
			}
		}
	}
	// Fallback for hosts where the multi-frame select yields nothing
	// (observed on Windows CI): extract each missing frame on its own,
	// the same shape extractPassagePoster already uses there.
	for _, n := range sorted {
		if _, ok := frames[n]; ok {
			continue
		}
		out, _, err := runCommandDirOutput(ctx, timeout, "", "ffmpeg",
			"-hide_banner", "-loglevel", "error", "-i", input,
			"-vf", fmt.Sprintf("select=eq(n\\,%d),scale=%d:%d", n, width, height),
			"-frames:v", "1", "-pix_fmt", "rgb24", "-f", "rawvideo", "-")
		if err == nil && len(out) >= stride {
			frames[n] = out[:stride]
		}
	}
	return frames
}

func frameDiff(a, b []byte) float64 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	if n == 0 {
		return 0
	}
	sum := 0.0
	for i := 0; i < n; i++ {
		sum += math.Abs(float64(a[i]) - float64(b[i]))
	}
	return sum / (float64(n) * 255)
}

// rejectTransients drops adaptive candidates whose content returns to the
// pre-candidate frame within persistenceSecs — a flash, not a cut.
func rejectTransients(ctx context.Context, input string, timeout time.Duration, cuts []sceneCut, fps float64, totalFrames int) []sceneCut {
	if len(cuts) == 0 || fps <= 0 {
		return cuts
	}
	post := int(math.Round(persistenceSecs * fps))
	if post < 1 {
		post = 1
	}
	var indices []int
	for _, c := range cuts {
		indices = append(indices, c.Frame-1, c.Frame, min(c.Frame+post, totalFrames-1))
	}
	frames := extractFramesRGB(ctx, input, timeout, indices, 32, 18)
	kept := cuts[:0]
	for _, c := range cuts {
		pre, okPre := frames[c.Frame-1]
		cand, okCand := frames[c.Frame]
		after, okAfter := frames[min(c.Frame+post, totalFrames-1)]
		if okPre && okCand && okAfter {
			if frameDiff(pre, after) < persistenceReturnRatio*frameDiff(pre, cand) {
				continue
			}
		}
		kept = append(kept, c)
	}
	return kept
}

// accentColours returns up to three dominant colours of an RGB frame,
// using the same 512-bin palette as reference_analyze's visual summary.
func accentColours(rgb []byte) []string {
	colours := []string{}
	if len(rgb) < 3 {
		return colours
	}
	bins := make([]int, 512)
	for i := 0; i+2 < len(rgb); i += 3 {
		bins[int(rgb[i]>>5)*64+int(rgb[i+1]>>5)*8+int(rgb[i+2]>>5)]++
	}
	type bin struct{ count, index int }
	var ranked []bin
	for index, count := range bins {
		if count > 0 {
			ranked = append(ranked, bin{count, index})
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].count != ranked[j].count {
			return ranked[i].count > ranked[j].count
		}
		return ranked[i].index < ranked[j].index
	})
	for _, b := range ranked {
		if len(colours) == 3 {
			break
		}
		colours = append(colours, fmt.Sprintf("#%02x%02x%02x",
			(b.index>>6)*32+16, ((b.index>>3)&7)*32+16, (b.index&7)*32+16))
	}
	return colours
}

// detectScenes is the shared core: score every frame, select cuts by
// mode, apply the minimum scene length, and build scene landmarks.
func detectScenes(ctx context.Context, input string, timeout time.Duration, opts sceneOptions) (*sceneDetection, error) {
	p, _, err := probeWithContext(ctx, input, timeout)
	if err != nil {
		return nil, err
	}
	duration, _ := p["format"].(map[string]any)["duration"].(float64)
	if duration <= 0 {
		return nil, failure("input_probe_failed", "unable to determine input duration", nil)
	}
	fps := 0.0
	if video := firstVideo(p); video != nil {
		fps, _ = video["fps"].(float64)
	}
	scores, err := frameSceneScores(ctx, input, timeout)
	if err != nil {
		return nil, err
	}
	if fps <= 0 && len(scores) > 1 {
		if span := scores[len(scores)-1].Time - scores[0].Time; span > 0 {
			fps = float64(len(scores)-1) / span
		}
	}

	var candidates []sceneCut
	if opts.Mode == "adaptive" {
		candidates = selectAdaptiveCuts(scores)
		candidates = rejectTransients(ctx, input, timeout, candidates, fps, len(scores))
	} else {
		candidates = selectThresholdCuts(scores, opts.Threshold)
	}

	// Minimum scene length, greedy from the start as before; a cut too
	// close to the end merges into the final scene.
	cuts := []sceneCut{}
	last := 0.0
	for _, c := range candidates {
		if c.Time <= 0 || c.Time >= duration {
			continue
		}
		if c.Time-last >= opts.MinSceneLength {
			cuts = append(cuts, c)
			last = c.Time
		}
	}
	if len(cuts) > 0 && duration-cuts[len(cuts)-1].Time < 0.05 {
		cuts = cuts[:len(cuts)-1]
	}

	det := &sceneDetection{
		Duration: duration, FPS: fps, Frames: len(scores),
		Mode: opts.Mode, Cuts: cuts,
	}
	det.Scenes = buildScenes(ctx, input, timeout, det, scores)
	return det, nil
}

func buildScenes(ctx context.Context, input string, timeout time.Duration, det *sceneDetection, scores []frameScore) []map[string]any {
	type span struct {
		startFrame, endFrame int
		start, end           float64
		cut                  *sceneCut
	}
	spans := []span{}
	startFrame, start := 0, 0.0
	var startCut *sceneCut
	for i := range det.Cuts {
		c := det.Cuts[i]
		spans = append(spans, span{startFrame, c.Frame, start, c.Time, startCut})
		startFrame, start = c.Frame, c.Time
		cc := c
		startCut = &cc
	}
	spans = append(spans, span{startFrame, det.Frames, start, det.Duration, startCut})

	keyframes := make([]int, len(spans))
	for i, s := range spans {
		keyframes[i] = (s.startFrame + max(s.endFrame-1, s.startFrame)) / 2
	}
	keyRGB := extractFramesRGB(ctx, input, timeout, keyframes, 48, 32)

	scenes := []map[string]any{}
	for i, s := range spans {
		keyFrame := keyframes[i]
		keyTime := s.start + (s.end-s.start)/2
		if keyFrame >= 0 && keyFrame < len(scores) {
			keyTime = scores[keyFrame].Time
		}
		scene := map[string]any{
			"index":            i,
			"start_seconds":    roundFloat(s.start, 3),
			"end_seconds":      roundFloat(s.end, 3),
			"duration_seconds": roundFloat(s.end-s.start, 3),
			"start_frame":      s.startFrame,
			"end_frame":        s.endFrame,
			"keyframe": map[string]any{
				"frame":        keyFrame,
				"time_seconds": roundFloat(keyTime, 3),
			},
			"accent_colours": accentColours(keyRGB[keyFrame]),
			"annotations": []map[string]any{
				{
					"id": fmt.Sprintf("scene-%d-subject", i), "kind": "subject",
					"label": "", "editable": true, "source": "template",
					"start_frame": s.startFrame, "end_frame": s.endFrame,
					"start_seconds": roundFloat(s.start, 3), "end_seconds": roundFloat(s.end, 3),
					"keyframe_frame": keyFrame,
					"region":         map[string]any{"x": 0.0, "y": 0.0, "width": 1.0, "height": 1.0},
				},
				{
					"id": fmt.Sprintf("scene-%d-contact", i), "kind": "contact",
					"label": "", "editable": true, "source": "template",
					"start_frame": s.startFrame, "end_frame": s.endFrame,
					"start_seconds": roundFloat(s.start, 3), "end_seconds": roundFloat(s.end, 3),
					"keyframe_frame": keyFrame,
					"point":          map[string]any{"x": 0.5, "y": 0.5},
				},
			},
		}
		if s.cut != nil {
			scene["cut"] = map[string]any{
				"frame":        s.cut.Frame,
				"time_seconds": roundFloat(s.cut.Time, 3),
				"score":        roundFloat(s.cut.Score, 4),
				"confidence":   roundFloat(s.cut.Confidence, 3),
			}
		}
		scenes = append(scenes, scene)
	}
	return scenes
}

func (d *sceneDetection) result(output string) map[string]any {
	cuts := []map[string]any{}
	for _, c := range d.Cuts {
		cuts = append(cuts, map[string]any{
			"frame":        c.Frame,
			"time_seconds": roundFloat(c.Time, 3),
			"score":        roundFloat(c.Score, 4),
			"confidence":   roundFloat(c.Confidence, 3),
		})
	}
	return map[string]any{
		"scene_count":      len(d.Scenes),
		"scenes":           d.Scenes,
		"cuts":             cuts,
		"mode":             d.Mode,
		"method":           "ffmpeg",
		"fps":              roundFloat(d.FPS, 3),
		"duration_seconds": roundFloat(d.Duration, 3),
		"output":           output,
	}
}

func doSceneDetect(op string, data []byte) (any, []string, error) {
	return doSceneDetectContext(context.Background(), op, data)
}

func doSceneDetectContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r sceneDetectRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	input := r.Input
	if input == "" {
		input = r.InputPath
	}
	if input == "" {
		return nil, nil, failure("invalid_request", "input_path is required", nil)
	}
	if err := inputPath(input); err != nil {
		return nil, nil, err
	}

	mode := "threshold"
	switch r.Method {
	case "", "content", "threshold":
	case "adaptive":
		mode = "adaptive"
	default:
		return nil, nil, failure("invalid_request", "method must be content, threshold or adaptive", nil)
	}
	threshold := r.Threshold
	if threshold == 0 {
		threshold = 0.3
	}
	if !finite(threshold) || threshold <= 0 || threshold > 1 {
		return nil, nil, failure("invalid_request", "threshold must be between 0 and 1", nil)
	}
	minLen := r.MinSceneLengthSeconds
	if minLen <= 0 {
		minLen = 1.0
	}
	if !finite(minLen) {
		return nil, nil, failure("invalid_request", "min_scene_length_seconds must be finite", nil)
	}
	t, err := positiveTimeout(r.TimeoutSeconds, 120)
	if err != nil {
		return nil, nil, err
	}

	if op == "estimate" {
		return estimateResult([]string{"validate_input", "ffprobe_duration", "ffmpeg_scene_detect"}), nil, nil
	}

	det, err := detectScenes(ctx, input, t, sceneOptions{Mode: mode, Threshold: threshold, MinSceneLength: minLen})
	if err != nil {
		return nil, nil, err
	}
	result := det.result(r.OutputPath)

	if r.OutputPath != "" {
		if err := os.MkdirAll(filepath.Dir(r.OutputPath), 0755); err != nil {
			return nil, nil, failure("command_failed", "unable to create output directory", map[string]any{"error": err.Error()})
		}
		sceneData, _ := json.MarshalIndent(result, "", "  ")
		if err := os.WriteFile(r.OutputPath, sceneData, 0644); err != nil {
			return nil, nil, failure("command_failed", "unable to write scene output json", map[string]any{"error": err.Error()})
		}
	}

	return result, nil, nil
}

func roundFloat(val float64, precision int) float64 {
	ratio := 1.0
	for i := 0; i < precision; i++ {
		ratio *= 10.0
	}
	return float64(int64(val*ratio+0.5)) / ratio
}
