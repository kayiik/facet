# Narration-driven choreography

A choreography plan attaches editorial annotations and camera moves to the
words of the narration instead of to frame numbers. It is the engine-side
half of the editorial explainer workflow (kayiik/facet#10); the matching
recipe packs live in kayiik/facet-recipes.

Use it when a piece must survive re-timing: a script edit, a new voice take,
a pace change or a re-frame should move every highlight, bracket and camera
move with the word it belongs to, not leave it behind.

## The plan

The document is `schemas/artifacts/choreography.schema.json`:

```json
{
  "version": "1.0",
  "width": 1080,
  "height": 1920,
  "board_color": "#F7F2E7",
  "targets": [{ "id": "para1", "x": 170, "y": 560, "width": 740, "height": 160 }],
  "beats": [{ "id": "b_p1", "phrase": "passages", "target": "para1", "animation": "highlight", "hold_seconds": 0.4 }],
  "annotations": [{ "id": "a_p1", "beat": "b_p1", "kind": "highlight", "label": "passage", "color": "#2B5B84" }],
  "overlays": [
    { "kind": "chapter", "rect": { "x": 90, "y": 140, "width": 430, "height": 56 }, "text": "01 · CHUNKING", "font_size_px": 28 },
    { "kind": "caption", "rect": { "x": 90, "y": 1520, "width": 900, "height": 140 }, "font_size_px": 44 },
    { "kind": "presenter", "rect": { "x": 740, "y": 1370, "width": 250, "height": 64 }, "text": "Builder · Facet", "font_size_px": 30 }
  ],
  "camera": [{ "id": "cam_chunk", "phrase": "chunk", "target": "chunkRegion", "zoom": 1.3, "duration_seconds": 1.2 }]
}
```

- **targets** are named rectangles in composition space. They are the only
  coordinates in the plan; annotations and camera moves refer to them by id.
- **beats** map a phrase (or a cue id) to a target, an animation and a hold.
  A phrase is matched against a cue's `anchor_word`, ignoring case and
  punctuation. An unmatched beat follows the previous one instead of
  jumping to zero, so a missing cue degrades gracefully.
- **annotations** hang off a beat: arrow, bracket, highlight or underline.
  Geometry is derived from the target every frame, so an annotation cannot
  drift from what it marks.
- **overlays** are independent lanes for captions, chapters and the
  presenter. Each lane keeps its own rectangle; they never share timing.
- **camera** moves frame a target. The move starts at its cue (or
  `start_sec`), eases over `duration_seconds`, and holds until the next one.
  Zoom never goes below 1: an oversized target is shown 1:1.

## In a composition

`remotion-composer/src/lib/choreography.ts` is the runtime: `seekState`
returns the camera transform, active beats, annotation geometry and overlay
layout for one second, and `checkCueBoundaries` validates a plan.

```ts
const state = seekState(plan, cues, frame / fps, { viewport: { width: 1080, height: 1920 } });
// camera layer: transform: translate(state.camera.x, state.camera.y) scale(state.camera.scale)
// annotation layer: state.annotations are already in screen space
// overlay layer: state.overlays, independent of the camera
```

`seekState` is stateless: the same second always gives the same state,
whichever frame was drawn before, so scrubbing and parallel renders agree.

## The checks

`checkCueBoundaries(plan, cues)` samples every cue, beat and camera boundary
(and just inside each) and reports:

| Code | Catches |
|---|---|
| `structure` | unknown target or beat ids, duplicate ids, bad geometry |
| `legibility` | overlay text under the size floor, contrast under 4.5 |
| `collision` | overlays on each other, annotations on overlays or each other |
| `framing` | an active target outside the frame, an overlay outside the safe margin |
| `continuity` | camera pan/zoom above its per-second limit, an annotation flipping side |
| `seeking` | a second whose state changes depending on what was drawn before |

An empty result is a plan that can be rendered. The checks are geometry-only
and run without a browser.

## One runtime, three renderers

The plan is renderer-neutral. `remotion-composer/src/lib/choreography.ts` is
the single source; `remotion-composer/runtime/choreography.mjs` is the same
module transpiled to plain ESM (no imports, no clock, no randomness), pinned by
`choreography.sha256`. The browser examples vendor those exact bytes because a
canvas-frame recipe directory is its own document root and cannot import
outside it. After editing the source:

```sh
cd remotion-composer
npm run build:runtime   # rewrites the artifact, pin and example copies
npm run test:runtime    # fails when any copy drifts
```

### Remotion

Import the typed module directly:

```ts
import { seekState, checkCueBoundaries } from "./lib/choreography";
```

`remotion-composer/src/examples/ChunkingExplainer.tsx` imports it directly:

```sh
cd remotion-composer
npx remotion still src/examples/ChunkingExplainer.tsx ChunkingExplainer out.png --frame=240
```

### Canvas-frame

A recipe imports the vendored module and draws `seekState` in its
`renderFrame(ctx, { t, cues })`:

```js
import { seekState } from "./lib/choreography.mjs";

export function renderFrame(ctx, { t, cues }) {
  const state = seekState(PLAN, cues, t, { viewport: { width: PLAN.width, height: PLAN.height } });
  // camera layer: translate/scale the persistent document
  // annotation layer: state.annotations are in screen space
  // overlay layer: state.overlays, independent of the camera
}
```

`canvas_compose` already passes the `cues` array (the `subtitle_gen` beats);
the plan resolves each phrase against them, so re-timing needs no code change.
Draw only with the
injected seeded `rng()` if randomness is needed; the plan helpers themselves
are seeded by construction.

`examples/canvas-chunking/` is a complete recipe. `node --test
examples/canvas-chunking/check.mjs` checks the plan, finite geometry,
determinism and attachment offline, and runs the real stopped-clock runner
when `FACET_BROWSER` names the Chromium binary.

### HyperFrames/GSAP

`examples/hyperframes-chunking/` is a complete workspace. Its composition
imports the vendored runtime, and one paused GSAP timeline registered on
`window.__timelines["root"]` paints `seekState(tl.time())` on every seek:

```js
import { seekState } from "../assets/vendor/choreography.mjs";

const timeline = gsap.timeline({ paused: true, onUpdate: () => paint(seekState(PLAN, CUES, timeline.time())) });
```

The workspace reads the pace from `data-facet-pace` and passes it to
`seekState`, so a stretched narration keeps the same beats. Captions are
independent DOM lanes, and annotation geometry is written into one SVG layer
in screen space, never into the camera layer. `node --test
examples/hyperframes-chunking/check.mjs` validates the plan, the cue documents
and the static contract offline; set `FACET_HYPERFRAMES` to the pinned CLI to
lint and render it for real.

## The bounded examples

The same 18 second chunking explainer - one persistent document, sequential
annotations, a single camera move, synced captions, with caption/chapter/
presenter overlays outside the camera - ships once per runtime. The two browser
examples keep the same plan and the same pinned runtime bytes; a test fails if
either drifts:

| Runtime | Example | Real check |
|---|---|---|
| Remotion | `remotion-composer/src/examples/ChunkingExplainer.tsx` | still render + distinct-frame test |
| Canvas-frame | `examples/canvas-chunking/` | stopped-clock CDP determinism run |
| HyperFrames/GSAP | `examples/hyperframes-chunking/` | `hyperframes lint` / render |

Small plans for document annotation, chunking, a workflow tour, terminal
steps and before/after run in `remotion-composer/tests/choreography.test.mjs`.
