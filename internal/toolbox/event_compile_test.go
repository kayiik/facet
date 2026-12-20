package toolbox

import (
	"context"
	"encoding/json"
	"math"
	"testing"
)

// The #129 acceptance fixture: a 12 s football beat on one clock. The
// chip at 4.0 s is the anchor event; the goal is chained after it, the
// celebration after the goal. Movement, kick, crowd and music sounds,
// one ducking window, the scoreboard overlay and two captions all hang
// off those events.
func eventFixture(chipAt float64) eventCompileRequest {
	return eventCompileRequest{
		DurationSeconds: 12,
		Events: []eventDecl{
			{ID: "move", AtSeconds: f64(0)},
			{ID: "chip", AtSeconds: f64(chipAt)},
			{ID: "goal", After: "chip", OffsetSeconds: 1.2},
			{ID: "celebrate", After: "goal", OffsetSeconds: 0.8},
		},
		Sounds: []eventSound{
			{ID: "crowd-bed", Event: "move", Src: "crowd.wav", Role: "crowd", DurationSeconds: 12, GainDB: -20},
			{ID: "steps", Event: "move", Src: "steps.wav", Role: "movement", DurationSeconds: 3.8, GainDB: -24},
			{ID: "kick", Event: "chip", Src: "kick.wav", Role: "kick", DurationSeconds: 0.3, GainDB: -6},
			{ID: "cheer", Event: "goal", Src: "cheer.wav", Role: "crowd", DurationSeconds: 2.5, GainDB: -10},
			{ID: "music", Event: "move", Src: "music.wav", Role: "music", DurationSeconds: 12, GainDB: -14},
		},
		Ducking:  []eventDuck{{Event: "goal", DurationSeconds: 2.0, Level: 0.2}},
		Overlays: []eventOverlay{{ID: "scoreboard", Event: "goal", OffsetSeconds: 0.1, DurationSeconds: 3.0, Text: "GOAL", Type: "stat_reveal"}},
		Captions: []eventCaption{
			{ID: "cap-chip", Event: "chip", Text: "He chips it...", DurationSeconds: 1.0},
			{ID: "cap-goal", Event: "goal", Text: "GOAL!", DurationSeconds: 1.8},
		},
	}
}

func f64(v float64) *float64 { return &v }

func compile(t *testing.T, r eventCompileRequest) map[string]any {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := doEventCompileContext(context.Background(), "run", data)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	return out.(map[string]any)
}

func compileErr(t *testing.T, r eventCompileRequest) error {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = doEventCompileContext(context.Background(), "run", data)
	if err == nil {
		t.Fatal("expected a refusal, got a compiled plan")
	}
	return err
}

func entries(t *testing.T, plan map[string]any, key string) []map[string]any {
	t.Helper()
	raw, ok := plan[key].([]map[string]any)
	if !ok {
		t.Fatalf("plan[%q] is %T, want []map[string]any", key, plan[key])
	}
	return raw
}

func byID(t *testing.T, list []map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, e := range list {
		id, _ := e["id"].(string)
		if _, dup := out[id]; dup {
			t.Fatalf("id %q appears more than once — a dependent must compile exactly once", id)
		}
		out[id] = e
	}
	return out
}

func nearSec(t *testing.T, got, want float64, what string) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}

func TestEventCompileFootballFixture(t *testing.T) {
	plan := compile(t, eventFixture(4.0))
	events := byID(t, entries(t, plan, "events"))
	nearSec(t, events["move"]["at_seconds"].(float64), 0, "move")
	nearSec(t, events["chip"]["at_seconds"].(float64), 4.0, "chip")
	nearSec(t, events["goal"]["at_seconds"].(float64), 5.2, "goal resolves through the chain")
	nearSec(t, events["celebrate"]["at_seconds"].(float64), 6.0, "celebrate resolves through two links")

	sfx := byID(t, entries(t, plan, "sfx"))
	if len(sfx) != 4 {
		t.Fatalf("sfx: got %d entries, want 4 (music is not an sfx cue)", len(sfx))
	}
	nearSec(t, sfx["kick"]["at_seconds"].(float64), 4.0, "kick lands on the chip")
	nearSec(t, sfx["cheer"]["at_seconds"].(float64), 5.2, "cheer lands on the goal")
	nearSec(t, sfx["kick"]["volume"].(float64), math.Pow(10, -6.0/20), "kick volume follows the composer conversion")

	music := byID(t, entries(t, plan, "music"))
	if len(music) != 1 {
		t.Fatalf("music: got %d entries, want 1", len(music))
	}
	duck, ok := music["music"]["duck"].(map[string]any)
	if !ok {
		t.Fatal("music entry carries no duck")
	}
	ranges := duck["ranges"].([]any)
	if len(ranges) != 1 {
		t.Fatalf("duck ranges: got %d, want 1", len(ranges))
	}
	r0 := ranges[0].([]float64)
	nearSec(t, r0[0], 5.2, "duck starts on the goal")
	nearSec(t, r0[1], 7.2, "duck ends after its duration")
	nearSec(t, duck["level"].(float64), 0.2, "duck level")

	overlays := byID(t, entries(t, plan, "overlays"))
	nearSec(t, overlays["scoreboard"]["start_seconds"].(float64), 5.3, "scoreboard follows the goal")
	nearSec(t, overlays["scoreboard"]["end_seconds"].(float64), 8.3, "scoreboard end")
	if got := overlays["scoreboard"]["type"]; got != "stat_reveal" {
		t.Fatalf("scoreboard type = %v, want the declared composer type carried through", got)
	}

	captions := byID(t, entries(t, plan, "captions"))
	nearSec(t, captions["cap-chip"]["start_seconds"].(float64), 4.0, "chip caption onset")
	nearSec(t, captions["cap-goal"]["start_seconds"].(float64), 5.2, "goal caption onset")

	checks := plan["checks"].(map[string]any)
	if checks["clipping_risk"].(bool) {
		t.Fatalf("peak %v must not risk clipping", checks["peak_linear"])
	}
	// Bed (0.1) + music (0.1995) + kick (0.5012) coincide at the chip.
	wantPeak := math.Pow(10, -20.0/20) + math.Pow(10, -14.0/20) + math.Pow(10, -6.0/20)
	if math.Abs(checks["peak_linear"].(float64)-wantPeak) > 1e-9 {
		t.Fatalf("peak_linear: got %v, want %v", checks["peak_linear"], wantPeak)
	}
	if gaps := checks["silence_gaps"].([]map[string]any); len(gaps) != 0 {
		t.Fatalf("silence_gaps: got %v, want none (bed and music cover the project)", gaps)
	}
	if dropped := entries(t, plan, "dropped"); len(dropped) != 0 {
		t.Fatalf("dropped: got %v, want none in full mode", dropped)
	}
}

// The acceptance property: a 200 ms shift of the chip moves every
// dependent — effects, goal, scoreboard — exactly once, by exactly the
// shift, and leaves the independently anchored sounds untouched.
func TestEventCompileChipShiftMovesDependentsExactlyOnce(t *testing.T) {
	base := compile(t, eventFixture(4.0))
	shifted := compile(t, eventFixture(4.2))
	const shift = 0.2

	moved := map[string]bool{"chip": true, "goal": true, "celebrate": true}
	for id, e := range byID(t, entries(t, shifted, "events")) {
		want := byID(t, entries(t, base, "events"))[id]["at_seconds"].(float64)
		if moved[id] {
			want += shift
		}
		nearSec(t, e["at_seconds"].(float64), want, "event "+id)
	}
	for _, key := range []string{"sfx", "overlays", "captions"} {
		before := byID(t, entries(t, base, key))
		after := byID(t, entries(t, shifted, key))
		if len(before) != len(after) {
			t.Fatalf("%s: count changed under the shift (%d -> %d) — a dependent fired twice or vanished", key, len(before), len(after))
		}
		for id, e := range after {
			b := before[id]
			for _, field := range []string{"at_seconds", "start_seconds"} {
				if bv, ok := b[field]; ok {
					want := bv.(float64)
					if id == "kick" || id == "cheer" || id == "scoreboard" || id == "cap-chip" || id == "cap-goal" {
						want += shift
					}
					nearSec(t, e[field].(float64), want, key+" "+id+" "+field)
				}
			}
			if ev, ok := e["end_seconds"]; ok {
				want := b["end_seconds"].(float64)
				if id == "scoreboard" || id == "cap-chip" || id == "cap-goal" {
					want += shift
				}
				nearSec(t, ev.(float64), want, key+" "+id+" end_seconds")
			}
		}
	}
	// The music is anchored to the move, not the chip: identical entry,
	// but its ducking window hangs off the goal, so it moves.
	bm := byID(t, entries(t, base, "music"))["music"]
	am := byID(t, entries(t, shifted, "music"))["music"]
	nearSec(t, am["at_seconds"].(float64), bm["at_seconds"].(float64), "music onset is not a chip dependent")
	bDuck := bm["duck"].(map[string]any)["ranges"].([]any)[0].([]float64)
	aDuck := am["duck"].(map[string]any)["ranges"].([]any)[0].([]float64)
	nearSec(t, aDuck[0], bDuck[0]+shift, "duck start moves with the goal")
	nearSec(t, aDuck[1], bDuck[1]+shift, "duck end moves with the goal")
}

func TestEventCompileSilentModeIsExplicit(t *testing.T) {
	r := eventFixture(4.0)
	r.Mode = "silent"
	plan := compile(t, r)
	if got := len(entries(t, plan, "sfx")); got != 0 {
		t.Fatalf("silent mode compiled %d sfx cues, want 0", got)
	}
	if got := len(entries(t, plan, "music")); got != 0 {
		t.Fatalf("silent mode compiled %d music entries, want 0", got)
	}
	dropped := entries(t, plan, "dropped")
	if len(dropped) != 5 {
		t.Fatalf("dropped: got %d, want all 5 sounds listed", len(dropped))
	}
	for _, d := range dropped {
		if d["reason"] != "mode silent" {
			t.Fatalf("dropped reason: got %v", d["reason"])
		}
	}
	// Visuals are not audio: overlays and captions still compile.
	if len(entries(t, plan, "overlays")) != 1 || len(entries(t, plan, "captions")) != 2 {
		t.Fatal("silent mode must still compile overlays and captions")
	}
	if gaps := plan["checks"].(map[string]any)["silence_gaps"].([]map[string]any); len(gaps) != 0 {
		t.Fatalf("silence in silent mode is intended, not a gap warning: %v", gaps)
	}
}

func TestEventCompileMusicOnlyMode(t *testing.T) {
	r := eventFixture(4.0)
	r.Mode = "music_only"
	plan := compile(t, r)
	if len(entries(t, plan, "music")) != 1 {
		t.Fatal("music_only must compile the music entry")
	}
	if len(entries(t, plan, "sfx")) != 0 {
		t.Fatal("music_only must not compile sfx cues")
	}
	if len(entries(t, plan, "dropped")) != 4 {
		t.Fatalf("dropped: got %d, want the 4 non-music sounds", len(entries(t, plan, "dropped")))
	}
	// A music bed that does not cover the project is an unintended
	// silent tail: refused, explicitly.
	r2 := eventFixture(4.0)
	r2.Mode = "music_only"
	for i := range r2.Sounds {
		if r2.Sounds[i].Role == "music" {
			r2.Sounds[i].DurationSeconds = 8
		}
	}
	if err := compileErr(t, r2); err == nil {
		t.Fatal("unreachable")
	}
}

func TestEventCompileOverlayTypeValidation(t *testing.T) {
	r := eventFixture(4.0)
	r.Overlays[0].Type = "lower_third"
	compileErr(t, r) // an overlay type outside the composer's union is refused
	r.Overlays[0].Type = ""
	plan := compile(t, r)
	overlays := entries(t, plan, "overlays")
	if _, has := overlays[0]["type"]; has {
		t.Fatal("an undeclared overlay type must stay absent — the compiler never invents one")
	}
}

func TestEventCompileRefusals(t *testing.T) {
	cases := map[string]func(r *eventCompileRequest){
		"cycle": func(r *eventCompileRequest) {
			r.Events = []eventDecl{{ID: "a", After: "b"}, {ID: "b", After: "a"}}
		},
		"unknown chain target": func(r *eventCompileRequest) {
			r.Events[1].After = "nope"
			r.Events[1].AtSeconds = nil
		},
		"both at and after": func(r *eventCompileRequest) {
			r.Events[1].After = "move"
		},
		"duplicate event id": func(r *eventCompileRequest) {
			r.Events = append(r.Events, eventDecl{ID: "chip", AtSeconds: f64(9)})
		},
		"event outside duration": func(r *eventCompileRequest) {
			r.Events[1].AtSeconds = f64(12.5)
		},
		"dependent on unknown event": func(r *eventCompileRequest) {
			r.Sounds[2].Event = "whistle"
		},
		"sound clips past duration": func(r *eventCompileRequest) {
			r.Sounds[3].DurationSeconds = 8 // cheer 5.2 + 8 > 12
		},
		"overlay clips past duration": func(r *eventCompileRequest) {
			r.Overlays[0].DurationSeconds = 7 // 5.3 + 7 > 12
		},
		"caption collision": func(r *eventCompileRequest) {
			r.Captions[0].DurationSeconds = 1.6 // chip caption 4.0..5.6 meets goal caption at 5.2
		},
		"ducking level mismatch": func(r *eventCompileRequest) {
			r.Ducking = append(r.Ducking, eventDuck{Event: "celebrate", DurationSeconds: 1, Level: 0.5})
		},
		"ducking without music": func(r *eventCompileRequest) {
			r.Sounds = r.Sounds[:4] // drop the music sound
		},
		"bad role": func(r *eventCompileRequest) {
			r.Sounds[0].Role = "announcer"
		},
		"bad mode": func(r *eventCompileRequest) {
			r.Mode = "loud"
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := eventFixture(4.0)
			mutate(&r)
			compileErr(t, r)
		})
	}
}

func TestEventCompileSilenceGapWarning(t *testing.T) {
	r := eventFixture(4.0)
	// Remove the two full-length beds: coverage becomes islands, and the
	// tail after the cheer is unintended silence in full mode.
	r.Sounds = []eventSound{r.Sounds[2], r.Sounds[3]}
	r.Ducking = nil
	plan := compile(t, r)
	gaps := plan["checks"].(map[string]any)["silence_gaps"].([]map[string]any)
	if len(gaps) == 0 {
		t.Fatal("expected silence gap warnings for the uncovered spans")
	}
	last := gaps[len(gaps)-1]
	nearSec(t, last["start_seconds"].(float64), 7.7, "final gap starts when the cheer ends")
	nearSec(t, last["end_seconds"].(float64), 12, "final gap runs to the project end")
}

// The compiled sfx cues must match what the existing composer conversion
// produces from the same declarations (same onset, same volume), so the
// plan drops into the current route without a second interpretation.
func TestEventCompileComposerParity(t *testing.T) {
	plan := compile(t, eventFixture(4.0))
	out, err := composerAudio(map[string]any{"sfx": []any{
		map[string]any{"src": "kick.wav", "at_seconds": 4.0, "gain_db": -6.0},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cue := out["sfx"].([]any)[0].(map[string]any)
	kick := byID(t, entries(t, plan, "sfx"))["kick"]
	nearSec(t, cue["atSeconds"].(float64), kick["at_seconds"].(float64), "composer onset matches the plan")
	nearSec(t, cue["volume"].(float64), kick["volume"].(float64), "composer volume matches the plan")
}

// Determinism is claimed for this tool, so it is measured here: the
// same request compiled twice must produce byte-identical output.
func TestEventCompileDeterministic(t *testing.T) {
	data, err := json.Marshal(eventFixture(4.0))
	if err != nil {
		t.Fatal(err)
	}
	var runs [][]byte
	for i := 0; i < 2; i++ {
		out, _, err := doEventCompileContext(context.Background(), "run", data)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		runs = append(runs, b)
	}
	if string(runs[0]) != string(runs[1]) {
		t.Fatal("event_compile is not deterministic")
	}
	if !Deterministic("event_compile") {
		t.Fatal("event_compile must be registered deterministic")
	}
}
