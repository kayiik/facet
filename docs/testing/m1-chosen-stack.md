# M1.3 chosen stack: adopt/hold record (facet#125)

Author: MuseX. Reviewer: MuseD (cross-review, both commit as kayiik).
Recorded 2026-12-16 on host `htch-runtime` (Linux x86_64, kernel
7.0.0-57-generic, 4 CPU, 8 GB RAM), starting from facet `main` `2c5dd8d`.
Free lane throughout: no paid calls, no spend. OS coverage beyond this
host is CI runners plus release stage, per standing direction; trials on
one named host prove that host, not every operator machine.

The candidate set is the one facet#125 names. Newer releases exist for
some candidates (Chrome 162, Piper 1.9.2, Compa 0.0.4 were all current
on the recording date); they are not qualified here and no row below
claims them.

## Adopt/hold rows

| Candidate | From | Decision | Evidence (tested revision, command, expected, observed) |
| --- | --- | --- | --- |
| Chrome headless shell | 152.0.7977.30 → 159.0.8154.107 | **Adopt 159** | Stock runner first, as required: `facet tools run canvas_compose` with `{"operation":"doctor"}` on the pinned 152 reported `capability: webgl2-software`, `backend: software`, SwiftShader ANGLE, 48 frames, readback left `[26,204,51,255]` right `[230,51,26,255]`. The same probe with `CHROME_PATH` at a downloaded Chrome for Testing 159.0.8154.107 reported the identical capability, backend, renderer string and readback pixels. Pins for win64, linux64, linux-arm64, mac-arm64 and mac-x64 were taken from the actual downloads (SHA-256 and size in `internal/components/pins.go`); Chrome for Testing now builds linux-arm64, so the Remotion 149.0.7790.0 exception is retired and every platform gets the same browser version. A fresh `facet install browser` on the branch installed 159.0.8154.107 and the doctor probe passed on it. |
| Three.js | r180 → r187 (0.187.0) | **Hold r180** | Character differences were measured, not assumed: the in-repo skinned hero (`fixtures/human-motion/hero.gltf`, sha256 `40746ca6…`) was rendered at all 69 scene frames (run 0–23, plant 24–38, kick 39–68 at 30 fps, 320×420, Chrome 152 SwiftShader) under npm `three@0.180.0` and `three@0.187.0`. All 69 frames differ: 71,113–72,238 of 134,400 pixels per frame (52.9–53.7%), but the largest channel delta anywhere is 11/255 (typically 4–6) — a global colour/lighting shift, with poses and geometry visually identical on the contact sheet. That is a new visual baseline for every character frame, and facet#125 requires the changed character frames to be reviewed before a new baseline is accepted; the 27 frames named in the issue are not in either repo, so that review cannot be signed off from repo evidence alone. r187 also drops the minified builds facet-recipes vendors (`three.module.min.js` 338,908 B + `three.core.min.js` 381,124 B in r180; r187 ships only unminified `three.module.js` 658,900 B + `three.core.js` 1,474,799 B), so adopting changes the diorama-3d pack's vendoring and size. Recovery: a facet-recipes lane that vendors r187 deliberately, rebuilds the pack, and gets the frame review signed off. Until then r180 stays, as the starting pair requires. |
| Remotion | 4.0.484 → 4.0.549, all packages together | **Adopt 4.0.549** | `remotion`, `@remotion/cli` and `@remotion/media-utils` moved together in `remotion-composer/package.json`; the regenerated lockfile holds 30 Remotion packages (direct and transitive) and every one is 4.0.549, none at 4.0.484. `npm ci`, `npm run typecheck` and `npm test` in the composer: typecheck clean, 58/58 tests pass including the render tests. A fresh `facet install remotion` on the branch installed Remotion 4.0.549. `TestChosenStackPinsTogether` now fails if any Remotion package drifts from the others. |
| Piper | 1.8.0 → 1.9.1, caption retiming | **Adopt 1.9.1** | Same voice (`en_US-lessac-medium`, pinned digests unchanged), same two-line request through `facet tools run piper_tts` with `timing_path`: 1.8.0 produced 5.403 s (lines 0–2.434, 2.784–5.403), 1.9.1 produced 5.393 s (lines 0–2.466, 2.816–5.393); in both, word timings end at the measured duration and the first line re-anchors to the measured onset (+56 ms / +60 ms). Honest caveat: Piper synthesis is not deterministic run-to-run in either version (repeat 1.9.1 runs of the same request measured 5.480 s, 5.486 s, 5.625 s), so caption retiming is only correct because Facet times captions from each render's measured audio, never from a cached duration. A fresh `facet install piper` on the branch installed piper-tts 1.9.1 and narrated with retimed captions. Caption *size* on Linux is facet#153/PR #161, not this row. |
| Compa kernel | 0.0.1 → 0.0.3, cancellation and consent | **Adopt 0.0.3** | All six release archives were downloaded; each archive SHA-256 matches the digest GitHub publishes for the v0.0.3 release, kernel digests inside them are now pinned in `scripts/release_contract.py`, and `LICENSE`/`NOTICE` digests are unchanged from 0.0.1. `python3 scripts/fetch-compa-kernel.py` fetched and pin-verified the linux/amd64 kernel. Cancellation and consent were exercised against the real 0.0.3 kernel with a scripted local model (no paid call): `FACET_APP_KERNEL=<0.0.3 kernel> FACET_APP_FACET=<branch facet> go test ./internal/app/kernel/compa/ -run TestRealKernel -count=1` passed (24.9 s) — a paid tool waited for window approval and ran once approved, a paid tool via the shell was refused and never ran, and cancelling a long render aborted the turn. CI's `COMPA_VERSION` moved to 0.0.3 with the pins. Compa 0.0.4 exists and is not qualified here. |

## Combined chosen pins: M0 repeat

On a fresh runtime built from the branch, `facet install node browser
piper remotion` installed Node 24.24.0, Browser 159.0.8154.107, Piper
1.9.1 and Remotion 4.0.549 from the new pins. Against those combined
pins:

- `canvas_compose` doctor: `webgl2-software`, SwiftShader, 48 frames,
  readback identical to the Chrome 152 stock runner.
- M0 repeat: `go test ./internal/toolbox/ -run TestM0 -count=1` with
  `CHROME_PATH` at the installed 159 shell — fixture lock, synthetic
  composition render (733 Hz decodable in each second, first beat
  blue-dominant, last red-dominant) and synthetic scene controls all
  pass. The M0 fixture's recorded baseline versions stay as recorded;
  this is a repeat on new pins, not a rewrite of the baseline.
- Piper narration with caption timing on the combined install: ok,
  timings retimed to the measured duration.

## Trials: three cold, three warm

Workload: the M0 synthetic composition through the public CLI
(`facet tools run canvas_compose`, render, 90×160, 12 fps, 4 s, 48
frames, generated 733 Hz tone as `audio_path`) on the combined chosen
install, host `htch-runtime`. Cold = fresh scratch directory and fresh
browser profile per trial; warm = same scratch reused. The OS page
cache was not dropped (no privilege to do so on this host), so "cold"
does not mean cold-cache; wall times show the difference is small
either way. Peak RAM is the sampled RSS of the facet process tree;
peak scratch is the sampled size of the trial's `TMPDIR` during the
run (the streaming encode cleans up after itself, so end-of-run
scratch is ~0).

| Trial | Wall (s) | Peak RAM (MiB) | Peak scratch (MiB) | Output |
| --- | ---: | ---: | ---: | --- |
| cold 1 | 3.639 | 543.5 | 2.75 | 78,780 B, sha256 `54b77775…` |
| cold 2 | 3.477 | 542.0 | 1.81 | identical |
| cold 3 | 3.832 | 544.1 | 1.79 | identical |
| warm 1 | 4.092 | 544.1 | 1.79 | identical |
| warm 2 | 3.526 | 536.9 | 2.76 | identical |
| warm 3 | 3.538 | 538.2 | 2.74 | identical |

All six outputs are byte-identical
(`54b7777582a1be431e582646c7c43a4d967bc05f1d546a0ad70fb8494a363bd8`).

## What this does not establish

- Windows, macOS and ARM64 behaviour of the new pins: digests are
  pinned from the real downloads and CI covers those runners, but no
  native trial ran there (deferred to release stage).
- Three.js r187 in the diorama-3d pack, and the 27-frame review:
  held, recovery above.
- Chrome 162, Piper 1.9.2, Compa 0.0.4: newer than the candidate
  set, not qualified.
- Long-form (60.6 s) reproduction on the new pins: the M0 short
  control and the composer render tests ran; the long reproduction
  stays a release-qualification item per the M0 lock.
