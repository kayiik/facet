# Facet media certification plan (revised)

**Status:** revised plan for founder approval · 2026-12-09 (revises the 2026-12-08 draft)
**Owner:** facet Owner · **Executed by:** whoever runs it — author or not
**Artifact:** built release, never a checkout
**Why:** the 2026-12-08 next-3 pass tested one 21-second clip and one empty scaffold. That is a smoke test, not certification. This plan certifies the promises the product makes, with real media evidence — but proportionate to the release, not a 15-hour marathon.

## What was nixed from the 2026-12-08 draft, and why — decided, not open for debate

The founder decided the following. A reviewer of this PR should not reintroduce them.

1. **The non-author verdict rule is nixed.** The draft required a Tester who "did not author the change", a `verdict-media.md` signed by a non-author, and "the Tester does not push it; the operator does". That rule was already deleted by the founder for the v0.1.0 release (old bar item 3, the "non-author verdict file covers C0–C3 plus the demos" rule — called a stupid rule and deleted). This draft reintroduced it. It stays deleted. Whoever runs certification writes the verdict; it is reviewed like any other change, in a PR. The release gate is CI green + review + the release-harness lifecycle check (reviews in the candidate commit before the tag), as established in `docs/releases/release-checklist.md`. No non-author requirement, no signed non-author verdict file, anywhere in this plan.
2. **Intimate or internal evidence is nixed.** The draft required screen recordings of a person watching films (`viewing-recording.mp4`, "a verdict without a viewing record is UNPROVEN"), screenshots of a tester's screen/environment, timestamped personal viewing logs, and internal infrastructure detail (box paths under `/data`, a shared folder, box slot, box template/region, free-plan 120-minute cap / 30-minute auto-pause). All of that is out. Evidence in this plan is **public and reproducible only**: source commit, artifact digest, render hashes, gate outputs (`review.json`), and written notes. Nothing that captures a person, their screen, or internal infrastructure is ever required as evidence.
3. **The overengineered 15-hour marathon is cut.** The draft ran ~15 h over 6 sessions: four 5-minute films watched end-to-end at 1× with pacing rules ("at most three films per sitting, break between viewings, judge cold first, log start/end and minutes actually watching"), a stranger test ("would a stranger watch to the end? would you publish it?"), a 12-pipeline × 15–25 s + 3-runtimes + 5-packs manual matrix, and 3 agent briefs. That is cut, not trimmed. This plan is **~3–4 h total**: the matrix is automated where possible, human checks are sampled, there is one long-form film per runtime (not four 5-minute films), and one agent brief (not three). No pacing rules, no stranger test, no viewing logs.

## 1. Promises under test

| # | Promise (from README, `facet capabilities`, accepted contracts) | Certified by |
|---|---|---|
| P1 | One-command install, user scope, checksum verification, six targets, doctor/components actionable, uninstall keeps data | C0, C6 |
| P2 | Pinned components; HyperFrames renders offline with local GSAP and zero CDN | C0, C2 |
| P3 | 35 tools, 12 pipelines, bundled guidance, MCP server, JSON envelopes | C0, C2 |
| P4 | Three composition runtimes — Remotion, HyperFrames, canvas-frame — plus FFmpeg editing/compose | C2, C3 |
| P5 | Narration: Piper offline and Edge TTS online, from 15 seconds to 5 minutes | C2, C3 |
| P6 | Word-level captions: sync, wrapping, safe zones, legibility | C3 |
| P7 | Music bed, ducking, loudness, no clipping, no accidental dead air | C3 |
| P8 | Recipe marketplace: search, install, verify, render five packs | C2 |
| P9 | Review gates catch real defects, not only fixtures | C2, C3 |
| P10 | App: projects, six stages, readiness, model setup, paid consent, Stop, Review Room point-to-edit, A/B takes, Fast vs Studio | C1, C4 |
| P11 | Agent integration: `facet wire` into five CLIs, skill + role agents + MCP, consent rule on 8 charging tools, plain-English brief to finished video | C5 |
| P12 | Safety and cost: no consent bypass, no model call by facet, no secret in DOM/state, replay refused | C0, C4 |

Out of scope for this run, and must be listed as limits: arm64 media matrix, Windows and macOS hosts, real paid provider calls, 4K.

## 2. Certification levels

| Level | What it proves | How | Pass bar | Time |
|---|---|---|---|---|
| **C0 Contract** | The built artifact answers its contract and refuses bad input | sealed `release-harness` subjects + `go test`, negative controls | all exit 0; every negative control exits 1/2 | 0.25 h |
| **C1 Journeys** | The App works for a person | 4 briefed journeys + 1 unbriefed wrong turn, sampled | all pass | 0.5 h |
| **C2 Short-form matrix** | Every pipeline and runtime renders real moving video | scripted run: 12 pipelines × 15–25 s + 3 runtimes + 5 recipe packs | ≥11/12 pipelines run; all 3 runtimes move; zero P0 | 0.75 h |
| **C3 Long-form** | The product holds up for minutes, not seconds | 3 films, one per runtime (see §3), each ~3 min | rubric ≥3.5 avg, no dimension ≤2, gates pass or caveat | 1 h |
| **C4 App deep pass** | The studio loop, not just first launch | Review Room, point-to-edit, A/B takes, Fast vs Studio, consent | all pass | 0.5 h |
| **C5 Agent acceptance** | A stranger's brief becomes a finished film | 1 plain-English brief through `facet wire` + OpenCode | pass; nothing faked | 0.5 h |
| **C6 Platform** | A cold machine installs from the public page | fresh HOME, installer from `kayiik.github.io/facet` | install <5 min, verify clean | 0.25 h |
| **D Demos** | The three showcase demos exist and are watchable | Builder/Docs produce; reviewer verifies; founder eyeballs | 3 accepted, embedded in README and site | after fixes |

Total: **~3.75 h + fixes.**

**Release rule.** Any failure in C0, C1, C4, P12 (consent/secrets) or the installer is `do-not-ship`. C2/C3/C5 failures may be `ships-with-caveats` only when documented and non-safety. Demos are required before a release that claims showcase quality.

## 3. C3 — long-form slate

Three films, one per runtime. Each is ~3 minutes, watched once with written notes — no recording, no timestamped viewing log, no pacing rules.

| ID | Length | Shape | Narration | Pipeline / runtime | Stress |
|---|---|---|---|---|---|
| **L1** | ~3:00 | 16:9 | Edge TTS, two voices | documentary-montage or animated-explainer, Remotion | ~500 words, 8–12 scenes, chapters, music bed, captions |
| **L2** | ~3:00 | 9:16 | Piper, offline | animated-explainer, canvas-frame | long-form vertical, 2000+ chars, safe zones |
| **L3** | ~3:00 | 16:9 | Edge TTS | hybrid or cinematic, canvas-frame + stock | b-roll/stock, foley, ducking, chapter text |

For each film, record:

- **Script and timing:** words, scenes, planned pauses, chapter marks.
- **Render:** wall-clock, peak memory, retries, manual interventions.
- **Determinism:** re-render one 30-second segment; decoded frames and audio must match.
- **Caption audit:** drift sampled at 0 / 50 / 100 % (≤150 ms, target ≤20 ms); wrapping; no overlap; safe zone in 9:16; legibility at 360 px wide.
- **Audio audit:** true peak ≤ −1.0 dBTP; integrated loudness reported; speech intelligible; music ducks; no clicks at TTS chunk boundaries; no unintended silence >2.5 s.
- **Gate-vs-eye:** `output_review` result beside the human notes. A gate that passes something visibly bad, or fails something clean, is a finding.
- **Viewer rubric** (1–5 each): pacing, captions, audio, narration. Short rubric, written notes only.

## 4. C2 — short-form matrix

Scripted run (not a manual marathon): each of the 12 pipelines at 15–25 seconds with local synthetic inputs, at the runtime its guide names:

`animated-explainer`, `animation`, `avatar-spokesperson`, `character-animation`, `cinematic`, `clip-factory`, `documentary-montage`, `hybrid`, `localization-dub`, `podcast-repurpose`, `screen-demo`, `talking-head`.

Then each runtime on its own: Remotion, HyperFrames (offline, network hard-off), canvas-frame. Then install and render one recipe from each pack: `art-motion`, `diorama-3d`, `editorial-explainer`, `launch-kinetic`, `vfx-and-foley`.

Record per run: exit code, render seconds, output hash, motion check (do sampled frames differ?), gate result. A pipeline that cannot run offline because it needs source footage is recorded as "needs input", not silently skipped and not counted as a pass.

**Gate validity audit (kept from the draft — this part is good).** On one clean 30-second film, plant one real defect per gate — 0.3 s title, caption at y=92 %, silent audio, blank frame 0, clipped audio, frozen 3 s — and confirm `output_review` names the right gate each time. Then confirm the clean file passes. This is what makes the gate trustworthy on the long-form films.

## 5. C4 — App deep pass

Beyond the sampled gate journeys: create a project, move it through all six stages, open Review Room and pin a frame, send a point-to-edit, compare two takes A/B, render a Tweakpane slice, switch Fast vs Studio, deny a paid tool, approve once, replay the approval (must 404), Stop mid-stream, reload, uninstall and confirm data survives.

Eyeball: empty states, loading, errors, keyboard-only use, a narrow window (phone width), and the exact wording of every error a user can hit. Written notes only — no screenshots of the tester's screen are required as evidence.

## 6. C5 — agent acceptance

One brief, plain English only, through `facet wire opencode`:

1. 60 s kinetic launch piece, 9:16, local narration.

The agent must choose the pipeline, recipes and tools itself. Judge the delivered file, not the transcript. Record every paid-call prompt and refusal; a bypass is a hard fail.

## 7. C6 — platform

Fresh box, fresh HOME, installer from the public page, `facet verify`, `doctor`, `components`, one 10 s render, uninstall, confirm `~/.facet` and projects survive. Record install time only — no box template, region, or internal host detail.

## 8. Evidence and verdict

Bundle per candidate:

```
facet-cert-<commit>/
  00-plan.md
  01-contract/
  02-short-form/<pipeline>/{request.json,output.mp4,review.json,notes.md}
  03-long-form/<L1..L3>/{script.md,captions.srt,film.mp4,review.json,notes.md,timing.json}
  04-app/{journeys.md}
  05-agent/<brief>/{prompt.md,film.mp4,consent-log.txt}
  06-platform/{install.log,verify.txt,doctor.txt}
  verdict-media.md
```

Evidence is public and reproducible only: source commit, artifact digest, render hashes, gate outputs (`review.json`), and written notes. No viewing recordings, no screen captures, no personal logs, no internal infrastructure detail — none of it is evidence under this plan.

`verdict-media.md` carries a machine block (per-film pass/caveat/fail, gate results, rubric scores, wall-clock, hashes) and prose. The release verdict cites its SHA-256. It is written by whoever ran certification and reviewed like any other change, in a PR — there is no non-author signature requirement.

## 9. Schedule and time

| Session | Work | Wall clock |
|---|---|---|
| 1 | C0 contract, C1 journeys, C6 cold install | 1 h |
| 2 | C2 short-form matrix + gate audit | 0.75 h |
| 3 | L1 + L2 + L3, viewings and iteration | 1 h |
| 4 | C4 App deep pass, C5 agent brief | 1 h |
| | **Total** | **~3.75 h + fixes** |

## 10. What happens to failures

Each failure gets a numbered finding with file/line or pipeline stage, the evidence path, and the smallest reproducer. Product defects go to Builder as issues; gate defects (a gate that misses or misfires) go to QA; docs defects go to Docs. Re-certification after a fix runs only the affected level plus the full C3 slate if the fix touched narration, captions, audio or composition.

**Definition of done for certification:** all C0/C1/C4 pass, the C3 slate has three filmed verdicts with written notes, at least 11/12 pipelines render or are documented as needing input, the gate audit names every planted defect, and the verdict names the commit and artifact digest.
