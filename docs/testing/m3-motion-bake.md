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
  `CompareMotion`, and `ContactLock`. Contact inspection validates
  the marker and window bounds up front, always measures the
  declared window start/end (a window between regular samples
  cannot be skipped), preserves the signed separation of largest
  absolute value, and flags it outside ±tolerance — a foot 5 cm
  below target, a 1/60 s contact at 31 samples, and a missing
  marker are regression controls (`TestMotionContactInspectionControls`).
- `internal/scene3d/contact_bake.go` — `BakeContactLock` (follow-up
  below): writes the contact correction into the delivered action
  file's translation keys and measures the re-parsed result.
- `fixtures/motion-bake/retargeted-kick-contact-locked.gltf` — the
  delivered, corrected action (SHA-256
  `70137b82bdaf44eb9fea3438cc95dfba92d77e45dc3127aa3ec14244c61fe8f8`);
  the raw `retargeted-kick.gltf` is retained unchanged as the
  failing control. `generate.py` mirrors the bake and reproduces
  the corrected file byte-for-byte; the Go test is the authority.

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
  not hidden. As first landed that offset lived only in the
  measurement — see the follow-up below.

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
| After contact lock (offsets added in test) | — | drift/separation ≤ 0.02 m ✓ |
| Delivered corrected file, re-parsed | — | drift 0.000000 m, separation ~0 ✓ |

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

## Follow-up: correction baked into the delivered action

Independent player verification (facet `ccca30f`, recipes
`5a3771d`) reopened this issue: shuffled replay was exact (5/5),
but the played clip's plant foot still slid **0.056972 m** over
frames 0–29 against the 0.02 m tolerance, because `ContactLock`
offsets were added to measured poses in the test and no correction
travelled to the player.

`BakeContactLock(data, opts)` now persists the correction in the
action file itself. It shifts the translation keys of every
topmost animated node — animated nodes with no animated ancestor,
so a hierarchical rig shifts its root joint once and BoneDry's
flat world-space bake shifts all 16 joints — by the per-key root
offset, converted into each node's parent space. Only the
embedded buffer's translation floats change; every other JSON
field and buffer byte is preserved, and the source bytes are
never mutated. Non-LINEAR interpolation, a topmost node without
a translation channel, and external buffers are refused. The
report measures source and corrected files by re-parsing and
sampling them, never by adding offsets in the measurement.

Measured on the delivered
`retargeted-kick-contact-locked.gltf` (foot_L, window 0–1 s,
ground 0.05 m, frames at 30 fps):

| Check | Raw bake (control) | Delivered corrected |
|---|---|---|
| Drift, frames 0–29 | 0.056972 m ⚠ | 0.000000 m ✓ |
| Drift, frames 0–30 | 0.061821 m ⚠ | 0.000000 m ✓ |
| Signed separation | +0.090651…+0.126505 m ⚠ | ~0 (7×10⁻¹⁰ m) ✓ |
| Shuffled seeks 22/0/15/7/29 | identical to sequential | identical to sequential |
| Max baked root offset | — | 0.126505 m, 16 nodes × 31 keys |
| Inspection flags | contact drift/separation | none |

The corrected file differs from the raw bake only in the embedded
buffer line; its SHA-256 is in the manifest, and the test
regenerates it byte-for-byte from the raw file, checks the source
digest is unchanged, and keeps the raw file failing as the
negative control. GLB input bakes to GLB output, and a synthetic
hierarchical rig shifts only its root joint.

## Retest corrections (19 Dec 2026)

Two exact-head retest defects were fixed without broadening the importer:

- **Byte-range isolation before baking.** `BakeContactLock` now resolves the
  actual byte spans of every translation output it will write (accessor
  component type/type, accessor offset, bufferView offset/length/stride, and
  strided elements) before altering any byte. It refuses if a written
  accessor index is shared by another channel or take, if any other accessor
  descriptor overlaps those bytes (including a distinct-index descriptor over
  the same range, another take's sampler input, or a strided descriptor), or
  if another referenced bufferView/image overlaps. The same output index
  written by two selected channels also refuses. A safe explicit refusal is
  used rather than cloning; refused calls return no corrected bytes or report
  and leave the input unchanged. `TestContactBakeRefusesAliasedOutputs` pins
  the shared-index and distinct-index same-range refusals on the public
  fixture: the unselected `other_take` `foot_L` at 0.5 s stays
  `[-0.423056, 0.173489, -0.110000]` (no 0.123508 m shift) and the source
  bytes are unchanged. `TestContactBakeRefusesOverlappingInputAccessor`,
  `TestAccessorByteSpansStrideAndIsolation`,
  `TestContactBakeRefusesMeshReferencedOutput` and the positive
  `TestContactBakePreservesSeparateOtherTake` control cover the remaining
  isolation cases and safe preservation.
- **One shared rigid-bake policy.** `rigidScaleIsIdentity` in `motion.go`
  (`rigidScaleTolerance = 1e-4`, absent scale or exactly three components
  each within tolerance) is now called by both `ParseMotion` and
  `CheckRigidBake`. Any node `matrix` key (including an explicit identity
  matrix) refuses on both routes, as do animated scale channels and
  non-LINEAR interpolation; float32 identity noise remains accepted.
  `TestRigidBakePolicyAgreesAcrossRoutes` pins agreement across unmodified,
  noise, inside/outside tolerance, 1.01, wrong-shape scale, identity matrix,
  matrix replacing TRS, animated scale and STEP cases.

Verification on this revision: `go test ./internal/scene3d/ -count=1` and
`go test ./internal/toolbox/ -count=1` pass; `go vet` is clean on both
packages. The installed-player recheck and side-by-side evidence remain owed
before #126 closes; no issue acceptance or release readiness is claimed here.

## Honest limits

- Replay evidence is Facet's sampler/FK at shuffled times, not the
  installed Three.js player (that surface is facet-recipes; the
  first-shot integration is #127). The corrected file was not
  re-run through the recipes scene-player in this follow-up; it is
  the same standard glTF (skin, clip, node set) with only
  translation-key floats changed, measured with the sampler/FK
  over exactly the keys the player consumes. A player re-check of
  the corrected file remains the closing evidence.
- The correction pins the plant foot for the whole window and
  rests it at ground height by moving the root; it does not
  re-pose the leg, so knee/ankle angles are the bake's own and
  the whole body travels with the offset (max 0.127 m). Windows
  narrower than the clip leave a step at the window edges.
- The side-by-side is a stick-figure sample from sampled poses,
  not a rendered frame.
- Regeneration needs the pinned BoneDry binary
  (`facet install bonedry`); routine tests use the committed bake
  and need no download.

## Verification

`go test ./internal/scene3d/ -run 'TestMotion|TestContactBake' -v`
— compare, contact lock, delivered-file bake (sequential +
shuffled, raw negative control, byte-identical regeneration),
GLB bake and refusals, hierarchical rig, shuffled replay,
wrong-skeleton/truncated flags, contact false-pass controls
(both gap directions, missed window, missing marker, invalid
bounds), manifest hashes, GLB/glTF pose equality. Full suite: `go test -short ./...`.
