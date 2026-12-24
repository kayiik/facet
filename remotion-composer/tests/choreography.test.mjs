// Engine-side choreography tests (kayiik/facet#10).
//
//   npm run build:test && node --test tests/choreography.test.mjs
import assert from "node:assert/strict";
import test from "node:test";

import {
  IDENTITY_CAMERA,
  annotationGeometry,
  cameraAt,
  cameraRect,
  checkCueBoundaries,
  contrastRatio,
  cueFor,
  overlayLayout,
  resolveBeats,
  seekState,
  validateChoreography,
  validateCues,
  wordKey,
} from "../dist/lib/choreography.js";

const viewport = { width: 1080, height: 1920 };

const cues = [
  { id: "intro", anchor_word: "documents", start_sec: 0.4, end_sec: 0.9, confidence: 1 },
  { id: "split", anchor_word: "Chunking", start_sec: 1.6, end_sec: 2.2, confidence: 1 },
  { id: "detail", anchor_word: "passages.", start_sec: 3.0, end_sec: 3.6, confidence: 1 },
];

const targets = [
  { id: "doc", x: 120, y: 400, width: 840, height: 900 },
  { id: "para", x: 170, y: 560, width: 740, height: 160 },
  { id: "pin", x: 360, y: 1000, width: 360, height: 100 },
];

const plan = {
  version: "1.0",
  width: 1080,
  height: 1920,
  board_color: "#F7F2E7",
  targets,
  beats: [
    { id: "b_doc", phrase: "documents", target: "doc" },
    { id: "b_split", cue: "split", target: "doc", hold_seconds: 0.5 },
    { id: "b_para", phrase: "passages", target: "para", animation: "highlight" },
  ],
  annotations: [{ id: "a_para", beat: "b_para", kind: "highlight", label: "passage", color: "#2B5B84" }],
  overlays: [
    { kind: "chapter", rect: { x: 90, y: 140, width: 400, height: 56 }, text: "01", font_size_px: 30, color: "#F7F2E7", background: "#1F1D1A" },
    { kind: "caption", rect: { x: 90, y: 1520, width: 900, height: 140 }, font_size_px: 44, color: "#1F1D1A" },
    { kind: "presenter", rect: { x: 740, y: 1370, width: 250, height: 64 }, text: "Builder", font_size_px: 30, color: "#1F1D1A", background: "#FFFDF7" },
  ],
  camera: [{ id: "cam", cue: "split", target: "doc", zoom: 1.3, duration_seconds: 1 }],
};

const clone = (value) => JSON.parse(JSON.stringify(value));

test("wordKey ignores case and punctuation", () => {
  assert.equal(wordKey("Chunking,"), "chunking");
  assert.equal(wordKey("passages."), "passages");
  assert.equal(wordKey("RAG-chunking"), "ragchunking");
});

test("cueFor prefers an explicit id, then an anchor word, then a matching id", () => {
  assert.equal(cueFor(cues, "split")?.start_sec, 1.6);
  assert.equal(cueFor(cues, undefined, "Passages")?.id, "detail");
  assert.equal(cueFor(cues, undefined, "intro")?.id, "intro");
  assert.equal(cueFor(cues, "missing", "missing"), undefined);
});

test("resolveBeats maps phrases to cues, falls back to the previous end, and holds", () => {
  const beats = resolveBeats(plan, cues);
  assert.equal(beats[0].start, 0.4);
  assert.equal(beats[0].end, 0.9);
  assert.equal(beats[1].start, 1.6);
  assert.equal(beats[1].holdEnd, 2.7);
  assert.equal(beats[2].start, 3.0);
  // An unmatched beat follows the previous beat instead of jumping to zero.
  const dangling = resolveBeats({ ...plan, beats: [{ id: "x", target: "doc" }, { id: "y", target: "pin" }] }, []);
  assert.equal(dangling[0].start, 0);
  assert.equal(dangling[1].start, dangling[0].holdEnd);
});

test("pace scales every cue time", () => {
  const beats = resolveBeats(plan, cues, 1.25);
  assert.equal(beats[0].start, 0.5);
  assert.equal(beats[1].start, 2.0);
});

test("re-timing the narration moves annotations with their target", () => {
  const shifted = { ...clone(plan), cues: cues.map((c) => ({ ...c, start_sec: c.start_sec + 1, end_sec: c.end_sec + 1 })) };
  const before = seekState(plan, cues, 3.2, { viewport });
  const after = seekState(shifted, shifted.cues, 4.2, { viewport });
  assert.equal(before.annotations.length, 1);
  assert.equal(after.annotations.length, 1);
  const offset = (state) => ({
    x: state.annotations[0].bbox.x - state.annotations[0].targetRect.x,
    y: state.annotations[0].bbox.y - state.annotations[0].targetRect.y,
  });
  assert.deepEqual(offset(after), offset(before));
});

test("cameraAt is identity before the move, frames the target, and holds", () => {
  const at = (second) => cameraAt(plan, cues, second, viewport);
  assert.deepEqual(at(0), IDENTITY_CAMERA);
  const settled = at(3);
  const rect = cameraRect(settled, targets[0]);
  assert.ok(Math.abs(rect.x + rect.width / 2 - viewport.width / 2) < 1e-6);
  assert.ok(Math.abs(rect.y + rect.height / 2 - viewport.height / 2) < 1e-6);
  assert.ok(settled.scale > 1);
  assert.deepEqual(at(12), settled);
  // Eased, not linear: 60% through the move is further than 60% of the way.
  const eased = at(1.6 + 0.6);
  const linear = 1 + (settled.scale - 1) * 0.6;
  assert.ok(eased.scale > linear, `${eased.scale} should exceed ${linear}`);
});

test("annotationGeometry anchors every kind to the target after a camera move", () => {
  const camera = cameraAt(plan, cues, 3, viewport);
  const beat = resolveBeats(plan, cues).find((b) => b.id === "b_para");
  const target = cameraRect(camera, beat.targetRect);
  const room = { x: target.x - 80, y: target.y - 80, width: target.width + 160, height: target.height + 160 };
  for (const kind of ["highlight", "underline", "bracket", "arrow"]) {
    const a = annotationGeometry({ id: kind, beat: "b_para", kind }, beat, camera, viewport);
    assert.ok(a.bbox.x >= room.x && a.bbox.y >= room.y, kind);
    assert.ok(a.bbox.x + a.bbox.width <= room.x + room.width, kind);
    assert.ok(a.bbox.y + a.bbox.height <= room.y + room.height, kind);
    assert.ok(a.points.length >= 2, kind);
    // Every kind is derived from the same transformed target, never from an
    // earlier frame, so it stays attached whatever the camera does.
    assert.deepEqual(a.targetRect, target, kind);
  }
});

test("overlay lanes are independent and stay inside the viewport", () => {
  const lanes = overlayLayout(plan.overlays, viewport);
  assert.deepEqual(lanes.map((l) => l.kind), ["chapter", "caption", "presenter"]);
  for (const lane of lanes) {
    assert.ok(lane.rect.x >= 0 && lane.rect.y >= 0);
    assert.ok(lane.rect.x + lane.rect.width <= viewport.width);
    assert.ok(lane.rect.y + lane.rect.height <= viewport.height);
  }
  const pushed = overlayLayout([{ kind: "caption", rect: { x: 1000, y: 1900, width: 400, height: 100 } }], viewport);
  assert.equal(pushed[0].rect.x, 680);
  assert.equal(pushed[0].rect.y, 1820);
});

test("seekState is stateless: any earlier seek gives the same frame", () => {
  for (const t of [0, 0.5, 1.9, 2.4, 4, 17]) {
    const direct = JSON.stringify(seekState(plan, cues, t, { viewport }));
    seekState(plan, cues, t + 3, { viewport });
    seekState(plan, cues, Math.max(0, t - 0.2), { viewport });
    assert.equal(JSON.stringify(seekState(plan, cues, t, { viewport })), direct, `t=${t}`);
  }
});

test("contrastRatio follows WCAG", () => {
  assert.equal(Math.round(contrastRatio("#000000", "#ffffff")), 21);
  assert.equal(Math.round(contrastRatio("#ffffff", "#ffffff")), 1);
  assert.ok(contrastRatio("#1F1D1A", "#F7F2E7") > 12);
});

test("validateChoreography and validateCues name bad references", () => {
  assert.deepEqual(validateChoreography(plan), []);
  assert.deepEqual(validateCues(cues), []);
  const broken = clone(plan);
  broken.beats[0].target = "nope";
  broken.annotations[0].beat = "missing";
  assert.ok(validateChoreography(broken).some((p) => p.includes("unknown target")));
  assert.ok(validateChoreography(broken).some((p) => p.includes("unknown beat")));
  assert.ok(validateCues([{ id: "a", start_sec: 2, end_sec: 1 }]).length > 0);
});

test("checkCueBoundaries passes a clean plan", () => {
  const issues = checkCueBoundaries(plan, cues);
  assert.deepEqual(issues, []);
});

test("checkCueBoundaries reports legibility, collisions, framing and continuity", () => {
  const small = clone(plan);
  small.overlays = [{ kind: "caption", rect: { x: 90, y: 1520, width: 900, height: 140 }, font_size_px: 8, color: "#888888", background: "#999999" }];
  const legibility = checkCueBoundaries(small, cues).filter((i) => i.code === "legibility");
  assert.ok(legibility.some((i) => i.message.includes("below the")), JSON.stringify(legibility));
  assert.ok(legibility.some((i) => i.message.includes("contrast")), JSON.stringify(legibility));

  const overlap = clone(plan);
  overlap.overlays = [
    { kind: "chapter", rect: { x: 100, y: 100, width: 300, height: 60 }, font_size_px: 30, color: "#F7F2E7", background: "#1F1D1A" },
    { kind: "presenter", rect: { x: 200, y: 120, width: 300, height: 60 }, font_size_px: 30, color: "#1F1D1A", background: "#FFFDF7" },
  ];
  assert.ok(checkCueBoundaries(overlap, cues).some((i) => i.code === "collision"));

  const offscreen = clone(plan);
  offscreen.targets = [...offscreen.targets, { id: "far", x: 1200, y: 100, width: 200, height: 100 }];
  offscreen.beats = [{ id: "b_far", cue: "intro", target: "far" }];
  offscreen.annotations = [];
  offscreen.camera = [];
  assert.ok(checkCueBoundaries(offscreen, cues).some((i) => i.code === "framing"));

  const snap = clone(plan);
  snap.camera = [{ id: "snap", cue: "intro", target: "pin", zoom: 2, duration_seconds: 0.02 }];
  assert.ok(checkCueBoundaries(snap, cues).some((i) => i.code === "continuity"));
});

// The five small example shapes the issue lists, each an executable plan.
const examples = {
  "document annotation": {
    targets: [{ id: "page", x: 100, y: 300, width: 880, height: 1200 }, { id: "claim", x: 150, y: 520, width: 780, height: 120 }],
    beats: [{ id: "b", phrase: "documents", target: "claim", animation: "highlight" }],
    annotations: [{ id: "a", beat: "b", kind: "underline", color: "#2B5B84" }],
  },
  chunking: {
    targets: [{ id: "doc", x: 120, y: 400, width: 840, height: 900 }, { id: "chunkA", x: 170, y: 560, width: 740, height: 160 }, { id: "chunkB", x: 170, y: 780, width: 740, height: 160 }],
    beats: [{ id: "b1", phrase: "passages", target: "chunkA", animation: "bracket" }, { id: "b2", phrase: "documents", target: "chunkB", animation: "focus" }],
    annotations: [{ id: "a1", beat: "b1", kind: "bracket", side: "right", color: "#D99B26" }],
    camera: [{ id: "cam", phrase: "passages", target: "doc", zoom: 1.25, duration_seconds: 1 }],
  },
  "workflow tour": {
    targets: [{ id: "tour", x: 140, y: 480, width: 820, height: 800 }, { id: "n1", x: 160, y: 500, width: 320, height: 140 }, { id: "n2", x: 560, y: 800, width: 320, height: 140 }, { id: "n3", x: 260, y: 1100, width: 320, height: 140 }],
    beats: [{ id: "b1", phrase: "documents", target: "n1" }, { id: "b2", phrase: "chunking", target: "n2" }, { id: "b3", phrase: "passages", target: "n3" }],
    annotations: [{ id: "a1", beat: "b1", kind: "arrow", side: "right", color: "#3A7D5C" }, { id: "a2", beat: "b2", kind: "arrow", side: "left", color: "#3A7D5C" }],
    camera: [{ id: "cam", phrase: "chunking", target: "tour", zoom: 1.15, duration_seconds: 1 }],
  },
  "terminal steps": {
    targets: [{ id: "term", x: 100, y: 600, width: 880, height: 600 }, { id: "line1", x: 140, y: 680, width: 800, height: 50 }, { id: "line2", x: 140, y: 760, width: 800, height: 50 }],
    beats: [{ id: "b1", phrase: "documents", target: "line1", animation: "underline" }, { id: "b2", phrase: "chunking", target: "line2", animation: "underline" }],
    annotations: [{ id: "a1", beat: "b1", kind: "underline", color: "#3A7D5C" }, { id: "a2", beat: "b2", kind: "underline", color: "#3A7D5C" }],
  },
  "before/after": {
    targets: [{ id: "before", x: 120, y: 500, width: 380, height: 500 }, { id: "after", x: 580, y: 500, width: 380, height: 500 }],
    beats: [{ id: "b1", phrase: "documents", target: "before", animation: "dim" }, { id: "b2", phrase: "chunking", target: "after", animation: "highlight" }],
    annotations: [{ id: "a1", beat: "b2", kind: "highlight", color: "#D6453A" }],
    camera: [{ id: "cam", phrase: "chunking", target: "after", zoom: 1.2, duration_seconds: 1 }],
  },
};

for (const [name, fields] of Object.entries(examples)) {
  test(`example plan "${name}" passes the cue-boundary checks`, () => {
    const example = {
      version: "1.0",
      width: 1080,
      height: 1920,
      board_color: "#F7F2E7",
      ...fields,
    };
    assert.deepEqual(checkCueBoundaries(example, cues), []);
  });
}
