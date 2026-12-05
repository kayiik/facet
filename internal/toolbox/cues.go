package toolbox

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// Audio-marker cue contract (cues.json).
//
// A cue names one visual beat — usually a scene_plan scene id — and pins it
// to a word of the narration: the beat lands when the anchor word is spoken.
// The composer resolves a cut's cue to its start and end seconds and scales
// both by `pace`, so editing the narration or changing the pace keeps every
// visual beat locked to speech without touching frame timings.
//
// The file form is {"version": "1.0", "cues": [...]}; the composer takes the
// same cues as a map from id to cue.

const cuesFileVersion = "1.0"

// cueBeat is one beat a caller wants pinned to the narration: the beat's id
// and the word whose timing it takes.
type cueBeat struct {
	ID         string `json:"id"`
	AnchorWord string `json:"anchor_word"`
}

// audioCue is one pinned beat: the word-level timestamps of its anchor word.
type audioCue struct {
	ID         string  `json:"id"`
	StartSec   float64 `json:"start_sec"`
	EndSec     float64 `json:"end_sec"`
	AnchorWord string  `json:"anchor_word"`
	Confidence float64 `json:"confidence"`
}

// cuesFile is the cues.json document subtitle_gen writes.
type cuesFile struct {
	Version string     `json:"version"`
	Cues    []audioCue `json:"cues"`
}

// maxPace bounds the pace scalar: above it a hold is a stall, not pacing.
const maxPace = 4.0

// checkPace rejects a pace that is not a usable multiplier.
func checkPace(pace float64) error {
	if pace <= 0 || pace > maxPace {
		return failure("invalid_request", fmt.Sprintf("pace must be greater than 0 and at most %g", maxPace), nil)
	}
	return nil
}

// measuredWord is a narration word with whether its timing came from the
// voice (measured) or was spread across its line (interpolated).
type measuredWord struct {
	wordTimestamp
	measured bool
}

// flattenWords collects every narration word in order. Words a segment
// carries are measured; words spread from a segment's text are not.
func flattenWords(segments []transcriptSegment) []measuredWord {
	out := []measuredWord{}
	for _, s := range segments {
		if len(s.Words) > 0 {
			for _, w := range s.Words {
				out = append(out, measuredWord{wordTimestamp: w, measured: true})
			}
			continue
		}
		if s.Text == "" {
			continue
		}
		parts := strings.Fields(s.Text)
		dur := s.End - s.Start
		perWord := dur / float64(len(parts))
		for i, p := range parts {
			out = append(out, measuredWord{wordTimestamp: wordTimestamp{
				Word:  p,
				Start: s.Start + float64(i)*perWord,
				End:   s.Start + float64(i+1)*perWord,
			}})
		}
	}
	return out
}

// buildAudioCues pins each beat to the first narration word matching its
// anchor word (letters and digits, case-insensitive, so "Day." matches
// "day"). A beat whose anchor word is never spoken is an error, not a
// silent fallback: a cue that resolves nowhere would cut on a guess.
func buildAudioCues(segments []transcriptSegment, beats []cueBeat) ([]audioCue, error) {
	seen := map[string]bool{}
	for _, b := range beats {
		if strings.TrimSpace(b.ID) == "" {
			return nil, failure("invalid_request", "beats entries need an id", nil)
		}
		if seen[b.ID] {
			return nil, failure("invalid_request", fmt.Sprintf("beats repeats id %q", b.ID), nil)
		}
		seen[b.ID] = true
		if strings.TrimSpace(b.AnchorWord) == "" {
			return nil, failure("invalid_request", fmt.Sprintf("beat %q needs an anchor_word", b.ID), nil)
		}
	}
	words := flattenWords(segments)
	cues := make([]audioCue, 0, len(beats))
	for _, b := range beats {
		key := wordKey(b.AnchorWord)
		var match *measuredWord
		for i := range words {
			if wordKey(words[i].Word) == key {
				match = &words[i]
				break
			}
		}
		if match == nil {
			return nil, failure("invalid_request", fmt.Sprintf("beat %q names anchor word %q, which the narration never says", b.ID, b.AnchorWord), nil)
		}
		confidence := 0.5
		if match.measured {
			confidence = 1
		}
		cues = append(cues, audioCue{
			ID:         b.ID,
			StartSec:   round3(match.Start),
			EndSec:     round3(match.End),
			AnchorWord: match.Word,
			Confidence: confidence,
		})
	}
	return cues, nil
}

// writeCuesFile writes the cues.json document.
func writeCuesFile(path string, cues []audioCue) error {
	data, err := json.MarshalIndent(cuesFile{Version: cuesFileVersion, Cues: cues}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0644)
}

// loadCuesFile reads a cues.json document — the {"version", "cues": [...]}
// form subtitle_gen writes, or a bare array of cues — and returns the cues
// keyed by id. Every cue must be well-formed: a non-blank id, an end no
// earlier than its start, and a confidence in [0, 1] when given.
func loadCuesFile(path string) (map[string]audioCue, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, failure("input_not_found", "cues_path cannot be read: "+err.Error(), map[string]any{"path": path})
	}
	var cues []audioCue
	var doc cuesFile
	if err := json.Unmarshal(data, &doc); err == nil && doc.Cues != nil {
		cues = doc.Cues
	} else if err := json.Unmarshal(data, &cues); err != nil {
		return nil, failure("invalid_request", "cues_path is not a cues.json document ({\"version\": \"1.0\", \"cues\": [...]})", map[string]any{"path": path})
	}
	out := make(map[string]audioCue, len(cues))
	for i, c := range cues {
		if strings.TrimSpace(c.ID) == "" {
			return nil, failure("invalid_request", fmt.Sprintf("cues[%d] needs an id", i), map[string]any{"path": path})
		}
		if _, dup := out[c.ID]; dup {
			return nil, failure("invalid_request", fmt.Sprintf("cues repeats id %q", c.ID), map[string]any{"path": path})
		}
		if c.StartSec < 0 || c.EndSec < c.StartSec {
			return nil, failure("invalid_request", fmt.Sprintf("cue %q has start_sec %g and end_sec %g", c.ID, c.StartSec, c.EndSec), map[string]any{"path": path})
		}
		if c.Confidence < 0 || c.Confidence > 1 {
			return nil, failure("invalid_request", fmt.Sprintf("cue %q has confidence %g, outside 0 to 1", c.ID, c.Confidence), map[string]any{"path": path})
		}
		out[c.ID] = c
	}
	return out, nil
}

// sortCues orders cues by id so a written cues.json is deterministic
// regardless of map iteration order.
func sortCues(cues []audioCue) {
	sort.Slice(cues, func(i, j int) bool { return cues[i].ID < cues[j].ID })
}

// cuesPropsMap turns loaded cues into the composer's top-level `cues` prop:
// a map from beat id to cue.
func cuesPropsMap(cues map[string]audioCue) map[string]any {
	out := make(map[string]any, len(cues))
	for id, c := range cues {
		out[id] = map[string]any{
			"id": c.ID, "start_sec": c.StartSec, "end_sec": c.EndSec,
			"anchor_word": c.AnchorWord, "confidence": c.Confidence,
		}
	}
	return out
}
