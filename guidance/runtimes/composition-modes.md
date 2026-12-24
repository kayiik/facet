# Composition modes and runtimes

For a standalone recipe, use `canvas_compose` directly (see Recipe routes below). For a timeline, use the following settings in `edit_decisions` as appropriate.

| Setting | Values | Decides |
|---|---|---|
| `render_runtime` | `remotion`, `hyperframes`, `ffmpeg` | the engine |
| `composition_mode` | `templated`, `atelier` | stock scenes, or a composition written for this piece |
| `renderer_family` | eight families, below | which stock composition renders templated work |
| `delivery_promise` | eight promises, below | what kind of video was promised; checked before rendering |

## Choosing the runtime

`capabilities` shows which runtimes are installed; `hyperframes_compose` with `operation: "doctor"` names what HyperFrames is missing.

| The brief needs | Runtime | Why |
|---|---|---|
| Stock scenes: titles, stat cards, charts, callouts, terminal and screenshot scenes | `remotion` | `Explainer` has them; rebuilding them in HTML costs time |
| Word-highlight captions drawn in the picture | `remotion` | the composer's caption layer |
| A presenter on camera | `remotion` | `TalkingHead` |
| Clips cut to music or narration: trailer, documentary montage | `remotion` | `CinematicRenderer` |
| Kinetic typography, heavy text motion, GSAP choreography | `hyperframes` | its natural medium; in React the same motion is slow to write and fragile |
| Product promo, launch reel, designed title card | `hyperframes` | CSS and GSAP layouts; registry blocks give a start |
| A website or interface turned into video | `hyperframes` | the website-to-video workflow |
| A registry block: data chart, grain overlay, shader transition | `hyperframes` | the registry is HyperFrames only |
| A music piece cut on the beat | `hyperframes` | the music-to-video workflow |
| A synthetic terminal or interface demo | either | `terminal_scene` for terminals; HyperFrames for other interface chrome |
| Cutting and joining footage, no composed graphics | `ffmpeg` | a composition engine adds nothing |

Choose an available runtime that fits. Discuss the choice when it affects an agreed requirement, cost or quality. If a tool fails, use an equivalent route where possible and disclose material changes. Ask before changing a requested engine, sending private assets elsewhere or substituting stills for promised motion. Each paid call needs explicit consent.

## Templated or atelier

| | Templated | Atelier |
|---|---|---|
| What | stock scene types in stock compositions | a composition hand-authored for this piece |
| Gives | speed, reliability, repeatability | a look no other video has |
| Costs | videos look alike | more time, iteration and review |
| Right for | batches, language variants, drafts, internal clips | hero work: marketing, launches, brand pieces, an explainer that must impress |
| Rendered by | `video_compose` with `cuts` (or `scenes`) and a `renderer_family` | `video_compose` with `bespoke` (Remotion), or `hyperframes_compose` with a HyperFrames workspace |

Remotion supports both approaches. HyperFrames uses `atelier`. Reuse a recipe, layout or visual language where it suits the brief. For bespoke work, choose a subject, type, color and motion that serve the audience. Use `guidance/runtimes/remotion.md` or `guidance/runtimes/hyperframes.md` for how to build it.

## Renderer families (templated)

| `renderer_family` | Composition | For |
|---|---|---|
| `explainer-data` | `Explainer` | numbers and charts carry the argument |
| `explainer-teacher` | `Explainer` | a concept built step by step |
| `product-reveal` | `Explainer` | product shots, features, a call to action |
| `screen-demo` | `Explainer` | recordings as `video` cuts, `terminal_scene`, `screenshot_scene` |
| `animation-first` | `Explainer` | illustrated or generated stills under camera moves, `anime_scene` |
| `cinematic-trailer` | `CinematicRenderer` | clips cut to music, title cards |
| `documentary-montage` | `CinematicRenderer` | footage-led montage under narration |
| `presenter` | `TalkingHead` | a presenter on camera with captions and overlays |

Fields of every composition and scene type: `guidance/runtimes/scene-types.md`.

## Delivery promises

| `delivery_promise` | Holds when |
|---|---|
| `motion_led` | footage, generated clips or animated scenes carry most of the running time |
| `source_led` | the operator's material leads; stock or generated media only fills gaps |
| `data_explainer` | chart and stat scenes sit at the claims, each with its source |
| `teacher_explainer` | each step of the idea has its own visual |
| `screen_demo` | the product is shown working at every step the narration describes |
| `avatar_presenter` | a presenter is on screen throughout; `avatar` is unavailable, so the operator supplies the recording or the promise changes |
| `hybrid` | the planned mix of sources holds |
| `localization` | timing, captions and on-screen text follow the new narration |

`plan_check` checks the scene plan against the promise and flags slideshow risk before anything renders.

## What Facet does for you

Props are validated before the first frame (an unknown field fails the render, naming the cut and field); media is staged from project paths, absolute paths or URLs; the style's fonts are installed locally, so nothing is fetched at render time; `captions` with a `timing_path` draws word captions; music is lowered under the narration (`duck_under_narration`); loudness is normalised after every render; `output_review` adds a contact sheet and narration and caption coverage. Each runtime page says which of these apply there.

## Recipe routes (`canvas_compose`)

A recipe pack renders through `canvas_compose` on its declared contract:
`canvas-frame`, `remotion` or `hyperframes`. Supplied sound (`audio_path`)
is honoured on every route under one set of semantics, chosen with
`audio_mode`:

- `preserve` (default without `audio_path`): keep the recipe's embedded
  sound as rendered. Canvas-frame recipes embed no sound, so preserve is
  silent there.
- `replace` (default with `audio_path`): the supplied track replaces any
  embedded sound. Shorter than the picture it is padded with silence,
  longer it is truncated; the picture's length never changes. On a sliced
  canvas-frame render the track is seeked to the slice's first frame.
- `mix`: the supplied track is summed with the embedded sound, levels
  adding with no ducking or normalisation. Canvas-frame has no embedded
  sound to mix with, so `mix` is rejected there — use `replace`.

A supplied track must decode to an audio stream; that, a contradictory
mode, and anything the route cannot honour are rejected before rendering,
and a failed render or mux preserves the previous output file. Route
support, also reported by `canvas_compose` doctor/validate:

| | canvas-frame | remotion | hyperframes |
|---|---|---|---|
| audio modes | preserve, replace | preserve, replace, mix | preserve, replace, mix |
| validate | renders sample frames twice and compares | recipe, props and audio request; renders nothing | recipe, props and audio request; renders nothing |
| seed | seeded per-frame RNG injected by the runner | delivered as `props.seed` | delivered as `props.seed` |
| cues | injected into every frame | delivered as `props.cues` | delivered as `props.cues` |
| slices (`from_frame`/`to_frame`) | supported, audio seeked to the slice | unsupported, rejected | unsupported, rejected |
| determinism check | supported | unsupported, rejected | unsupported, rejected |
