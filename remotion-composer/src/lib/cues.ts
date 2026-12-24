// Audio-marker cues: named beats pinned to narration words.
//
// A cue pins one visual beat — usually a scene_plan scene id — to the word of
// the narration it lands on, with the word's timestamps from cues.json. A cut
// names a cue instead of hardcoding seconds; resolveCue turns the cue into a
// second, scaled by pace, falling back to the authored time when the cue is
// missing, so a render never fails on a beat the narration does not have
// (yet).
//
// Pace is the factor the audio timeline was stretched by: at pace 1.25 a cue
// at 2 s lands at 2.5 s, and an authored fallback stretches by the same
// factor, so every visual beat stays locked to the stretched narration.

export interface AudioCue {
  id?: string;
  start_sec: number;
  end_sec: number;
  anchor_word?: string;
  confidence?: number;
}

export type CueMap = Record<string, AudioCue>;

// resolveCue returns the second a beat lands on: its cue's start, scaled by
// pace, or the authored fallback scaled the same way when the cue is absent.
export function resolveCue(cues: CueMap | undefined, id: string | undefined, fallbackSec: number, pace = 1): number {
  const cue = id === undefined ? undefined : cues?.[id];
  return (cue?.start_sec ?? fallbackSec) * pace;
}

// resolveCueEnd returns the second a beat ends on: its cue's end, scaled by
// pace, or the authored fallback scaled the same way when the cue is absent.
export function resolveCueEnd(cues: CueMap | undefined, id: string | undefined, fallbackSec: number, pace = 1): number {
  const cue = id === undefined ? undefined : cues?.[id];
  return (cue?.end_sec ?? fallbackSec) * pace;
}
