package toolbox

import (
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The FFmpeg compose path must resolve each cut's source from the cut first
// and the top-level input_path second. When neither names a file the error
// must name the missing field and the cut index, not the generic message.
func TestFFmpegCutSource(t *testing.T) {
	tests := []struct {
		name    string
		cut     composeCut
		input   string
		want    string
		wantErr string
	}{
		{name: "per-cut source wins", cut: composeCut{Source: "cut.mp4"}, input: "top.mp4", want: "cut.mp4"},
		{name: "top-level input_path is the default", cut: composeCut{}, input: "top.mp4", want: "top.mp4"},
		{name: "neither names a file", cut: composeCut{}, input: "", wantErr: "edit_decisions.cuts[0].source is required"},
		{name: "whitespace is not a source", cut: composeCut{Source: "  "}, input: "", wantErr: "edit_decisions.cuts[0].source is required"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ffmpegCutSource(tc.cut, tc.input, "edit_decisions.cuts", 0)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("ffmpegCutSource() = %q, want error %q", got, tc.wantErr)
				}
				var tf *toolFailure
				if !asToolFailure(err, &tf) || tf.err.Code != "invalid_request" {
					t.Fatalf("error = %#v, want invalid_request", err)
				}
				if tf.err.Message != tc.wantErr || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %q, want %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("ffmpegCutSource() = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// A compose request that omits both the cut source and the top-level
// input_path fails before any FFmpeg process starts, with the specific field.
func TestFFmpegComposeMissingCutSourceError(t *testing.T) {
	output := filepath.Join(t.TempDir(), "out.mp4")
	request := map[string]any{
		"operation":   "render",
		"output_path": output,
		"edit_decisions": map[string]any{
			"render_runtime": "ffmpeg",
			"cuts": []any{
				map[string]any{"in_seconds": 0, "out_seconds": 1},
			},
		},
	}
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = doVideoCompose("run", data)
	if err == nil {
		t.Fatal("compose without a cut source succeeded")
	}
	var tf *toolFailure
	if !asToolFailure(err, &tf) {
		t.Fatalf("error = %#v, want a toolFailure", err)
	}
	if tf.err.Code != "invalid_request" {
		t.Fatalf("code = %q, want invalid_request", tf.err.Code)
	}
	if !strings.Contains(tf.err.Message, "edit_decisions.cuts[0].source is required") {
		t.Fatalf("message = %q, want it to name edit_decisions.cuts[0].source", tf.err.Message)
	}
}

func TestFFmpegComposeMediaCutsAndOutputSize(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	input := filepath.Join(dir, "input.mp4")
	ffmpeg(t, "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=160x90:rate=30:duration=3",
		"-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo:d=3",
		"-c:v", "libx264", "-c:a", "aac", input)
	cuts := []composeCut{{OutSeconds: 1}, {InSeconds: 2, OutSeconds: 3}}
	for _, nested := range []bool{false, true} {
		name := "top-level cuts"
		if nested {
			name = "nested edit decisions"
		}
		t.Run(name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "vertical.mp4")
			request := map[string]any{
				"operation": "render", "input_path": input, "output_path": output,
				"width": 90, "height": 160, "fps": 24,
			}
			if nested {
				request["edit_decisions"] = map[string]any{"render_runtime": "ffmpeg", "cuts": cuts}
			} else {
				request["render_runtime"] = "ffmpeg"
				request["cuts"] = cuts
			}
			data, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			result, _, err := doVideoCompose("run", data)
			if err != nil {
				t.Fatal(err)
			}
			if result.(map[string]any)["cut_count"] != 2 {
				t.Fatalf("expected both cuts in the result: %v", result)
			}
			facts, _, err := probe(output, 10*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			video := firstVideo(facts)
			if video["width"] != 90 || video["height"] != 160 || !hasAudio(facts) {
				t.Fatalf("expected a vertical edit with audio: %v", facts)
			}
			rate, _ := video["fps"].(float64)
			if math.Abs(rate-24) > 0.6 {
				t.Fatalf("expected 24 fps, got %v", rate)
			}
		})
	}
}

func TestFFmpegComposeRejectsConflictingRequests(t *testing.T) {
	for _, tc := range []struct {
		request string
		want    string
	}{
		{`{"render_runtime":"ffmpeg","edit_decisions":{"render_runtime":"remotion"}}`, "render_runtime conflicts"},
		{`{"render_runtime":"ffmpeg","composition":"Explainer","cuts":[{}]}`, "not scenes or a Remotion composition"},
		{`{"render_runtime":"ffmpeg","cuts":[{}],"edit_decisions":{"cuts":[{}]}}`, "either cuts or edit_decisions.cuts"},
		{`{"render_runtime":"ffmpeg","operation":"remotion_render","cuts":[{}]}`, "conflicts with render_runtime ffmpeg"},
		{`{"render_runtime":"ffmpeg","cuts":[{}],"width":91,"height":160}`, "even integers"},
		{`{"render_runtime":"ffmpeg","cuts":[{}],"height":160}`, "width and height must be supplied together"},
		{`{"render_runtime":"ffmpeg","cuts":[{}],"width":90,"height":160,"shapes":["9:16"]}`, "width and height for one output size or shapes"},
		{`{"render_runtime":"ffmpeg","cuts":[{}],"fps":0}`, "fps must be positive"},
	} {
		_, _, err := doVideoCompose("run", []byte(tc.request))
		var tf *toolFailure
		if !asToolFailure(err, &tf) || tf.err.Code != "invalid_request" || !strings.Contains(tf.err.Message, tc.want) {
			t.Errorf("request %s: wanted invalid_request naming %q, got %v", tc.request, tc.want, err)
		}
	}
}
