# Stage: intake

**Run by:** the producer, in the main conversation.
**Records:** `brief`; also `source_media_review` when the operator supplies footage, audio or images.

Use these questions selectively when developing a brief. A specific edit can go straight to the relevant tool.

## Inputs

- The operator's request, in their own words.
- Anything supplied: footage, audio, images, a script, a brand kit, a website or product, a music track.
- A reference video ("make something like this"). Run the reference analysis first (the `facet-reference-analyst` agent, or yourself from `guidance/stages/research.md`); its `video_analysis_brief` answers most questions about tone, pacing and structure. A reference is inspiration; footage to be edited is source material. Do not confuse them.

## Method

1. **Start from what was said.** Ask about missing details only if the answer would materially change the work. Otherwise make sensible choices, state consequential assumptions and proceed.
2. **Consider the details that matter** to the production:
   - purpose: teach, sell, inspire, document, entertain;
   - audience: who watches and what they already know;
   - platform: where it plays, which sets the frame size and the length;
   - tone: what it should feel like;
   - references: videos or looks they admire;
   - outcome: what the viewer should do or feel afterwards;
   - constraints: deadline, must-include, must-avoid, and whether paid steps are welcome.
   Keep the operator's own words where they reveal intent.
3. **Platform defaults**, when the operator has no preference: TikTok, Reels and Shorts at 1080×1920, 15 to 60 s; YouTube at 1920×1080, 60 to 180 s for an explainer; LinkedIn 60 to 120 s, landscape or square. Say which defaults you assumed.
4. **Inspect everything supplied before planning.** Never infer content from a file name. For each file run `media_probe` (duration, size, frame rate, audio streams); for video also `scene_detect` and `frame_sample`, and look at the frames. Note what is actually in it, the quality risks (low resolution, mono or noisy audio, shaky or dark footage, burned-in text, framing that will not survive a vertical crop) and what it can be used for.
   Spoken material needs a transcript for selection, captions and translation. The `transcription` capability may be unavailable: ask for a transcript or subtitle file (SRT or VTT) the operator already has, and say plainly what can and cannot be planned without one.
5. **Choose an approach.** Use `pipelines_list` and `pipeline_describe` for production methods that fit. Borrow from several if helpful. The stance follows the main job of the video.
6. **Restate the brief** in two or three sentences: what, for whom, where, how long, how it should feel, what the viewer takes away. Invite correction.

## Autonomy mode

Honor requested checkpoints. For a first draft use `fast`. When the operator wants a staged process use `studio`. If writing a formal brief, record the choice in `autonomy_mode` (omitting the field retains the studio default).

- `studio` (default): full staged approvals — brief → proposal → script → scene plan → assets → compose → review. Each approval point stops and ends the turn, as in `skills/facet/SKILL.md`.
- `fast` prepares a first draft directly, checks the output and presents it for feedback. A recipe is optional.

`fast` never skips paid-tool consent: a paid call is announced and approved first in both modes, and the `facet hook claude` gate and the Facet App paid-tool approval dialog ask in both modes. If the operator has not said paid steps are welcome, `fast` still stops for each paid approval — choosing `fast` is not consent to spend.

## The records

`brief` (`artifacts/brief.json`): title; a working hook; key points as concrete claims, not topics; the core message, one sentence the viewer remembers tomorrow; call to action; tone; style direction; target audience; target platform; target duration; reference material; `autonomy_mode` (`studio` or `fast`). Inferred and unknown answers are marked, never invented.

`source_media_review` (`artifacts/source_media_review.json`): one entry per file, marked reviewed, with its technical probe, content summary, transcript summary when there is one, representative frames, quality risks and what it is usable for; then an overall summary and the planning implications (what the material supports, what it cannot carry, what is missing).

## When intake is also the approval point

Pipelines without research and proposal stages (most footage-led ones, avatar and localization) go from intake straight to the script. Their intake ends with the plan a proposal would otherwise give, recorded in the brief's metadata:

- the treatment, with two or three options when the material can go different ways, and your recommendation;
- the outputs: how many, frame sizes, durations, platforms;
- `render_runtime`, `composition_mode`, `renderer_family` and `delivery_promise`, presented as in `guidance/stages/proposal.md`;
- captions, voice and music; paid steps with their credit notes; what needs a capability that is unavailable, with the alternative.

In studio mode, present the plan and wait at the agreed approval point. Otherwise continue with the draft.

## Review checklist

- Purpose, audience, platform, length and tone are stated or marked as assumed.
- Key points are claims; the core message is one sentence.
- Every supplied file was inspected, and the plan relies only on what is in it.
- Nothing the operator did not say is presented as their wish.

## Avoid

- A numbered questionnaire, or asking what was already answered.
- Assuming an explainer. Listen for cinematic, animation, product or footage-led work.
- Holding up a clear brief with questions research can answer.

## Tools

Planning: `capabilities` (preflight), `pipelines_list`, `pipeline_describe`, `guidance`.
Media: `media_probe`, `audio_probe`, `scene_detect`, `frame_sample`.
Craft: `guidance/craft/storytelling.md`, `guidance/craft/short-form.md`, `guidance/craft/long-form.md`, `guidance/craft/reference-analysis.md`.
