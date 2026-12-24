// Checks for the canvas-frame choreography example (kayiik/facet#10).
//
//   node --test examples/canvas-chunking/check.mjs
//
// The first block is offline: a recording 2D context proves the plan renders
// finite geometry deterministically and keeps annotations attached. The last
// block runs the real canvas-runner (stopped-clock Chromium) when a browser is
// available, so CI without the browser component still checks everything that
// does not need pixels.
import assert from "node:assert/strict";
import { existsSync } from "node:fs";
import path from "node:path";
import { spawnSync } from "node:child_process";
import test from "node:test";
import { fileURLToPath } from "node:url";

import {
  annotationGeometry,
  cameraRect,
  checkCueBoundaries,
  resolveBeats,
  seekState,
} from "./lib/choreography.mjs";
import { CUES, PLAN, WORDS } from "./plan.mjs";
import { meta, renderFrame } from "./recipe.mjs";

const dir = path.dirname(fileURLToPath(import.meta.url));
const runner = path.resolve(dir, "..", "..", "scripts", "canvas-runner.mjs");

function mockCtx() {
  const calls = [];
  const record = (name, args) => calls.push({ name, args });
  return {
    calls,
    fillStyle: "#000000",
    strokeStyle: "#000000",
    lineWidth: 1,
    lineCap: "butt",
    lineJoin: "miter",
    font: "10px sans-serif",
    textAlign: "start",
    textBaseline: "alphabetic",
    globalAlpha: 1,
    save: () => record("save", []),
    restore: () => record("restore", []),
    translate: (...a) => record("translate", a),
    scale: (...a) => record("scale", a),
    setLineDash: (a) => record("setLineDash", [a]),
    beginPath: () => record("beginPath", []),
    closePath: () => record("closePath", []),
    moveTo: (...a) => record("moveTo", a),
    lineTo: (...a) => record("lineTo", a),
    quadraticCurveTo: (...a) => record("quadraticCurveTo", a),
    fill: () => record("fill", []),
    stroke: () => record("stroke", []),
    fillRect: (...a) => record("fillRect", a),
    fillText: (...a) => record("fillText", a),
    measureText: (text) => ({ width: String(text).length * 12 }),
  };
}

const render = (t, props = {}, cues = CUES) => {
  const ctx = mockCtx();
  renderFrame(ctx, { t, width: meta.width, height: meta.height, props, cues });
  return ctx.calls;
};

const isFiniteArgs = (calls) =>
  calls.every((call) => call.args.every((arg) => typeof arg !== "number" || Number.isFinite(arg)));

test("the chunking plan passes the cue-boundary checks", () => {
  assert.deepEqual(checkCueBoundaries(PLAN, CUES), []);
});

test("renderFrame draws only finite geometry", () => {
  const times = [0, 0.4, 2.5, 4.5, 5.1, 6.37, 6.8, 7.7, 8.6, 10.5, 13, 16.2, 17.9];
  for (const t of times) assert.ok(isFiniteArgs(render(t)), `non-finite canvas argument at t=${t}`);
});

test("the same second renders the same calls, and different seconds differ", () => {
  for (const t of [0.5, 4.5, 6.5, 7.7, 10.5, 16]) {
    assert.deepEqual(render(t), render(t), `t=${t}`);
  }
  assert.notDeepEqual(render(4.5), render(10.5));
});

test("one camera move frames the chunk region and holds", () => {
  const before = seekState(PLAN, CUES, 5.5).camera;
  const during = seekState(PLAN, CUES, 7.0).camera;
  const after = seekState(PLAN, CUES, 12).camera;
  assert.equal(before.scale, 1);
  assert.ok(during.scale > 1);
  assert.deepEqual(after, seekState(PLAN, CUES, 8.4).camera);
});

test("annotations stay attached to their target through the camera move", () => {
  const annotation = PLAN.annotations.find((a) => a.id === "a_boundary");
  for (const t of [6.45, 6.7, 7.0]) {
    const state = seekState(PLAN, CUES, t);
    const beat = state.beats.find((b) => b.id === "b_boundary");
    assert.ok(beat, `beat inactive at t=${t}`);
    const geometry = annotationGeometry(annotation, beat, state.camera, { width: PLAN.width, height: PLAN.height });
    assert.deepEqual(geometry.targetRect, cameraRect(state.camera, beat.targetRect));
    // The bracket keeps a fixed 8px gap to the right of its target at every
    // camera scale: its geometry is recomputed from the transformed target,
    // never carried from an earlier frame.
    assert.ok(
      Math.abs(geometry.bbox.x - (geometry.targetRect.x + geometry.targetRect.width) - 8) < 1e-9,
      `t=${t}`,
    );
  }
});

test("captions follow the narration line", () => {
  const words = (calls) => calls.filter((c) => c.name === "fillText").map((c) => c.args[0]);
  assert.ok(words(render(4.5)).includes("passages."));
  assert.ok(words(render(10.5)).includes("Small"));
  assert.ok(!words(render(10.5)).includes("passages."));
});

test("checkCueBoundaries reports a broken plan", () => {
  const broken = JSON.parse(JSON.stringify(PLAN));
  broken.beats[0].target = "missing";
  assert.ok(checkCueBoundaries(broken, CUES).some((issue) => issue.code === "structure"));
});

test("the real stopped-clock runner renders deterministically", (t) => {
  const browser = process.env.FACET_BROWSER || "";
  if (!browser || !existsSync(browser)) {
    t.skip("set FACET_BROWSER to the headless Chromium binary to run the real runner");
    return;
  }
  const result = spawnSync(
    process.execPath,
    [
      runner,
      "--recipe-dir", dir,
      "--browser", browser,
      "--validate-only",
      "--determinism-check",
      "--cues", JSON.stringify(CUES),
      "--props", JSON.stringify({}),
    ],
    { encoding: "utf8", maxBuffer: 20 * 1024 * 1024 },
  );
  assert.equal(result.status, 0, `${result.stdout}\n${result.stderr}`);
  const report = JSON.parse(result.stdout.trim().split("\n").pop());
  assert.equal(report.width, 1080);
  assert.equal(report.height, 1920);
  assert.equal(report.determinism_check.passed, true);
});
