# M0 regression fixtures

Lock for [facet#115](https://github.com/kayiik/facet/issues/115) (M0.1),
recorded 2026-12-15 by MuseD. Machine-readable form:
[`tests/fixtures/m0/fixture.json`](../../tests/fixtures/m0/fixture.json),
asserted by `internal/toolbox/m0_fixture_test.go`. The companion lock in
facet-recipes is `fixtures/m0-regression.json`, checked against that
repo's `index.json` by `scripts/check-m0-fixture.mjs`.

Integration base is `main` in both repos: facet `staging` was 102 commits
behind `main` at the delivery-index comparison and facet-recipes has no
`staging` branch, so the media-test baseline below is the starting point
every M0 fix builds on.

## Baseline revisions

| Repo | Branch | Commit |
| --- | --- | --- |
| kayiik/facet | main | `12f787a14398c817895af4eec7a79bd9309aacb0` |
| kayiik/facet-recipes | main | `e9d41d44eb6960114cc4b4cd35df9288825e6a35` |

## Locked recipe packs

From facet-recipes `index.json` at the baseline commit; the recipes-side
check fails if a pack version, hash or size drifts from this table
without the lock being updated deliberately.

| Pack | Version | SHA-256 | Size (bytes) |
| --- | --- | --- | --- |
| art-motion | 0.2.0 | `f9eb26f7b615912d5982775a627fd07d0c39168170d1af9b81f5d25a75d646af` | 17830 |
| diorama-3d | 0.2.0 | `1d7e08d08f6cbb0299c9f314f7c843dddb7b6630241fa850c2ab0868e8827ed6` | 204577 |
| editorial-explainer | 0.2.1 | `80ce570ac25a3fa892a80f6e57b93048892f4e250eb3f3c6adadfcb833734da9` | 33485 |
| launch-kinetic | 0.2.2 | `21f8588f29c6a3c333be924f6eb2bce3af7a024096a44968307740d512e8c82e` | 2469760 |
| vfx-and-foley | 0.2.1 | `d9f3cea242842370c69c0e65c1ba05e4e173dca19d88ed6180fc1f849e79a2a9` | 31983 |

## Runtime versions

CI-pinned: Go 1.26.6 (`go.mod`), Node.js 24.18.0, Python 3.12
(`.github/workflows/ci.yml`), Remotion 4.0.484
(`remotion-composer/package.json`). Measured on the recording host
(Linux x86_64, 2026-12-15): Node.js v24.22.1, Python 3.12.3, FFmpeg and
FFprobe 8.1.2. Go and a Chromium browser were not available on that host,
so the render control below is exercised where CI provides them and
skips cleanly elsewhere; browser backend/version measurement is
[facet#119](https://github.com/kayiik/facet/issues/119)'s scope, not
assumed here.

## Synthetic control (shareable, in CI)

`tests/fixtures/m0/recipe.mjs` is a 90×160, 12 fps, 4 s (48-frame)
canvas-frame composition with one colour beat per second
(`#10243e`, `#14532d`, `#713f12`, `#e4572e`). The test generates the
audio from the definition in `fixture.json` — a 733 Hz tone at amplitude
0.25, 48 kHz mono, with 5 ms impulses at 0.5/1.5/2.5/3.5 s — renders
through the normal `canvas_compose` path with `audio_path`, then asserts
on the decoded output: duration 4 s, an audio stream present, 733 Hz
dominating 633/833 Hz in each second (Goertzel), first beat
blue-dominant and last beat red-dominant. Scene controls generate
red/white/blue 1 s segments (cuts expected at 0/1/2 s) and a continuous
3 s take (no cuts) with FFmpeg lavfi and run `scene_detect` on them.

Run with:

```sh
go test ./internal/toolbox/ -run 'TestM0' -count=1 -v
```

## The three reported failures (named inputs)

Each is recorded in `fixture.json` with its named input, expected
behaviour and baseline observation. The unfixed cases are records, not
passing assertions: each M0 fix flips its own case to a passing
regression test, as #118 has.

1. **Supplied sound dropped on the remotion route — fixed**
   ([facet#118](https://github.com/kayiik/facet/issues/118)). Named
   input: `launch-kinetic/quick-vertical-hook` through `canvas_compose`
   with `audio_path` set to the generated 733 Hz tone. Expected: 733 Hz
   decodable in each of the four seconds. Baseline: `renderCanvasRemotion`
   never reads `audio_path` (nor seed, cues or slice bounds), so the
   sound is silently dropped; hyperframes and canvas-frame honour it.
   Now `status: "fixed"` in `fixture.json`: every route honours
   `audio_path` under the preserve/replace/mix semantics declared in
   `canvasRouteSupport` (mix is rejected on canvas-frame, which embeds
   no sound; slices and the determinism check are canvas-frame only
   and rejected before rendering elsewhere; seed and cues reach
   remotion/hyperframes as props). Regression coverage:
   `TestCanvasRemotionSuppliedAudio` (733 Hz in all four seconds,
   timed impulses, invalid audio and unsupported slices rejected
   before rendering with the previous file preserved),
   `TestCanvasMuxAudioModes` (embedded sound under replace/mix, short
   and long inputs, failed mux preserves the previous file) and
   `TestCanvasFrameAdjacentSlicesAudio` in
   `internal/toolbox/canvas_audio_test.go`.
2. **Scene cuts on the football reference**
   ([facet#120](https://github.com/kayiik/facet/issues/120)) — **fixed**.
   The reference stays private and out of source control; only the compact
   measurements already published in #120 are recorded: expected cuts at
   frames 109, 704 and 864, no extras, zero false cuts on flash,
   fast-pan and continuous synthetic controls. Baseline: `scene_detect`
   was threshold-only, with no adaptive mode, confidence or keyframes.
   Now `scene_detect` and `reference_analyze` share one core with an
   explicit-threshold mode (historical behaviour) and an adaptive mode
   (local-outlier selection with a persistence check that rejects
   single-frame flashes and finds dark edits under a fixed threshold),
   returning per-cut confidence and frame times plus per-scene keyframe,
   accent colours and editable subject/contact annotations. Regression
   coverage in `internal/toolbox/scene_detect_test.go`, including a
   shareable synthetic football-shape control with cuts at frames 109,
   704 and 864; the private-reference check itself awaits whoever holds
   the reference.
3. **Renderer capability unchecked — fixed**
   ([facet#119](https://github.com/kayiik/facet/issues/119)). Named
   input: the 48-frame synthetic control here, plus the 48-frame valley
   and skinned fixture in #119. Expected: WebGL2 draw/readback, backend
   and version reporting, explicit CPU mode, no silent hardware use.
   Baseline: `canvas_compose` doctor reports availability and paths only. Now the trusted runner probes WebGL2 in explicit SwiftShader CPU mode (48-frame valley + skinned draw/readback), refuses hardware/unknown backends, preflights scratch space with streaming encode, and doctor/verify report backend, paths, version, free scratch and capability (#119). Chrome 159 without verified software mode is explicitly unsupported by that refusal.

A fourth negative case, the recipe layout/animation warnings
([facet-recipes#11](https://github.com/kayiik/facet-recipes/issues/11):
`website-showcase` at 960×540 and 1920×1080, `anime-ui-punch` `#burst`
tweens at 0.70–0.75 s), is recorded alongside them in `fixture.json` —
now `status: "fixed"`, with launch-kinetic synced to 0.2.2 above.

## Not in this lock

- The original 60.6 s continuous reproduction: capture once when a
  runtime upgrade or release qualification needs it (delivery index,
  facet#114); routine CI uses the short control above.
- Chrome 152/159 measurements, ARM64/Windows coverage and asset-rights
  confirmation: facet#116/#119 scope. ARM64 and Windows are deferred to
  release qualification; unclear-rights assets stay excluded.
- Any private reference material. Publish only shareable inputs and
  compact measurements.
