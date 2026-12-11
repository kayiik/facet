package toolbox

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

// objectiveReview opts into delivery checks. Text geometry is supplied in
// output pixels, and times are seconds on the reviewed video timeline.
type objectiveReview struct {
	Pace           float64         `json:"pace"`
	Text           []reviewText    `json:"text_blocks"`
	SafeZones      string          `json:"safe_zones_9x16"`
	AudioCues      []float64       `json:"audio_cues"`
	DeliveredFile  string          `json:"delivered_file"`
	StaticSections []staticSection `json:"static_sections,omitempty"`
}

// staticSection is a span of the video the caller declares intentionally
// static — a held title card, a frozen frame behind narration — so the
// dead-air gate excuses a freeze inside it instead of failing it. The
// declaration is echoed on the gate, so a freeze cannot be hidden silently.
type staticSection struct {
	Start float64 `json:"start_sec"`
	End   float64 `json:"end_sec"`
}

type reviewText struct {
	Text         string  `json:"text"`
	Start        float64 `json:"start_sec"`
	RevealEnd    float64 `json:"reveal_end_sec"`
	End          float64 `json:"end_sec"`
	X            float64 `json:"x"`
	Y            float64 `json:"y"`
	Width        float64 `json:"width"`
	Height       float64 `json:"height"`
	FontSize     float64 `json:"font_size_px"`
	LayoutExempt string  `json:"layout_exempt"`
}

func objectiveTextGates(req objectiveReview, width, height int, duration float64) []map[string]any {
	pace := req.Pace
	if pace == 0 {
		pace = 1
	}
	var reading, safeZones, layout string
	if pace < 0 {
		reading = "pace must be positive"
	}
	w, h := float64(width), float64(height)
	portrait := width*16 == height*9
	for i, block := range req.Text {
		label := fmt.Sprintf("text block %d", i+1)
		required := math.Max(.7, .3*float64(len(strings.Fields(block.Text)))*pace)
		visible := block.End - math.Max(block.Start, block.RevealEnd)
		if block.Start < 0 || block.End > duration || visible+1e-9 < required {
			reading = fmt.Sprintf("%s is readable for %.3fs, needs %.3fs within the video", label, visible, required)
		}
		if portrait && (block.Y < .14*h || block.Y+block.Height > .75*h || block.X+block.Width > .86*w) {
			safeZones = label + " intersects a social overlay"
		}
		active := 0
		for j, other := range req.Text {
			if other.Start <= block.Start && other.End > block.Start && strings.TrimSpace(other.LayoutExempt) == "" {
				active++
			}
			if j >= i || strings.TrimSpace(block.LayoutExempt) != "" || strings.TrimSpace(other.LayoutExempt) != "" {
				continue
			}
			if block.Start < other.End && other.Start < block.End &&
				block.X < other.X+other.Width && other.X < block.X+block.Width &&
				block.Y < other.Y+other.Height && other.Y < block.Y+block.Height {
				layout = label + " overlaps another text block"
			}
		}
		if active > 7 {
			layout = "more than seven text blocks are visible at once"
		}
		if strings.TrimSpace(block.LayoutExempt) == "" &&
			(block.X < 0 || block.Y < 0 || block.Width <= 0 || block.Height <= 0 ||
				block.X+block.Width > w || block.Y+block.Height > h ||
				block.FontSize < 28*math.Min(w, h)/1080) {
			layout = label + " is clipped, has invalid bounds, or uses undersized text"
		}
	}
	if req.SafeZones != "" && req.SafeZones != "warn" && req.SafeZones != "fail" {
		safeZones = "safe_zones_9x16 must be warn or fail"
	}
	safe := gate("safe_zones_9x16", safeZones == "", safeZones)
	if safeZones != "" && req.SafeZones == "warn" {
		safe["status"] = "warn"
	}
	return []map[string]any{
		gate("reading_time", reading == "", reading),
		safe,
		gate("layout_hygiene", layout == "", layout),
	}
}

var (
	freezeDurationRE = regexp.MustCompile(`freeze_duration:\s*([0-9.]+)`)
	freezeStartRE    = regexp.MustCompile(`freeze_start:\s*([0-9.]+)`)
	truePeakRE       = regexp.MustCompile(`(?m)^\s*Peak:\s*(-?\d+(?:\.\d+)?)\s+dBFS\s*$`)
)

func checkPosterAndFreezes(ctx context.Context, timeout time.Duration, input string, duration float64, staticSections []staticSection) (problem, note string) {
	frame, _, err := runCommandDirOutput(ctx, timeout, "", "ffmpeg", "-v", "error", "-threads", "1", "-i", input, "-map", "0:v:0", "-frames:v", "1", "-pix_fmt", "rgb24", "-threads", "1", "-f", "rawvideo", "-")
	if err != nil || len(frame) < 3 {
		return "unable to decode frame 0", ""
	}
	colors := map[uint16]int{}
	pixels := len(frame) / 3
	for i := 0; i+2 < len(frame); i += 3 {
		color := uint16(frame[i]>>4)<<8 | uint16(frame[i+1]>>4)<<4 | uint16(frame[i+2]>>4)
		colors[color]++
		if float64(colors[color]) > .95*float64(pixels) {
			return "frame 0 is more than 95% uniform", ""
		}
	}
	log, err := runCommandDirContext(ctx, timeout, "", "ffmpeg", "-hide_banner", "-nostats", "-i", input, "-map", "0:v:0", "-vf", "freezedetect=n=-60dB:d=2.5", "-an", "-f", "null", "-")
	if err != nil {
		return "unable to measure frozen frames", ""
	}
	// A freeze inside a declared static section is intentional, not dead
	// air; freezedetect times are approximate, so a quarter second of
	// slack is allowed on either side. Anything else over 2.5s fails,
	// exactly as before.
	inside := func(start, end float64) bool {
		const slack = 0.25
		for _, s := range staticSections {
			if start+slack >= s.Start && end-slack <= s.End {
				return true
			}
		}
		return false
	}
	report := string(log)
	if len(staticSections) != 0 {
		var spans []string
		for _, s := range staticSections {
			spans = append(spans, fmt.Sprintf("%g–%gs", s.Start, s.End))
		}
		note = "declared static sections: " + strings.Join(spans, ", ")
	}
	starts := freezeStartRE.FindAllStringSubmatch(report, -1)
	durations := freezeDurationRE.FindAllStringSubmatch(report, -1)
	for i, match := range durations {
		if parseFloat(match[1]) <= 2.5 {
			continue
		}
		if i < len(starts) {
			start, end := parseFloat(starts[i][1]), parseFloat(starts[i][1])+parseFloat(match[1])
			if inside(start, end) {
				note += fmt.Sprintf("; excused freeze %g–%gs", start, end)
				continue
			}
		}
		return "a static freeze exceeds 2.5s", note
	}
	if len(starts) > strings.Count(report, "freeze_end:") && duration-parseFloat(starts[len(starts)-1][1]) > 2.5 {
		start := parseFloat(starts[len(starts)-1][1])
		if inside(start, duration) {
			note += fmt.Sprintf("; excused freeze %g–%gs", start, duration)
			return "", note
		}
		return "a static freeze at the end exceeds 2.5s", note
	}
	return "", note
}

func checkAudioSync(ctx context.Context, timeout time.Duration, input string, cues []float64) string {
	durations, _, err := runCommandDirOutput(ctx, timeout, "", "ffprobe", "-v", "error", "-show_entries", "stream=codec_type,duration", "-of", "json", input)
	var report struct {
		Streams []struct {
			CodecType string `json:"codec_type"`
			Duration  string `json:"duration"`
		} `json:"streams"`
	}
	if err != nil || json.Unmarshal(durations, &report) != nil {
		return "unable to measure stream durations"
	}
	var video, audio float64
	var foundVideo, foundAudio bool
	for _, stream := range report.Streams {
		switch {
		case stream.CodecType == "video" && !foundVideo:
			video, foundVideo = parseFloat(stream.Duration), true
		case stream.CodecType == "audio" && !foundAudio:
			audio, foundAudio = parseFloat(stream.Duration), true
		}
	}
	if video <= 0 || audio <= 0 || math.Abs(video-audio) > .150+1e-9 {
		return "audio and video durations are missing or differ by more than 150 ms"
	}
	log, err := runCommandDirContext(ctx, timeout, "", "ffmpeg", "-hide_banner", "-nostats", "-i", input, "-map", "0:a:0", "-af", "ebur128=peak=true", "-vn", "-f", "null", "-")
	if err != nil {
		return "unable to measure audio true peak"
	}
	peak := truePeakRE.FindStringSubmatch(string(log))
	if len(peak) == 0 || parseFloat(peak[1]) <= -70 {
		return "audio is silent or below -70 dBTP"
	}
	if parseFloat(peak[1]) > -1 {
		return "audio true peak exceeds -1 dBTP"
	}
	for _, cue := range cues {
		if cue < 0 || cue >= video {
			return "audio cue lies outside the video"
		}
		start := math.Max(0, cue-.100)
		// Keep the decoded timeline aligned with video time, including any
		// initial offset in the first audio stream.
		pcm, _, err := runCommandDirOutput(ctx, timeout, "", "ffmpeg", "-v", "error", "-i", input, "-ss", formatFloat(start), "-t", "0.2", "-map", "0:a:0", "-af", "aresample=8000:first_pts=0", "-ac", "1", "-f", "s16le", "-")
		if err != nil || len(pcm) < 64 {
			return "unable to decode the audio cue window"
		}
		// Correlate the amplitude envelope with a rising step, comparing
		// equal 2 ms windows on either side of each possible attack.
		const window = 16
		energy := make([]float64, len(pcm)/2+1)
		for i := 1; i < len(energy); i++ {
			sample := float64(int16(binary.LittleEndian.Uint16(pcm[2*(i-1):])))
			energy[i] = energy[i-1] + sample*sample
		}
		best, attack := 0.0, 0
		for i := 0; i+window < len(energy); i++ {
			before := energy[i] - energy[max(0, i-window)]
			after := energy[i+window] - energy[i]
			score := math.Sqrt(after/window) - math.Sqrt(before/window)
			if score > best {
				best, attack = score, i
			}
		}
		if best < 10 || math.Abs(start+float64(attack)/8000-cue) > .020 {
			return fmt.Sprintf("no matching decoded audio attack within 20 ms of cue %.3fs", cue)
		}
	}
	return ""
}

func objectiveGates(ctx context.Context, timeout time.Duration, input string, facts map[string]any, req objectiveReview) []map[string]any {
	video := firstVideo(facts)
	if video == nil {
		return []map[string]any{gate("dead_air_and_poster", false, "output has no video stream")}
	}
	width, height := video["width"].(int), video["height"].(int)
	rotation, _ := video["rotation"].(int)
	if rotation%180 != 0 {
		width, height = height, width
	}
	duration := facts["format"].(map[string]any)["duration"].(float64)
	gates := objectiveTextGates(req, width, height, duration)
	poster, posterNote := checkPosterAndFreezes(ctx, timeout, input, duration, req.StaticSections)
	audio := checkAudioSync(ctx, timeout, input, req.AudioCues)
	chain := "delivered_file is required"
	if req.DeliveredFile != "" {
		delivered, _, err := probeWithContext(ctx, req.DeliveredFile, timeout)
		switch {
		case err != nil:
			chain = "unable to inspect the delivered file"
		case delivered["sha256"] != facts["sha256"]:
			chain = "delivered SHA-256 differs from reviewed SHA-256"
		default:
			chain = ""
		}
	}
	deadAir := gate("dead_air_and_poster", poster == "", poster)
	if posterNote != "" {
		// The declaration is echoed on the gate, so a caller excusing a
		// freeze says so in the open.
		deadAir["note"] = posterNote
	}
	return append(gates, deadAir,
		gate("audio_loudness_and_sync", audio == "", audio), gate("byte_chain", chain == "", chain))
}

func objectiveReviewStatus(gates []map[string]any, warnings []string) string {
	status := "pass"
	if len(warnings) > 0 {
		status = "warn"
	}
	for _, g := range gates {
		switch g["status"] {
		case "fail":
			return "fail"
		case "warn":
			status = "warn"
		}
	}
	return status
}

func objectiveReviewSchema() map[string]any {
	return describedSchema(objectSchema([]string{"delivered_file", "text_blocks"}, map[string]any{
		"delivered_file":  describedSchema(stringSchema(), "Delivered MP4 to compare by SHA-256."),
		"pace":            describedSchema(numberSchema(), "Positive reading-time multiplier. Defaults to 1."),
		"safe_zones_9x16": describedSchema(enumSchema("warn", "fail"), "Severity for vertical social overlay collisions. Defaults to fail."),
		"audio_cues":      describedSchema(numberArraySchema(), "Expected decoded audio attacks, in seconds on the video timeline."),
		"static_sections": describedSchema(objectArraySchema([]string{"start_sec", "end_sec"}, map[string]any{
			"start_sec": numberSchema(),
			"end_sec":   numberSchema(),
		}), "Spans declared intentionally static, such as a held title card: a freeze inside one passes the dead-air gate, and the declaration is echoed on the gate so it cannot hide a freeze silently. Thresholds are unchanged."),
		"text_blocks": objectArraySchema([]string{"text", "start_sec", "end_sec", "x", "y", "width", "height", "font_size_px"}, map[string]any{
			"text":           stringSchema(),
			"start_sec":      numberSchema(),
			"reveal_end_sec": describedSchema(numberSchema(), "Time at which the complete text becomes readable."),
			"end_sec":        numberSchema(),
			"x":              numberSchema(), "y": numberSchema(), "width": numberSchema(), "height": numberSchema(),
			"font_size_px":  numberSchema(),
			"layout_exempt": describedSchema(stringSchema(), "Reason for exempting this block from layout hygiene."),
		}),
	}), "Enable six objective delivery gates during review. Text bounds use output pixels and text times use seconds. Supply an empty text_blocks array for a video with no text.")
}
