import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { beatGrid, visualSummary } from "../internal/toolbox/media/analyze.mjs";
import { foley } from "../internal/toolbox/media/foley.mjs";

test("six seeded foley models produce distinct, reproducible PCM", () => {
  const digests = new Set();
  for (const kind of [
    "whoosh",
    "pin_pop",
    "chime",
    "stamp",
    "click",
    "paper_rustle",
  ]) {
    const wav = foley(kind, 0.2, 42);
    assert.deepEqual(wav, foley(kind, 0.2, 42));
    assert.equal(wav.readUInt32LE(40), wav.length - 44);
    assert.ok(wav.subarray(44).some((b) => b !== 0));
    digests.add(createHash("sha256").update(wav).digest("hex"));
  }
  assert.equal(digests.size, 6);
});

test("energy onsets distinguish a 120 BPM click train from silence", () => {
  const pcm = Buffer.alloc(8000 * 4 * 2);
  assert.deepEqual(beatGrid(pcm), { onsets: [], bpm: null, beats: [] });
  for (let i = 0; i < 8; i++)
    for (let j = 0; j < 160; j++) pcm.writeInt16LE(15000, (4000 * i + j) * 2);
  const grid = beatGrid(pcm);
  assert.equal(grid.bpm, 120);
  assert.equal(grid.onsets.length, 8);
  assert.deepEqual(grid.beats, grid.onsets);
});

test("visual samples measure a cut and a stable frame differently", () => {
  const stride = 48 * 32 * 3,
    frames = Buffer.alloc(stride * 3);
  frames.fill(255, stride);
  const summary = visualSummary(frames, 2);
  assert.deepEqual(
    summary.motion_intensity.map((f) => f.intensity),
    [0, 1, 0],
  );
  assert.equal(summary.dominant_palette.length, 2);
});

test("capture actions send a literal CSS selector and report a missing target", async () => {
  const { applyAction } = await import("../internal/toolbox/media/capture.mjs");
  const selector = 'button[data-name="next"]';
  let found;
  const document = {
    querySelector(value) {
      found = value;
      return { click() {} };
    },
  };
  await applyAction(
    async (method, { expression }) => {
      assert.equal(method, "Runtime.evaluate");
      Function("document", expression)(document);
      return {};
    },
    { type: "click", selector },
  );
  assert.equal(found, selector);
  await assert.rejects(
    applyAction(async () => ({ exceptionDetails: {} }), {
      type: "click",
      selector: "#missing",
    }),
    /page action failed/,
  );
});

test("loop period requires repeated motion", () => {
  const size = 48 * 32 * 3;
  const frames = Buffer.alloc(6 * size);
  assert.equal(visualSummary(frames, 2).loop_period_seconds, null);
  for (let i = 1; i < 6; i += 2) frames.fill(255, i * size, (i + 1) * size);
  assert.equal(visualSummary(frames, 2).loop_period_seconds, 1);
});
