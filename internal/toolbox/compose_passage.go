package toolbox

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type passageOptions struct {
	FromSeconds      *float64 `json:"from_seconds,omitempty"`
	ToSeconds        *float64 `json:"to_seconds,omitempty"`
	FromFrame        *int     `json:"from_frame,omitempty"`
	ToFrame          *int     `json:"to_frame,omitempty"`
	PosterFrame      *int     `json:"poster_frame,omitempty"`
	PosterFadeFrames *int     `json:"poster_fade_frames,omitempty"`
	Shapes           []string `json:"shapes,omitempty"`
	DeliveryMode     bool     `json:"delivery_mode,omitempty"`
}

var passageShapes = map[string][2]int{
	"16:9": {1920, 1080}, "9:16": {1080, 1920}, "1:1": {1080, 1080}, "4:5": {1080, 1350},
}

var passageKeys = []string{
	"from_seconds", "to_seconds", "from_frame", "to_frame", "poster_frame", "poster_fade_frames", "shapes", "delivery_mode",
}

func (p passageOptions) sliced() bool {
	return p.FromSeconds != nil || p.ToSeconds != nil || p.FromFrame != nil || p.ToFrame != nil
}

func (p passageOptions) enabled() bool {
	return p.sliced() || p.PosterFrame != nil || p.PosterFadeFrames != nil || len(p.Shapes) > 0 || p.DeliveryMode
}

func (p passageOptions) validate() error {
	seconds := p.FromSeconds != nil || p.ToSeconds != nil
	frames := p.FromFrame != nil || p.ToFrame != nil
	if (seconds && (frames || p.FromSeconds == nil || p.ToSeconds == nil || *p.FromSeconds < 0 || *p.ToSeconds <= *p.FromSeconds)) ||
		(frames && (p.FromFrame == nil || p.ToFrame == nil || *p.FromFrame < 0 || *p.ToFrame <= *p.FromFrame)) {
		return failure("invalid_request", "supply one increasing nonnegative from/to pair in seconds or frames", nil)
	}
	if (p.PosterFrame != nil && *p.PosterFrame < 0) ||
		(p.PosterFadeFrames != nil && (p.PosterFrame == nil || *p.PosterFadeFrames < 1)) {
		return failure("invalid_request", "poster_frame must be nonnegative and poster_fade_frames must be positive with a poster_frame", nil)
	}
	seen := map[string]bool{}
	for _, shape := range p.Shapes {
		if _, ok := passageShapes[shape]; !ok || seen[shape] {
			return failure("invalid_request", "shapes must be unique values from 16:9, 9:16, 1:1, and 4:5", nil)
		}
		seen[shape] = true
	}
	return nil
}

func (p passageOptions) frameRange(fps float64, total int) (from, to int, err error) {
	from, to = 0, total
	if p.FromFrame != nil {
		from, to = *p.FromFrame, *p.ToFrame
	} else if p.FromSeconds != nil {
		start, end := *p.FromSeconds*fps, *p.ToSeconds*fps
		if end > float64(total)+1e-6 || math.Abs(start-math.Round(start)) > 1e-6 || math.Abs(end-math.Round(end)) > 1e-6 {
			return 0, 0, failure("invalid_request", "passage times must land on frame boundaries within the composition", nil)
		}
		from, to = int(math.Round(start)), int(math.Round(end))
	}
	if from >= to || to > total || (p.PosterFrame != nil && *p.PosterFrame >= total) {
		return 0, 0, failure("invalid_request", "passage or poster frame falls outside the composition", nil)
	}
	return from, to, nil
}

func (p passageOptions) filename(master, shape string) string {
	dir := filepath.Dir(master)
	base := strings.TrimSuffix(filepath.Base(master), filepath.Ext(master))
	if shape != "" {
		base += "." + strings.ReplaceAll(shape, ":", "x")
	}
	if p.sliced() {
		if filepath.Base(dir) != "renders" {
			dir = filepath.Join(dir, "renders")
		}
		if p.FromFrame != nil {
			base += fmt.Sprintf(".%d-%d", *p.FromFrame, *p.ToFrame)
		} else {
			base += "." + strconv.FormatFloat(*p.FromSeconds, 'f', -1, 64) + "-" + strconv.FormatFloat(*p.ToSeconds, 'f', -1, 64)
		}
	}
	if !p.sliced() && shape == "" {
		return master
	}
	return filepath.Join(dir, base+".mp4")
}

func (p passageOptions) fade() int {
	if p.PosterFadeFrames != nil {
		return *p.PosterFadeFrames
	}
	return 6
}

func extractPassagePoster(ctx context.Context, timeout time.Duration, input string, frame int, output string) error {
	_, err := runCommandDirContext(ctx, timeout, "", "ffmpeg", "-v", "error", "-y", "-i", input, "-map", "0:v:0", "-vf",
		fmt.Sprintf("select=eq(n\\,%d)", frame), "-frames:v", "1", "-threads", "1", "-update", "1", output)
	return err
}

// finishPassage trims by decoded frame number and re-encodes only when the
// renderer could not emit the requested range or when adding the poster.
func finishPassage(ctx context.Context, timeout time.Duration, input, output, poster string, from, to, fade int, fps float64, trim, audio bool) error {
	args := []string{"-v", "error", "-y", "-filter_complex_threads", "1", "-i", input}
	video := "[0:v]"
	filter := ""
	if trim {
		filter = fmt.Sprintf("%strim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS[v];", video, from, to)
		video = "[v]"
	}
	if poster != "" {
		args = append(args, "-loop", "1", "-framerate", formatFloat(fps), "-i", poster)
		filter += fmt.Sprintf("[1:v]format=yuv420p[p];[p]%sblend=all_expr='A*max(0,1-T*%s/%d)+B*min(1,T*%s/%d)':shortest=1[out];",
			video, formatFloat(fps), fade, formatFloat(fps), fade)
		video = "[out]"
	}
	args = append(args, "-filter_complex", strings.TrimSuffix(filter, ";"))
	if video == "[v]" || video == "[out]" {
		args = append(args, "-map", video)
	}
	if audio {
		args = append(args, "-map", "0:a:0")
		if trim {
			args = append(args, "-af", fmt.Sprintf("atrim=start=%s:end=%s,asetpts=PTS-STARTPTS", formatFloat(float64(from)/fps), formatFloat(float64(to)/fps)), "-c:a", "aac")
		} else {
			args = append(args, "-c:a", "copy")
		}
	}
	args = append(args, "-c:v", "libx264", "-pix_fmt", "yuv420p", "-frames:v", strconv.Itoa(to-from), output)
	_, err := runCommandDirContext(ctx, timeout, "", "ffmpeg", args...)
	return err
}

func applyPassageDelivery(ctx context.Context, timeout time.Duration, path string, delivery bool) error {
	if !delivery {
		return nil
	}
	still, cleanup, err := temporaryOutput(path + ".png")
	if err != nil {
		return err
	}
	defer cleanup()
	if err := extractPassagePoster(ctx, timeout, path, 0, still); err != nil {
		return err
	}
	if !frameHasContentContext(ctx, still, 0) {
		return failure("output_validation_failed", "frame 0 is blank in delivery mode; select a visible poster_frame", nil)
	}
	return nil
}

// renderPostprocessedPassage serves renderers that only expose full-timeline
// capture. The temporary source is never published over the master.
func renderPostprocessedPassage(ctx context.Context, timeout time.Duration, output string, p passageOptions, render func(string) (any, []string, error)) (any, []string, error) {
	if err := outputPath(output, true, false); err != nil {
		return nil, nil, err
	}
	source, cleanup, err := temporaryOutput(output)
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()
	value, warnings, err := render(source)
	if err != nil {
		return nil, warnings, err
	}
	final := source
	if p.sliced() || p.PosterFrame != nil {
		total, fps, audio, err := passageStreamInfo(ctx, timeout, source)
		if err != nil {
			return nil, warnings, err
		}
		from, to, err := p.frameRange(fps, total)
		if err != nil {
			return nil, warnings, err
		}
		var poster string
		if p.PosterFrame != nil {
			var cleanupPoster func()
			poster, cleanupPoster, err = temporaryOutput(output + ".png")
			if err != nil {
				return nil, warnings, err
			}
			defer cleanupPoster()
			if err := extractPassagePoster(ctx, timeout, source, *p.PosterFrame, poster); err != nil {
				return nil, warnings, err
			}
		}
		var cleanupFinal func()
		final, cleanupFinal, err = temporaryOutput(output)
		if err != nil {
			return nil, warnings, err
		}
		defer cleanupFinal()
		if err := finishPassage(ctx, timeout, source, final, poster, from, to, p.fade(), fps, p.sliced(), audio); err != nil {
			return nil, warnings, err
		}
		if frames, _, _, err := passageStreamInfo(ctx, timeout, final); err != nil || frames != to-from {
			return nil, warnings, failure("output_validation_failed", "rendered passage frame count differs from the requested range", nil)
		}
	}
	if err := applyPassageDelivery(ctx, timeout, final, p.DeliveryMode); err != nil {
		return nil, warnings, err
	}
	if err := os.Rename(final, output); err != nil {
		return nil, warnings, failure("command_failed", "passage output could not be published", map[string]any{"error": bounded(err.Error())})
	}
	result := value.(map[string]any)
	result["output"] = output
	return result, warnings, nil
}

func renderPassageShapes(master string, p passageOptions, render func(shape, output string) (any, []string, error)) (any, []string, error) {
	if len(p.Shapes) == 0 {
		return render("", p.filename(master, ""))
	}
	var warnings []string
	outputs := map[string]string{}
	var result map[string]any
	for _, shape := range p.Shapes {
		output := p.filename(master, shape)
		value, w, err := render(shape, output)
		warnings = append(warnings, w...)
		if err != nil {
			return nil, warnings, err
		}
		if result == nil {
			result = value.(map[string]any)
		}
		outputs[shape] = output
	}
	result["outputs"] = outputs
	return result, warnings, nil
}

func passageStreamInfo(ctx context.Context, timeout time.Duration, path string) (int, float64, bool, error) {
	data, _, err := runCommandDirOutput(ctx, timeout, "", "ffprobe", "-v", "error", "-show_entries", "stream=codec_type,nb_frames,avg_frame_rate", "-of", "json", path)
	var facts struct {
		Streams []struct {
			Type   string `json:"codec_type"`
			Frames string `json:"nb_frames"`
			Rate   string `json:"avg_frame_rate"`
		} `json:"streams"`
	}
	if err != nil || json.Unmarshal(data, &facts) != nil {
		return 0, 0, false, failure("output_validation_failed", "unable to measure render frames", nil)
	}
	var frames int
	var fps float64
	var audio bool
	for _, s := range facts.Streams {
		if s.Type == "video" && fps == 0 {
			frames, _ = strconv.Atoi(s.Frames)
			fps = parseFPS(s.Rate)
		}
		audio = audio || s.Type == "audio"
	}
	if frames <= 0 || fps <= 0 {
		return 0, 0, false, failure("output_validation_failed", "video has no measurable frame count or rate", nil)
	}
	return frames, fps, audio, nil
}
