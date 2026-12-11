import assert from "node:assert/strict";
import test from "node:test";

import {
  CAPTION_EDGE,
  CAPTION_MAX_WIDTH_LANDSCAPE,
  CAPTION_MAX_WIDTH_PORTRAIT,
  CAPTION_SAFE_BOTTOM,
  CAPTION_SAFE_TOP,
  captionPillRect,
} from "../dist/components/CaptionOverlay.js";

// 1080x1920, the L4 film frame from kayiik/facet#81: the old placement put
// the pill at y 1647-1787 (two lines) and y 1738-1800 (one line), inside the
// social overlay band (0.858-0.938h). The product's safe-zone check needs
// Y+H <= 0.75h on a 9:16 frame.
const W = 1080;
const H = 1920;
const FONT = 42;

test("the safe-area default is 0.75 of the frame height", () => {
  assert.equal(CAPTION_SAFE_BOTTOM, 0.75);
});

test("one-line bottom caption on 9:16 ends at 0.75h", () => {
  const r = captionPillRect({ width: W, height: H, fontSize: FONT, lines: 1 });
  assert.equal(r.height, 87); // 42 * 1.4 + 28 padding
  assert.equal(r.bottom, 1440); // 0.75 * 1920
  assert.ok(r.y + r.height <= 0.75 * H);
  assert.ok(r.y >= 0.14 * H);
});

test("two-line bottom caption on 9:16 ends at 0.75h", () => {
  const r = captionPillRect({ width: W, height: H, fontSize: FONT, lines: 2 });
  assert.equal(r.height, 146); // 2 * 42 * 1.4 + 28 padding
  assert.equal(r.bottom, 1440); // 0.75 * 1920
  assert.ok(r.y + r.height <= 0.75 * H);
  assert.ok(r.y >= 0.14 * H);
});

test("an explicit safeAreaBottom moves the pill", () => {
  const r = captionPillRect({
    width: W,
    height: H,
    fontSize: FONT,
    lines: 1,
    safeAreaBottom: 0.8,
  });
  assert.equal(r.bottom, 1536); // 0.8 * 1920
});

test("a top caption on 9:16 starts at 0.14h, clear of the top overlay band", () => {
  assert.equal(CAPTION_SAFE_TOP, 0.14);
  const top = captionPillRect({
    width: W,
    height: H,
    fontSize: FONT,
    lines: 1,
    position: "top",
  });
  assert.equal(top.y, Math.round(H * CAPTION_SAFE_TOP));
  assert.ok(top.y >= 0.14 * H);
});

test("a top caption on landscape keeps the old edge placement", () => {
  const top = captionPillRect({
    width: 1920,
    height: 1080,
    fontSize: FONT,
    lines: 1,
    position: "top",
  });
  assert.equal(top.y, Math.round(1080 * CAPTION_EDGE));
});

test("center positions are unchanged", () => {
  const center = captionPillRect({
    width: W,
    height: H,
    fontSize: FONT,
    lines: 2,
    position: "center",
  });
  assert.equal(center.y, Math.round((H - center.height) / 2));
});

test("landscape bottom captions keep the old edge placement", () => {
  const r = captionPillRect({ width: 1920, height: 1080, fontSize: FONT, lines: 1 });
  assert.equal(r.bottom, Math.round(1080 * (1 - CAPTION_EDGE))); // 0.95 * 1080
});

// The safe-zone check also requires X+W <= 0.86w. A centred pill of width W
// ends at (w+W)/2, so a portrait pill may be at most 0.72w wide; 0.70 leaves
// a margin for fractional-pixel rounding. Landscape keeps the old 0.80.
test("a widest portrait pill stays inside the 0.86w safe-zone limit", () => {
  assert.equal(CAPTION_MAX_WIDTH_PORTRAIT, 0.7);
  assert.equal(CAPTION_MAX_WIDTH_LANDSCAPE, 0.8);
  const maxPill = W * CAPTION_MAX_WIDTH_PORTRAIT;
  const x = (W - maxPill) / 2;
  assert.ok(x + maxPill <= 0.86 * W);
});
