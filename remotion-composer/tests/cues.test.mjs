import assert from "node:assert/strict";
import test from "node:test";

import { resolveCue, resolveCueEnd } from "../dist/lib/cues.js";

const cues = {
  intro: { start_sec: 0.4, end_sec: 0.9, anchor_word: "sky", confidence: 1 },
  reveal: { start_sec: 1.1, end_sec: 2, anchor_word: "blue.", confidence: 0.5 },
};

test("resolveCue returns the cue's start and resolveCueEnd its end", () => {
  assert.equal(resolveCue(cues, "intro", 0), 0.4);
  assert.equal(resolveCueEnd(cues, "intro", 2), 0.9);
  assert.equal(resolveCue(cues, "reveal", 0), 1.1);
  assert.equal(resolveCueEnd(cues, "reveal", 2), 2);
});

test("a missing cue falls back to the authored second", () => {
  assert.equal(resolveCue(cues, "unspoken", 3), 3);
  assert.equal(resolveCueEnd(cues, "unspoken", 4), 4);
  assert.equal(resolveCue(undefined, "intro", 3), 3);
  assert.equal(resolveCue(cues, undefined, 3), 3);
});

test("pace scales cue and fallback seconds deterministically", () => {
  assert.equal(resolveCue(cues, "intro", 0, 1), 0.4);
  assert.equal(resolveCue(cues, "intro", 0, 1.25), 0.5);
  assert.equal(resolveCueEnd(cues, "intro", 2, 1.25), 1.125);
  // The fallback stretches by the same factor, so a cut with a missing cue
  // stays in step with its cued neighbours.
  assert.equal(resolveCue(cues, "unspoken", 2, 1.25), 2.5);
  assert.equal(resolveCueEnd(cues, "unspoken", 2, 1.25), 2.5);
});
