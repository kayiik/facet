package toolbox

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
)

// event_compile is the M4.2 event clock (facet#129): events are declared
// once — absolutely (at_seconds) or chained (after + offset_seconds) —
// resolved once, and every dependent is compiled from that single
// resolution: sound cues for the existing mixer/composer (movement,
// kick, crowd, music roles, with ducking ranges), overlay windows
// (scoreboard) in the compose overlay shape, and caption onsets in
// subtitle cue shape. Because a dependent's time is always its event's
// resolved time plus its own offset, shifting one event (the chip, by
// 200 ms) moves every dependent exactly once and nothing else.
//
// Modes are explicit. "full" compiles everything. "silent" compiles no
// audio at all: suppressed sounds are listed in dropped, never quietly
// vanished, while overlays and captions still compile. "music_only"
// keeps only the music role and requires the music to cover the whole
// project, so a music-only project cannot end up with an unintended
// silent tail.
//
// Checks are part of the compile, not an afterthought: a window that
// would clip past the project duration, a caption collision on a track,
// an unresolvable or cyclic event chain is a refusal (a cue that lands
// nowhere would cut on a guess). The peak simultaneous gain is reported
// (with clipping_risk) rather than refused — the mixer's loudness stage
// owns that call — and unintended-silence gaps in full mode are
// reported as warnings. The tool reads only its request: no media is
// opened, written or modified, so the original clip is unchanged by
// construction. Pure, deterministic, local, no charge.
//
// The compiled plan is consumed natively by video_compose's event_plan
// input (see expandEventPlan in compose_props.go): sfx cues, the music
// entry with its duck, overlay windows and caption cues map onto the
// composer's own shapes there, and anything this plan can express that
// the composer cannot honor is refused at that boundary rather than
// silently dropped. A sound's duration_seconds is the compiler's
// coverage window (it drives the silence and peak checks); the
// composer plays each source in full from its onset.

type eventDecl struct {
	ID            string   `json:"id"`
	AtSeconds     *float64 `json:"at_seconds,omitempty"`
	After         string   `json:"after,omitempty"`
	OffsetSeconds float64  `json:"offset_seconds,omitempty"`
}

type eventSound struct {
	ID              string  `json:"id"`
	Event           string  `json:"event"`
	Src             string  `json:"src"`
	Role            string  `json:"role"`
	OffsetSeconds   float64 `json:"offset_seconds,omitempty"`
	DurationSeconds float64 `json:"duration_seconds,omitempty"`
	GainDB          float64 `json:"gain_db,omitempty"`
}

type eventOverlay struct {
	ID              string  `json:"id"`
	Event           string  `json:"event"`
	Path            string  `json:"path,omitempty"`
	Text            string  `json:"text,omitempty"`
	Type            string  `json:"type,omitempty"`
	OffsetSeconds   float64 `json:"offset_seconds,omitempty"`
	DurationSeconds float64 `json:"duration_seconds"`
	X               float64 `json:"x,omitempty"`
	Y               float64 `json:"y,omitempty"`
	Opacity         float64 `json:"opacity,omitempty"`
}

type eventCaption struct {
	ID              string  `json:"id"`
	Event           string  `json:"event"`
	Track           string  `json:"track,omitempty"`
	Text            string  `json:"text"`
	OffsetSeconds   float64 `json:"offset_seconds,omitempty"`
	DurationSeconds float64 `json:"duration_seconds"`
}

type eventDuck struct {
	Event           string  `json:"event"`
	OffsetSeconds   float64 `json:"offset_seconds,omitempty"`
	DurationSeconds float64 `json:"duration_seconds"`
	Level           float64 `json:"level,omitempty"`
}

type eventCompileRequest struct {
	DurationSeconds   float64        `json:"duration_seconds"`
	Mode              string         `json:"mode,omitempty"`
	SilenceGapSeconds float64        `json:"silence_gap_seconds,omitempty"`
	Events            []eventDecl    `json:"events"`
	Sounds            []eventSound   `json:"sounds,omitempty"`
	Overlays          []eventOverlay `json:"overlays,omitempty"`
	Captions          []eventCaption `json:"captions,omitempty"`
	Ducking           []eventDuck    `json:"ducking,omitempty"`
}

// composerOverlayTypes are the overlay types the native composer's
// Explainer contract accepts. An overlay declaration may name one so
// the compiled plan carries it into video_compose's event_plan
// ingestion; the compiler validates the value but never invents one.
var composerOverlayTypes = map[string]bool{
	"section_title": true, "stat_reveal": true, "hero_title": true, "provider_chip": true,
}

var eventRoles = map[string]bool{"movement": true, "kick": true, "crowd": true, "music": true, "sfx": true}

// resolveEventClock resolves every declared event to one absolute time.
// A chain that cycles, names an unknown event, or lands outside the
// project is a refusal: dependents compiled from a guessed time would
// be wrong everywhere at once.
func resolveEventClock(events []eventDecl, duration float64) (map[string]float64, error) {
	decls := map[string]eventDecl{}
	for _, e := range events {
		if strings.TrimSpace(e.ID) == "" {
			return nil, failure("invalid_request", "events entries need an id", nil)
		}
		if _, dup := decls[e.ID]; dup {
			return nil, failure("invalid_request", fmt.Sprintf("events repeats id %q", e.ID), nil)
		}
		if (e.AtSeconds == nil) == (e.After == "") {
			return nil, failure("invalid_request", fmt.Sprintf("event %q needs exactly one of at_seconds or after", e.ID), nil)
		}
		if e.AtSeconds != nil && !finite(*e.AtSeconds) {
			return nil, failure("invalid_request", fmt.Sprintf("event %q at_seconds must be finite", e.ID), nil)
		}
		if !finite(e.OffsetSeconds) {
			return nil, failure("invalid_request", fmt.Sprintf("event %q offset_seconds must be finite", e.ID), nil)
		}
		decls[e.ID] = e
	}
	resolved := map[string]float64{}
	var resolve func(id string, trail []string) (float64, error)
	resolve = func(id string, trail []string) (float64, error) {
		if t, ok := resolved[id]; ok {
			return t, nil
		}
		e, ok := decls[id]
		if !ok {
			return 0, failure("invalid_request", fmt.Sprintf("event chain names unknown event %q", id), nil)
		}
		for _, seen := range trail {
			if seen == id {
				return 0, failure("invalid_request", fmt.Sprintf("event chain cycles at %q", id), nil)
			}
		}
		var t float64
		if e.AtSeconds != nil {
			t = *e.AtSeconds
		} else {
			base, err := resolve(e.After, append(trail, id))
			if err != nil {
				return 0, err
			}
			t = base + e.OffsetSeconds
		}
		if t < 0 || t > duration {
			return 0, failure("invalid_request", fmt.Sprintf("event %q resolves to %g s, outside the project duration %g s", id, t, duration), nil)
		}
		resolved[id] = t
		return t, nil
	}
	for _, e := range events {
		if _, err := resolve(e.ID, nil); err != nil {
			return nil, err
		}
	}
	return resolved, nil
}

func doEventCompileContext(ctx context.Context, op string, data []byte) (any, []string, error) {
	var r eventCompileRequest
	if err := decode(data, &r); err != nil {
		return nil, nil, err
	}
	if op == "estimate" {
		return estimateResult([]string{"resolve_event_clock", "compile_sound_cues", "compile_overlays", "compile_captions", "check_collisions_and_clipping"}), nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !finite(r.DurationSeconds) || r.DurationSeconds <= 0 {
		return nil, nil, failure("invalid_request", "duration_seconds must be a positive finite number", nil)
	}
	mode := r.Mode
	if mode == "" {
		mode = "full"
	}
	if mode != "full" && mode != "silent" && mode != "music_only" {
		return nil, nil, failure("invalid_request", "mode must be full, silent or music_only", nil)
	}
	gapThreshold := r.SilenceGapSeconds
	if gapThreshold == 0 {
		gapThreshold = 2.0
	}
	if !finite(gapThreshold) || gapThreshold < 0 {
		return nil, nil, failure("invalid_request", "silence_gap_seconds must be finite and non-negative", nil)
	}
	if len(r.Events) == 0 {
		return nil, nil, failure("invalid_request", "events must declare at least one event", nil)
	}
	clock, err := resolveEventClock(r.Events, r.DurationSeconds)
	if err != nil {
		return nil, nil, err
	}
	eventTime := func(kind, id, event string) (float64, error) {
		t, ok := clock[event]
		if !ok {
			return 0, failure("invalid_request", fmt.Sprintf("%s %q names unknown event %q", kind, id, event), nil)
		}
		return t, nil
	}

	// Ducking ranges first: they attach to the compiled music, and their
	// level must be unambiguous (the composer duck carries one level).
	var duckRanges [][2]float64
	duckLevel := 0.25
	duckLevelSet := false
	for _, d := range r.Ducking {
		base, err := eventTime("ducking entry", d.Event, d.Event)
		if err != nil {
			return nil, nil, err
		}
		if !(d.DurationSeconds > 0) || !finite(d.DurationSeconds) || !finite(d.OffsetSeconds) {
			return nil, nil, failure("invalid_request", fmt.Sprintf("ducking on event %q needs a positive finite duration_seconds", d.Event), nil)
		}
		start := base + d.OffsetSeconds
		end := start + d.DurationSeconds
		if start < 0 || end > r.DurationSeconds {
			return nil, nil, failure("invalid_request", fmt.Sprintf("ducking on event %q window %g..%g s clips outside the project duration %g s", d.Event, start, end, r.DurationSeconds), nil)
		}
		level := d.Level
		if level == 0 {
			level = 0.25
		}
		if !finite(level) || level <= 0 || level > 1 {
			return nil, nil, failure("invalid_request", "ducking level must be in (0,1]", nil)
		}
		if duckLevelSet && level != duckLevel {
			return nil, nil, failure("invalid_request", "ducking entries must share one level", nil)
		}
		duckLevel, duckLevelSet = level, true
		duckRanges = append(duckRanges, [2]float64{start, end})
	}
	sort.Slice(duckRanges, func(i, j int) bool { return duckRanges[i][0] < duckRanges[j][0] })

	// Sounds. Every declared sound is compiled exactly once or listed in
	// dropped with the mode that suppressed it — never both, never none.
	type compiledSound struct {
		id, src, role string
		start, end    float64
		hasEnd        bool
		gainDB        float64
		volume        float64
	}
	var sounds []compiledSound
	var dropped []map[string]any
	seenSound := map[string]bool{}
	for _, s := range r.Sounds {
		if strings.TrimSpace(s.ID) == "" || strings.TrimSpace(s.Src) == "" {
			return nil, nil, failure("invalid_request", "sounds entries need an id and a src", nil)
		}
		if seenSound[s.ID] {
			return nil, nil, failure("invalid_request", fmt.Sprintf("sounds repeats id %q", s.ID), nil)
		}
		seenSound[s.ID] = true
		if !eventRoles[s.Role] {
			return nil, nil, failure("invalid_request", fmt.Sprintf("sound %q role must be one of movement, kick, crowd, music, sfx", s.ID), nil)
		}
		base, err := eventTime("sound", s.ID, s.Event)
		if err != nil {
			return nil, nil, err
		}
		if !finite(s.OffsetSeconds) || !finite(s.DurationSeconds) || s.DurationSeconds < 0 || !finite(s.GainDB) || s.GainDB < -60 || s.GainDB > 12 {
			return nil, nil, failure("invalid_request", fmt.Sprintf("sound %q needs finite offsets/duration and gain_db in [-60,12]", s.ID), nil)
		}
		start := base + s.OffsetSeconds
		if start < 0 || start > r.DurationSeconds {
			return nil, nil, failure("invalid_request", fmt.Sprintf("sound %q starts at %g s, outside the project duration %g s", s.ID, start, r.DurationSeconds), nil)
		}
		end := start
		hasEnd := s.DurationSeconds > 0
		if hasEnd {
			end = start + s.DurationSeconds
			if end > r.DurationSeconds {
				return nil, nil, failure("invalid_request", fmt.Sprintf("sound %q window %g..%g s clips outside the project duration %g s", s.ID, start, end, r.DurationSeconds), nil)
			}
		}
		if mode == "silent" || (mode == "music_only" && s.Role != "music") {
			dropped = append(dropped, map[string]any{"kind": "sound", "id": s.ID, "role": s.Role, "reason": "mode " + mode})
			continue
		}
		volume := math.Min(1, math.Pow(10, s.GainDB/20))
		sounds = append(sounds, compiledSound{id: s.ID, src: s.Src, role: s.Role, start: start, end: end, hasEnd: hasEnd, gainDB: s.GainDB, volume: volume})
	}
	if mode == "music_only" {
		covered := false
		for _, s := range sounds {
			if s.role == "music" && s.hasEnd && s.start <= 0 && s.end >= r.DurationSeconds {
				covered = true
			}
		}
		if !covered {
			return nil, nil, failure("invalid_request", "music_only requires a music sound whose declared window covers the whole project duration", nil)
		}
	}
	if len(duckRanges) > 0 && mode != "silent" {
		hasMusic := false
		for _, s := range sounds {
			if s.role == "music" {
				hasMusic = true
			}
		}
		if !hasMusic {
			return nil, nil, failure("invalid_request", "ducking declared but no music sound compiles in mode "+mode, nil)
		}
	}

	// Overlays (scoreboard and friends): windows in compose overlay shape.
	var overlays []map[string]any
	seenOverlay := map[string]bool{}
	for _, o := range r.Overlays {
		if strings.TrimSpace(o.ID) == "" {
			return nil, nil, failure("invalid_request", "overlays entries need an id", nil)
		}
		if seenOverlay[o.ID] {
			return nil, nil, failure("invalid_request", fmt.Sprintf("overlays repeats id %q", o.ID), nil)
		}
		seenOverlay[o.ID] = true
		base, err := eventTime("overlay", o.ID, o.Event)
		if err != nil {
			return nil, nil, err
		}
		if !(o.DurationSeconds > 0) || !finite(o.DurationSeconds) || !finite(o.OffsetSeconds) {
			return nil, nil, failure("invalid_request", fmt.Sprintf("overlay %q needs a positive finite duration_seconds", o.ID), nil)
		}
		start := base + o.OffsetSeconds
		end := start + o.DurationSeconds
		if start < 0 || end > r.DurationSeconds {
			return nil, nil, failure("invalid_request", fmt.Sprintf("overlay %q window %g..%g s clips outside the project duration %g s", o.ID, start, end, r.DurationSeconds), nil)
		}
		if o.Type != "" && !composerOverlayTypes[o.Type] {
			return nil, nil, failure("invalid_request", fmt.Sprintf("overlay %q type must be one of section_title, stat_reveal, hero_title, provider_chip (the native composer's overlay types)", o.ID), nil)
		}
		entry := map[string]any{"id": o.ID, "start_seconds": start, "end_seconds": end}
		if o.Path != "" {
			entry["path"] = o.Path
		}
		if o.Text != "" {
			entry["text"] = o.Text
		}
		if o.Type != "" {
			entry["type"] = o.Type
		}
		if o.X != 0 {
			entry["x"] = o.X
		}
		if o.Y != 0 {
			entry["y"] = o.Y
		}
		if o.Opacity != 0 {
			entry["opacity"] = o.Opacity
		}
		overlays = append(overlays, entry)
	}
	sort.Slice(overlays, func(i, j int) bool {
		if overlays[i]["start_seconds"] != overlays[j]["start_seconds"] {
			return overlays[i]["start_seconds"].(float64) < overlays[j]["start_seconds"].(float64)
		}
		return overlays[i]["id"].(string) < overlays[j]["id"].(string)
	})
	if overlays == nil {
		overlays = []map[string]any{}
	}

	// Captions: onsets in subtitle cue shape, collision-checked per track.
	type compiledCaption struct {
		id, track, text string
		start, end      float64
	}
	var captions []compiledCaption
	seenCaption := map[string]bool{}
	for _, c := range r.Captions {
		if strings.TrimSpace(c.ID) == "" || strings.TrimSpace(c.Text) == "" {
			return nil, nil, failure("invalid_request", "captions entries need an id and text", nil)
		}
		if seenCaption[c.ID] {
			return nil, nil, failure("invalid_request", fmt.Sprintf("captions repeats id %q", c.ID), nil)
		}
		seenCaption[c.ID] = true
		base, err := eventTime("caption", c.ID, c.Event)
		if err != nil {
			return nil, nil, err
		}
		if !(c.DurationSeconds > 0) || !finite(c.DurationSeconds) || !finite(c.OffsetSeconds) {
			return nil, nil, failure("invalid_request", fmt.Sprintf("caption %q needs a positive finite duration_seconds", c.ID), nil)
		}
		start := base + c.OffsetSeconds
		end := start + c.DurationSeconds
		if start < 0 || end > r.DurationSeconds {
			return nil, nil, failure("invalid_request", fmt.Sprintf("caption %q window %g..%g s clips outside the project duration %g s", c.ID, start, end, r.DurationSeconds), nil)
		}
		track := c.Track
		if track == "" {
			track = "main"
		}
		captions = append(captions, compiledCaption{id: c.ID, track: track, text: c.Text, start: start, end: end})
	}
	sort.Slice(captions, func(i, j int) bool {
		if captions[i].track != captions[j].track {
			return captions[i].track < captions[j].track
		}
		if captions[i].start != captions[j].start {
			return captions[i].start < captions[j].start
		}
		return captions[i].id < captions[j].id
	})
	for i := 1; i < len(captions); i++ {
		prev, cur := captions[i-1], captions[i]
		if prev.track == cur.track && cur.start < prev.end {
			return nil, nil, failure("invalid_request", fmt.Sprintf("captions %q and %q collide on track %q (%g..%g s overlaps %g..%g s)", prev.id, cur.id, cur.track, prev.start, prev.end, cur.start, cur.end), nil)
		}
	}

	// Split the compiled sounds into the composer's sfx cues and the
	// mixer's music entry, each sorted by onset then id.
	var sfx []map[string]any
	var music []map[string]any
	for _, s := range sounds {
		if s.role == "music" {
			entry := map[string]any{"id": s.id, "src": s.src, "at_seconds": s.start, "gain_db": s.gainDB}
			if s.hasEnd {
				entry["duration_seconds"] = s.end - s.start
			}
			if len(duckRanges) > 0 {
				ranges := make([]any, 0, len(duckRanges))
				for _, rg := range duckRanges {
					ranges = append(ranges, []float64{rg[0], rg[1]})
				}
				entry["duck"] = map[string]any{"ranges": ranges, "level": duckLevel}
			}
			music = append(music, entry)
		} else {
			entry := map[string]any{"id": s.id, "src": s.src, "role": s.role, "at_seconds": s.start, "volume": s.volume, "gain_db": s.gainDB}
			if s.hasEnd {
				entry["duration_seconds"] = s.end - s.start
			}
			sfx = append(sfx, entry)
		}
	}
	byOnset := func(list []map[string]any) {
		sort.Slice(list, func(i, j int) bool {
			if list[i]["at_seconds"] != list[j]["at_seconds"] {
				return list[i]["at_seconds"].(float64) < list[j]["at_seconds"].(float64)
			}
			return list[i]["id"].(string) < list[j]["id"].(string)
		})
	}
	byOnset(sfx)
	byOnset(music)
	if sfx == nil {
		sfx = []map[string]any{}
	}
	if music == nil {
		music = []map[string]any{}
	}
	if dropped == nil {
		dropped = []map[string]any{}
	}

	// Peak simultaneous gain across the compiled sounds (instant sounds
	// count at their onset instant), and unintended-silence gaps in full
	// mode (coverage from sounds with a declared duration).
	peak := 0.0
	{
		instants := map[float64]bool{}
		for _, s := range sounds {
			instants[s.start] = true
			if s.hasEnd {
				instants[s.end] = true
			}
		}
		for at := range instants {
			sum := 0.0
			for _, s := range sounds {
				if s.hasEnd {
					if at >= s.start && at < s.end {
						sum += s.volume
					}
				} else if at == s.start {
					sum += s.volume
				}
			}
			if sum > peak {
				peak = sum
			}
		}
	}
	var silenceGaps []map[string]any
	if mode == "full" {
		type span struct{ a, b float64 }
		var spans []span
		for _, s := range sounds {
			if s.hasEnd {
				spans = append(spans, span{s.start, s.end})
			}
		}
		sort.Slice(spans, func(i, j int) bool { return spans[i].a < spans[j].a })
		cursor := 0.0
		for _, sp := range spans {
			if sp.a > cursor && sp.a-cursor > gapThreshold {
				silenceGaps = append(silenceGaps, map[string]any{"start_seconds": cursor, "end_seconds": sp.a})
			}
			if sp.b > cursor {
				cursor = sp.b
			}
		}
		if r.DurationSeconds-cursor > gapThreshold {
			silenceGaps = append(silenceGaps, map[string]any{"start_seconds": cursor, "end_seconds": r.DurationSeconds})
		}
	}
	if silenceGaps == nil {
		silenceGaps = []map[string]any{}
	}

	eventsOut := make([]map[string]any, 0, len(clock))
	for id, t := range clock {
		eventsOut = append(eventsOut, map[string]any{"id": id, "at_seconds": t})
	}
	sort.Slice(eventsOut, func(i, j int) bool {
		if eventsOut[i]["at_seconds"] != eventsOut[j]["at_seconds"] {
			return eventsOut[i]["at_seconds"].(float64) < eventsOut[j]["at_seconds"].(float64)
		}
		return eventsOut[i]["id"].(string) < eventsOut[j]["id"].(string)
	})
	captionsOut := make([]map[string]any, 0, len(captions))
	for _, c := range captions {
		captionsOut = append(captionsOut, map[string]any{"id": c.id, "track": c.track, "start_seconds": c.start, "end_seconds": c.end, "text": c.text})
	}

	return map[string]any{
		"mode":             mode,
		"duration_seconds": r.DurationSeconds,
		"events":           eventsOut,
		"sfx":              sfx,
		"music":            music,
		"overlays":         overlays,
		"captions":         captionsOut,
		"dropped":          dropped,
		"checks": map[string]any{
			"peak_linear":        peak,
			"clipping_risk":      peak > 1.0,
			"silence_gaps":       silenceGaps,
			"caption_collisions": []any{},
			"clipped":            []any{},
		},
		"counts": map[string]any{
			"events": len(eventsOut), "sfx": len(sfx), "music": len(music),
			"overlays": len(overlays), "captions": len(captionsOut), "dropped": len(dropped),
		},
	}, nil, nil
}
