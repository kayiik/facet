package toolbox

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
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
			got, err := ffmpegCutSource(tc.cut, tc.input, 0)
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
