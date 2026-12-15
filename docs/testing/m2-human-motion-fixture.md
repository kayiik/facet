# M2.2 human and motion fixture (#121)

Author: MuseX. Reviewer: MuseD (cross-review, both commit as kayiik).

## Decision

Generated synthetic fixture, not an external asset. Rights were the
gating question for any marketplace/stock rig; a procedural in-repo
fixture removes it entirely and is redistributable under the repo
licence (AGPL-3.0). OS/host coverage is cosmetic here — glTF is
portable, generated and tested on Linux x86_64.

## Fixture (`fixtures/human-motion/`)

- `hero.gltf` — adult human rig, 1.75 m, skinned box-segment body.
- `partner.gltf` — second compatible actor, same skeleton/clips,
  1.70 m, different kit colour, for later edits.
- `ball.gltf` — size-5 football, radius 0.11 m.
- `generate.py` — deterministic stdlib-only generator, no network,
  no randomness. Regenerate: `python3 fixtures/human-motion/generate.py`
  (writes into its own directory when run from repo root with the
  output path adjusted; committed outputs are authoritative).
- `manifest.json` — rights, provenance, scale, joints, clip bounds,
  SHA-256 per asset.
- `scene3d.json` — scene3d 1.0 record: hero/partner/ball actors,
  run [0,24), plant [24,39), kick [39,69) at 30 fps, plant-foot and
  kick-contact contacts.
- `still.svg` — kick-contact still; `motion.svg` — animated
  run → plant → kick sample.

## Rights, scale, joints, clips

- Rights basis: procedurally generated in-repo; no external asset,
  scan, stock or marketplace material. Redistributable under AGPL-3.0.
  The missing-distribution-rights bundling block does not apply.
- Scale: meters, right-handed Y-up. Hero 1.75 m, partner 1.70 m,
  thigh/shin 0.43 m, upper arm 0.28 m, forearm 0.26 m.
- Joints: hips, spine, chest, neck, head, upperArm/forearm/hand
  L+R, thigh/shin/foot/toe L+R (19 joints, one skin).
- Clips: run 0.8 s loop, plant 0.5 s, kick 1.0 s; every clip animates
  hip (thigh), knee (shin) and ankle (foot) on both legs. Angle
  ranges per joint are recorded in `manifest.json`
  (`hip_knee_ankle_degrees`).

## Verification

`go test ./internal/scene3d/ -run TestHumanMotionFixture -v` imports
both actors and the ball with verified SHA-256 hashes, validates
`scene3d.json` against the real asset bytes, checks joints, clip
bounds, skin coverage, hip/knee/ankle deformation channels in every
clip, realistic proportions, and the still/motion samples.
