package facet_test

import (
	"regexp"
	"sort"
	"strings"
	"testing"

	facet "github.com/kayiik/facet"
	"github.com/kayiik/facet/internal/toolbox"
)

// toolLike matches a backticked name that reads like a tool: snake_case with a
// tool-shaped ending.
var toolLike = regexp.MustCompile("`([a-z][a-z0-9]*(?:_[a-z0-9]+)*_(?:tts|image|video|compose|check|review|mix|mixer|gen|burn|probe|sample|sampler|detect|cutter|grade|edit|trimmer|stitch|search|library|selector|qa|transcribe|capture|record|recorder|export|music|sfx|enhance|reframe|energy|avatar))`")

// retired names an agent might be tempted to call because OpenMontage has
// them; Facet's guidance must not name them as tools.
var retired = []string{"transcriber", "tts_selector", "audio_mixer", "frame_sampler", "export_bundle", "remotion_caption_burn", "web_capture", "screen_record", "audio_energy", "audio_enhance", "auto_reframe", "music_gen"}

var planningTools = map[string]bool{
	"tools_list": true, "describe": true, "estimate": true, "capabilities": true,
	"pipelines_list": true, "pipeline_describe": true, "guidance": true,
}

func TestGuidanceNamesOnlyRealTools(t *testing.T) {
	known := map[string]bool{}
	for _, name := range toolbox.Names() {
		known[name] = true
	}
	for name := range planningTools {
		known[name] = true
	}
	// Record names (final_review, source_media_review), a video_stitch
	// operation and a request field share the tool-like shape.
	for _, file := range facet.GuidanceFiles("schemas/artifacts") {
		known[strings.TrimSuffix(strings.TrimPrefix(file, "schemas/artifacts/"), ".schema.json")] = true
	}
	for _, term := range []string{"preview_stitch", "reference_image"} {
		known[term] = true
	}
	problems := map[string][]string{}
	for _, file := range facet.GuidanceFiles("") {
		if strings.HasPrefix(file, "guidance/vendor/") || strings.HasPrefix(file, "schemas/") {
			continue // third-party knowledge and record schemas name their own fields
		}
		body, err := facet.Guidance(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range toolLike.FindAllStringSubmatch(body, -1) {
			if !known[m[1]] {
				problems[m[1]] = append(problems[m[1]], file)
			}
		}
		for _, name := range retired {
			if strings.Contains(body, "`"+name+"`") {
				problems[name] = append(problems[name], file)
			}
		}
	}
	if len(problems) > 0 {
		var lines []string
		for name, files := range problems {
			sort.Strings(files)
			lines = append(lines, name+": "+strings.Join(dedupe(files), ", "))
		}
		sort.Strings(lines)
		t.Fatalf("guidance names tools Facet does not have:\n%s", strings.Join(lines, "\n"))
	}
}

func TestToolKnowledgePointersExist(t *testing.T) {
	for _, name := range toolbox.Names() {
		for _, path := range toolbox.ToolMeta(name).Knowledge {
			if _, err := facet.Guidance(path); err != nil {
				t.Errorf("%s points to %s: %v", name, path, err)
			}
		}
	}
}

// The critic runs as a separate agent and has stalled hosts waiting on a
// background completion. Its guidance must require a synchronous or bounded
// wait, name the record files as the authoritative result, and tell the
// producer how to recover from a timeout without adding a third round.
// Recovery must also quarantine stale records, refuse overlapping critics and
// bind a newly written complete record to the current stage, round and output.
func TestCriticGuidanceBoundsWaitAndRecoversFromRecord(t *testing.T) {
	for _, tc := range []struct {
		file      string
		required  []string
		forbidden []string
	}{
		{
			file: "skills/facet/SKILL.md",
			required: []string{
				"synchronously",
				"background task",
				"bound the wait",
				"timeout",
				"never wait indefinitely",
				"review-<stage>-<round>.json",
				"final_review.json",
				"read those record paths from disk",
				"missing or incomplete",
				"stop and report",
				"two-round ceiling",
				"only one critic active",
				"can no longer write into the project",
				"quarantine",
				"target paths absent",
				"newly written",
				"current stage, round and artifact",
				"`subject` matching the current review",
				"both the stage record and `final_review.json` are required",
				"`metadata.output_sha256`",
				"measured `sha256`",
				"never accept one as a substitute for the other",
				"stale or mismatched",
			},
			forbidden: []string{
				"use a complete record if it exists",
			},
		},
		{
			file: "guidance/stages/review.md",
			required: []string{
				"synchronously",
				"background task",
				"bounded timeout",
				"never wait indefinitely",
				"review-<stage>-<round>.json",
				"final_review.json",
				"read those record paths from disk",
				"missing or incomplete",
				"stop and report",
				"third round",
				"round 1 / round 2 ceiling",
				"never overlap critic invocations",
				"can no longer write into the project",
				"quarantine",
				"target paths absent",
				"newly written",
				"current stage, round and artifact",
				"`subject` equal to the reviewed record or render path",
				"both the stage record `review-review-<round>.json` and `final_review.json` are required",
				"`metadata.output_sha256`",
				"measured `sha256`",
				"never accept one record as a substitute for the other",
				"stale, from another stage, round or artifact",
				"does not match the current artifact digest",
			},
			forbidden: []string{
				"if the record exists and is complete, use its verdict",
			},
		},
		{
			file: "agents/facet-critic.md",
			required: []string{
				"at most two rounds per stage",
				"write the record before returning",
				"one turn",
				"do not wait on the producer",
				"review-<stage>-<round>.json",
				"final_review.json",
				"same turn",
				"claiming it was written",
				"`subject` to the exact path of the record or render you reviewed",
				"`round` set to this round",
				"`metadata.output_sha256` set to the render's measured `sha256` from `media_probe`",
			},
		},
	} {
		body, err := facet.Guidance(tc.file)
		if err != nil {
			t.Fatal(err)
		}
		lower := strings.ToLower(body)
		for _, phrase := range tc.required {
			if !strings.Contains(lower, strings.ToLower(phrase)) {
				t.Errorf("%s: bounded critic guidance is missing %q", tc.file, phrase)
			}
		}
		for _, phrase := range tc.forbidden {
			if strings.Contains(lower, strings.ToLower(phrase)) {
				t.Errorf("%s: stale-record recovery rule is still present: %q", tc.file, phrase)
			}
		}
	}
}

func dedupe(values []string) []string {
	var out []string
	for i, v := range values {
		if i == 0 || v != values[i-1] {
			out = append(out, v)
		}
	}
	return out
}
