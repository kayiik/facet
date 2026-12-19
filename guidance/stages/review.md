# Stage: review

**Run by:** the critic: the `facet-critic` agent where the host supports separate agents (it did not write what it judges, so it reviews without the writer's bias); otherwise you, from this guide, judging the work as if someone else made it.
**Records:** `final_review` for the rendered video; a `review` record for each critique.

## When the critic reviews

Four times, each against that stage's review focus and success list (`pipeline_describe` with the stage), the style, the taste profile and the stance's quality bar:

1. **the concepts** (proposal): genuinely different, grounded in the research, feasible with the configured providers;
2. **the script:** hook, turn, beats that earn their place, length, voice, facts;
3. **the cut** (edit): timeline against script and scene plan, pacing, captions, sound, delivery promise;
4. **the final video** (this stage).

Every other stage gets a self-review against its checklist before it is presented.

## Running the critic: bounded wait and recovery

- Invoke `facet-critic` synchronously in the foreground where the host allows it. Where the host runs it as a background task, give the wait a bounded timeout (for example 10 minutes); never wait indefinitely or poll without a deadline.
- Before each invocation, prepare a clean attempt for that stage and round:
  - Never overlap critic invocations for a project stage and round. If an earlier call timed out or lost its return, stop or cancel it and confirm it can no longer write into the project before retrying; if the host cannot confirm that, do not start another call: stop and report the timeout, stage and round.
  - Preserve any existing `projects/<name>/artifacts/review-<stage>-<round>.json` and, for the final video, `projects/<name>/artifacts/final_review.json` by moving them into a unique quarantine directory such as `projects/<name>/artifacts/.superseded/<timestamp>/`; leave the target paths absent so only a newly written record can appear there.
  - For the final video, measure the current render with `media_probe` before invoking the critic and keep its path and `sha256` for checking the result.
- The critic writes `projects/<name>/artifacts/review-<stage>-<round>.json` (and `projects/<name>/artifacts/final_review.json` for the final video) before returning. That written record is authoritative if the return is lost.
- If the critic call times out, errors or returns without a verdict, read those record paths from disk. Accept a record only when it is newly written at the target path during this invocation, is complete, and matches the current stage, round and artifact: the stage record has `stage` equal to the stage under review, `round` equal to this round and `subject` equal to the reviewed record or render path. For the final video, both the stage record `review-review-<round>.json` and `final_review.json` are required: `final_review.json` must also be complete, with `output_path` equal to the current render path, `round` equal to this round and `metadata.output_sha256` equal to the current render's measured `sha256`. Never accept one record as a substitute for the other.
- If any required record is missing or incomplete, or is stale, from another stage, round or artifact, or does not match the current artifact digest, do not advance or deliver, do not invent a review and do not wait indefinitely: stop and report the timeout, stage, round and missing or mismatched record path to the operator.
- Never start a third round. The round 1 / round 2 ceiling applies whether the verdict came from the return or from the written record.

## How to critique

- **Accurate.** Every finding points at something: a field, a line, a timestamp, a frame. If you cannot point to it, you are guessing.
- **Complete.** When you find one problem, look for the rest of its kind before you return.
- **Constructive.** Every critical finding carries a concrete fix ("Section 3 is 180 words for 10 seconds; cut to 25 words", not "too long"). A concern you cannot fix precisely is an investigation note, not a critical finding.
- **Severity.** Critical: broken, false, missing, or against the approved plan; must be fixed. Suggestion: clearly better if fixed. Nitpick: polish. Do not inflate.
- **Decide.** No critical findings: pass, with suggestions noted. Critical findings: revise, then review again. At most two rounds; after the second, pass with the open issues recorded as warnings. Never block indefinitely.

A `review` record (`artifacts/review-<stage>-<round>.json`) holds the stage, the round, and the findings, each with an id, a severity, a description that says where, what is wrong and the fix, and its disposition.

## Final review method

1. **Measure with explicit expectations.** Call `output_review` with the explicit expected profile (width, height, fps), the duration with its tolerance, the video codec, the pixel format, and audio presence (required, codec, sample rate, channels), plus frame samples and an evidence directory under `review/`. Checks you omit are reported `assumed`, not verified. Add `contact_sheet`, and `coverage` with the `timing_path` and the `captions_path`, to measure narration and caption coverage, gaps and loudness (`describe` gives their exact shape). For example:

   ```json
   {"input": "renders/final.mp4", "profile": {"width": 1920, "height": 1080, "fps": 30},
    "checks": {"duration": {"expected": 60, "tolerance": 1.5}, "video_codec": "h264", "pixel_format": "yuv420p",
               "audio": {"required": true, "codec": "aac", "sample_rate": 48000, "channels": 2}},
    "samples": {"type": "uniform", "count": 12}, "evidence_dir": "review/evidence"}
   ```

2. **Look at the pictures yourself:** the contact sheet and a frame from the middle of every scene (`frame_sample`). Blank or frozen frames, wrong backgrounds, stretched or missing media, broken overlays, unreadable or clipped text, captions in a platform's dead zone, a weak opening frame, a wrong name, number or call to action. `visual_qa` adds frame-level checks when you need them.
3. **Listen.** Narration present and complete to the last word; music audible and lowered under the voice; no clipping, no unexpected silence; loudness on target.
4. **Check the promise.** The delivery promise is visible: a motion-led video moves, a source-led video is led by its source, a data explainer shows its data. The engine and mode used are the ones locked. Nothing was silently downgraded.
5. **Check the content.** Facts on screen match the research; supplied speech keeps its meaning and context; product behaviour shown is real, or labelled as illustration.
6. **Atelier work: distinctness.** Could this be any other product's video? Does it reuse a look from an earlier piece? Does each scene have its own primary subject? Does the signature device appear in one or two beats rather than everywhere? A "yes, no, no, no" pattern fails.
7. **Judge it as the audience would,** against the stance's quality bar and its list of things to avoid.
8. **Send fixes to the stage that can make them:** audio to compose, pictures to assets or the scene plan, length to the script, sync to the edit. Re-render and review again, at most two rounds.

## The record

`final_review` (`artifacts/final_review.json`): the output path; status (pass, revise or fail); checks for the technical probe, the visual spot-check, the audio spot-check, promise preservation (delivery promise honoured, engine used, any downgrade) and captions (expected, present, coverage, drift); the issues found; and the recommended action (present to the operator, re-render, revise the edit, revise assets, block).

## Approval

None at this stage. The producer presents the video, the review summary and the known limits at the delivery approval in `publish`.

## Tools

`output_review`, `frame_sample`, `visual_qa`, `media_probe`, `audio_probe`; `script_check` and `plan_check` for the script and cut reviews; planning: `pipeline_describe`, `describe`, `guidance`.
Craft: `guidance/craft/storytelling.md`, `guidance/craft/hooks-and-pacing.md`, `guidance/craft/taste-direction.md`, `guidance/craft/captions.md`, `guidance/craft/sound-design.md`.
