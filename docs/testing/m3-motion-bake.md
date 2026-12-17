# M3.2 motion bake and inspection (#126)

Author: MuseD. Reviewer: MuseX (cross-review, both commit as kayiik).
Starting main `fb916145cec6da1961a51d78d41ae54ec55e6810` (claim was
recorded at `af11132…`; PR #162 landed in between, this lane is based
on the newer head).

## What landed

BoneDry 0.2.0 (pinned and installable since #123) is integrated as
the motion-bake author: the prepared #121 kick is retargeted onto
BoneDry's partner biped, and Facet imports and inspects the exported
bake instead of trusting it.

- `fixtures/motion-bake/kick.bd` — the BoneDry script:
  `load_anim` → `biped_rig("partner")` → `retarget(foot_lock=true)`
  → `root_motion("in_place")` → `lint(foot_slide=true)`, run
  `--strict` (exit 0, 31 frames, clip `kick_retargeted`).
- `fixtures/motion-bake/generate.py` — deterministic regeneration:
  isolates the kick clip (BoneDry `load_anim` takes the first clip
  and only GLB), axis-rotates it into BoneDry convention, runs the
  pinned binary, converts the export to text glTF, renders the
  side-by-side, writes the manifest with SHA-256 per asset.
- `fixtures/motion-bake/retargeted-kick.gltf` — the bake, committed
  as text glTF with embedded buffer (BoneDry exports binary GLB;
  the importer accepts both and a test proves identical poses).
- `fixtures/motion-bake/side-by-side.svg` — prepared kick vs
  retargeted kick (contact-locked) at t = 0 / 0.35 / 0.55 / 1.0 s.
- `internal/scene3d/motion.go` — `ParseMotion` (GLB + embedded-buffer
  glTF, external buffers refused), `Sample` (deterministic pose at
  any time; shuffled replay is bit-identical), `Inspect` (duration,
  root motion, bone mapping, joint excursion vs limits, contact
  residuals, wrong-skeleton and truncated-clip flags),
  `CompareMotion`, and `ContactLock`.

## Findings that shaped this

- **Axis convention.** The fixture rig is lateral-X / forward-+Z,
  root `hips`; BoneDry's biped is lateral-Z / forward-+X, root
  `pelvis`, arms `upper_arm_*`, no neck/hand/toe, plus `tail_*`.
  Retargeting without rotating the source `(x,y,z) -> (z,y,-x)`
  produces a bake turned 90°: plant foot at z=-0.53 m instead of
  x=-0.42 m. With the rotation the bake is faithful (below).
- **BoneDry presets do not author this kick.** `actuate` and
  `ik_track` on the biped export static feet, and `swing_attack`
  moves only the pelvis; retarget is the working motion path in
  0.2.0. A diagnostic walk/run cycle was not used as evidence.
- **Contact is inherited, not fixed, by retarget.** The prepared
  kick is stylised: plant foot drifts 0.066 m and floats up to
  0.133 m. The retargeted bake drifts 0.062 m and floats up to
  0.177 m (0.127 m over its 0.05 m rest height); BoneDry
  `foot_lock`/`clean_mocap`/`polish_motion` do not ground it.
  Inspection flags both over the 0.02 m tolerance. Facet's import
  correction is `ContactLock`: a per-sample root offset (max
  0.127 m) pinning the plant foot horizontally and resting it at
  ground height, after which drift and separation are within
  tolerance. The pose is untouched; the correction is reported,
  not hidden.

## Measured comparison (31 samples, 30 fps)

| Check | Prepared kick | Retargeted kick |
|---|---|---|
| Duration | 1.000 s (4 sparse keys) | 1.000 s (31 baked keys) |
| Root motion | in place (0 m) | in place (0 m) |
| Bone mapping | identity | hips→pelvis, upperArm→upper_arm, 14/14 core bones, extra tail_1/2 |
| Thigh_R excursion | 113° | 117° (limit 130°) |
| Kicking-foot travel | 1.728 m | 1.672 m (97%) |
| Plant-foot drift (raw) | 0.066 m ⚠ | 0.062 m ⚠ |
| Plant-foot separation (raw) | 0.083 m over 0.05 ⚠ | 0.127 m over 0.05 ⚠ |
| After contact lock | — | drift/separation ≤ 0.02 m ✓ |

Joint excursion is measured from the first key, not from rest:
rest conventions differ (BoneDry thigh rest is ~180°), so from-rest
angles are not comparable across the two skeletons. In the flat,
world-space bake, shin local excursion (28°) is likewise not the
prepared rig's local knee bend (90°); foot travel and thigh
excursion are the preserved-action evidence.

Negative controls in the test: expecting the full prepared skeleton
(neck/hand/toe) flags the biped as wrong skeleton by name; expecting
2 s flags the 1 s clip as truncated; the ball asset has no kick
clip and sampling it errors; an external buffer URI is refused.

## Honest limits

- Replay evidence is Facet's sampler/FK at shuffled times, not the
  installed Three.js player (that surface is facet-recipes; the
  first-shot integration is #127). The bake is standard glTF with
  skin and clip, so the player consumes the same file.
- The side-by-side is a stick-figure sample from sampled poses,
  not a rendered frame.
- Regeneration needs the pinned BoneDry binary
  (`facet install bonedry`); routine tests use the committed bake
  and need no download.

## Verification

`go test ./internal/scene3d/ -run TestMotion -v` — compare, contact
lock, shuffled replay, wrong-skeleton/truncated flags, manifest
hashes, GLB/glTF pose equality. Full suite: `go test -short ./...`.
