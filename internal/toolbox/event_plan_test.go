package toolbox

import (
	"math"
	"strings"
	"testing"
)

// The #175 mapping contract: an event_compile plan feeds video_compose
// directly through prepareComposerProps. These tests pin the consumed
// shapes (post composerAudio/composerCaptions conversion, i.e. what
// the composer contract receives) and every explicit refusal.

func acceptancePlan() map[string]any {
	return map[string]any{
		"mode": "full", "duration_seconds": 12.0,
		"sfx": []any{
			map[string]any{"id": "crowd-bed", "src": "crowd.wav", "role": "crowd", "at_seconds": 0.0, "volume": 0.1, "gain_db": -20.0, "duration_seconds": 12.0},
			map[string]any{"id": "kick", "src": "kick.wav", "role": "kick", "at_seconds": 4.0, "volume": 0.5011872336272722, "gain_db": -6.0, "duration_seconds": 0.3},
		},
		"music": []any{
			map[string]any{"id": "music", "src": "music.wav", "at_seconds": 0.0, "gain_db": -14.0, "duration_seconds": 12.0,
				"duck": map[string]any{"ranges": []any{[]any{5.2, 7.2}}, "level": 0.2}},
		},
		"overlays": []any{
			map[string]any{"id": "scoreboard", "start_seconds": 5.3, "end_seconds": 8.3, "text": "GOAL", "type": "stat_reveal"},
		},
		"captions": []any{
			map[string]any{"id": "cap-chip", "track": "main", "start_seconds": 4.0, "end_seconds": 5.0, "text": "He chips it..."},
			map[string]any{"id": "cap-goal", "track": "main", "start_seconds": 5.2, "end_seconds": 7.0, "text": "GOAL!"},
		},
		"dropped": []any{},
	}
}

func composeWithPlan(t *testing.T, plan map[string]any, extra map[string]any) (composerPlan, error) {
	t.Helper()
	raw := map[string]any{"event_plan": plan, "cuts": []any{
		map[string]any{"id": "base", "type": "text_card", "text": "Chip to Goal", "in_seconds": 0.0, "out_seconds": 12.0},
	}}
	for k, v := range extra {
		raw[k] = v
	}
	return prepareComposerProps(raw)
}

func TestEventPlanMapsToComposerProps(t *testing.T) {
	plan, err := composeWithPlan(t, acceptancePlan(), nil)
	if err != nil {
		t.Fatal(err)
	}
	props := plan.props
	if got := props["duration_seconds"]; got != 12.0 {
		t.Fatalf("duration_seconds = %v, want the plan's 12", got)
	}
	audio, ok := props["audio"].(map[string]any)
	if !ok {
		t.Fatalf("props has no audio: %v", props)
	}
	sfx, ok := audio["sfx"].([]any)
	if !ok || len(sfx) != 2 {
		t.Fatalf("audio.sfx = %v", audio["sfx"])
	}
	kick := sfx[1].(map[string]any)
	if kick["src"] != "kick.wav" || kick["atSeconds"] != 4.0 {
		t.Fatalf("kick cue = %v", kick)
	}
	if v := kick["volume"].(float64); math.Abs(v-0.5011872336272722) > 1e-12 {
		t.Fatalf("kick volume = %v, want gain_db -6 converted", v)
	}
	if _, has := kick["duration_seconds"]; has {
		t.Fatalf("sfx duration_seconds must not reach the composer: %v", kick)
	}
	music, ok := audio["music"].(map[string]any)
	if !ok {
		t.Fatalf("audio.music = %v", audio["music"])
	}
	if music["src"] != "music.wav" {
		t.Fatalf("music = %v", music)
	}
	if v := music["volume"].(float64); math.Abs(v-math.Pow(10, -14.0/20)) > 1e-12 {
		t.Fatalf("music volume = %v, want gain_db -14 converted (the music branch has no gain_db conversion)", v)
	}
	if _, has := music["gain_db"]; has {
		t.Fatalf("music gain_db must be converted, not passed through: %v", music)
	}
	duck, ok := music["duck"].(map[string]any)
	if !ok || duck["level"] != 0.2 {
		t.Fatalf("music duck = %v", music["duck"])
	}
	overlays, ok := props["overlays"].([]any)
	if !ok || len(overlays) != 1 {
		t.Fatalf("overlays = %v", props["overlays"])
	}
	ov := overlays[0].(map[string]any)
	if ov["type"] != "stat_reveal" || ov["text"] != "GOAL" || ov["in_seconds"] != 5.3 || ov["out_seconds"] != 8.3 {
		t.Fatalf("overlay = %v", ov)
	}
	captions, ok := props["captions"].(map[string]any)
	if !ok {
		t.Fatalf("captions = %v", props["captions"])
	}
	words, ok := captions["words"].([]any)
	if !ok || len(words) != 4 {
		t.Fatalf("caption words = %v", captions["words"])
	}
	first := words[0].(map[string]any)
	if first["word"] != "He" || first["startMs"] != 4000.0 {
		t.Fatalf("first word = %v, want the cue onset preserved exactly", first)
	}
	// Cue 1: 3 words over [4.0, 5.0); cue 2: 1 word over [5.2, 7.0).
	third := words[2].(map[string]any)
	if third["word"] != "it..." || third["pageBreakAfter"] != true {
		t.Fatalf("cue-final word = %v, want a page break after each cue", third)
	}
	goal := words[3].(map[string]any)
	if goal["word"] != "GOAL!" || goal["startMs"] != 5200.0 || goal["endMs"] != 7000.0 || goal["pageBreakAfter"] != true {
		t.Fatalf("goal word = %v", goal)
	}
}

func TestEventPlanSilentModeHasNoAudio(t *testing.T) {
	plan := acceptancePlan()
	plan["mode"] = "silent"
	plan["sfx"] = []any{}
	plan["music"] = []any{}
	got, err := composeWithPlan(t, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, has := got.props["audio"]; has {
		t.Fatalf("silent plan must produce no audio props: %v", got.props["audio"])
	}
	if _, has := got.props["overlays"]; !has {
		t.Fatal("silent plan still supplies overlays")
	}
	if _, has := got.props["captions"]; !has {
		t.Fatal("silent plan still supplies captions")
	}
}

func TestEventPlanRefusals(t *testing.T) {
	mutate := func(f func(map[string]any)) map[string]any {
		p := acceptancePlan()
		f(p)
		return p
	}
	cases := []struct {
		name  string
		plan  map[string]any
		extra map[string]any
		want  string
	}{
		{"music starts late", mutate(func(p map[string]any) {
			p["music"].([]any)[0].(map[string]any)["at_seconds"] = 1.5
		}), nil, "starts at 1.5 s"},
		{"music ends early", mutate(func(p map[string]any) {
			p["music"].([]any)[0].(map[string]any)["duration_seconds"] = 8.0
		}), nil, "no music stop"},
		{"two music entries", mutate(func(p map[string]any) {
			p["music"] = append(p["music"].([]any), map[string]any{"id": "m2", "src": "m2.wav", "at_seconds": 0.0, "gain_db": -14.0})
		}), nil, "single music track"},
		{"overlay x", mutate(func(p map[string]any) {
			p["overlays"].([]any)[0].(map[string]any)["x"] = 0.5
		}), nil, "sets x"},
		{"overlay opacity", mutate(func(p map[string]any) {
			p["overlays"].([]any)[0].(map[string]any)["opacity"] = 0.8
		}), nil, "sets opacity"},
		{"overlay path", mutate(func(p map[string]any) {
			o := p["overlays"].([]any)[0].(map[string]any)
			delete(o, "text")
			o["path"] = "score.png"
		}), nil, "names a path"},
		{"overlay no type", mutate(func(p map[string]any) {
			delete(p["overlays"].([]any)[0].(map[string]any), "type")
		}), nil, "declares no type"},
		{"overlay provider_chip", mutate(func(p map[string]any) {
			p["overlays"].([]any)[0].(map[string]any)["type"] = "provider_chip"
		}), nil, "providers list"},
		{"caption second track", mutate(func(p map[string]any) {
			p["captions"].([]any)[0].(map[string]any)["track"] = "signs"
		}), nil, "single caption stream"},
		{"direct audio too", acceptancePlan(), map[string]any{"audio": map[string]any{}}, "cannot be combined"},
		{"duration mismatch", acceptancePlan(), map[string]any{"duration_seconds": 9.0}, "disagrees"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := composeWithPlan(t, c.plan, c.extra)
			if err == nil {
				t.Fatalf("expected a refusal containing %q, got success", c.want)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("refusal %q does not mention %q", err.Error(), c.want)
			}
		})
	}
}
