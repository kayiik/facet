# Stage: compose

**Run by:** the editor.
**Record:** `render_report`.

The video becomes a playable file: rendered with the engine and mode that were locked, with its mix, captions and loudness, in the frame size the platform needs.

## Recipes and 3D shots

Use `capabilities` to find installed recipe IDs. For more options, `recipe_search` lists the contract and shapes. Inspect the pack with `recipe_describe` and install only what is needed with `recipe_install`. See `facet recipes list --json` for local directories. Each installed recipe has a `recipe.json` with its props.

Call `canvas_compose` with `operation: "render"`, `recipe`, `props` and `output_path`. Duration is in seconds. For a specific version or project copy, use `recipe_dir` instead of `recipe`. The manifest selects canvas-frame, HyperFrames or Remotion. A canvas-frame shot can be trimmed with inclusive `from_frame` and `to_frame`. Only request `"determinism_check": true` when comparing controlled frame output.

For a supplied GLB, copy the installed scene-player recipe folder into the project and put the model under that copy. Use the copy as `recipe_dir`, a relative `props.model` and the desired animation `clip` or `cuts`. Direct the shot with look, camera tracks, lens or time remapping. Keep project assets out of the shared installation. Check framing and action in the rendered shot.

## Timeline inputs

For a larger edit use the rendered clips as sources. `canvas-frame` is a recipe runtime. Do not pass it as the `render_runtime` of `video_compose`. Use the edit decisions, asset manifest and narration timing where applicable.

## Method

1. **Use the agreed treatment.** A single recipe can produce the finished video. For timeline assembly use the engine in `edit_decisions`.
   - **remotion:** `video_compose` with the edit decisions. Templated work renders the stock compositions (`Explainer`, `CinematicRenderer`, `TalkingHead` and the others); atelier work renders the project's own entry through `bespoke`.
   - **hyperframes:** `hyperframes_compose` with the workspace. Lint and validate must pass before the render; spot-check frames at the beats before a full render.
   - **ffmpeg:** cutting and joining footage: `video_compose` on its FFmpeg path, `video_stitch`, `source_edit`.
2. **If the engine is unavailable or fails,** stop. Tell the operator what was attempted, what failed, whether it is setup, provider access, a tool fault or the design, the options, and your recommendation. Never swap engines, or turn motion into stills, without agreement.
3. **Before rendering:** every source exists; the narration is not longer than the video; the music covers the duration or loops; `estimate` reports the expected render time. When it says `prefer_shell`, run `facet tools run video_compose --input <file>` in the shell (in the background where the host allows) instead of through MCP.
4. **Sound.** Use `audio_path` for a prepared soundtrack on a recipe. `video_compose` supports narration and music ducking. For a rendered clip, `audio_mix` can balance source audio and a music track. Inspect the actual tool schema with `describe`.
5. **Picture finishing.** One consistent grade across mixed sources with `color_grade` when the treatment calls for it. Burned captions go on last with `ffmpeg_caption_burn` (size in pixels at the video's height, `highlight_color`, `font_file`).
6. **Several deliverables** (clips, frame sizes, languages): one render each, named by what it is: `renders/<name>-<variant>-<ratio>.mp4`. Render the most publishable first. If one fails, report it and finish the rest.
7. **Watch the result.** Keep the render report when the workflow calls for one.

## The record

`render_report` (`artifacts/render_report.json`): each output with path, format, codecs, resolution, fps, duration, file size and target platform; render time; warnings; verification notes.

## Review checklist

- The output exists and plays; duration within 5% of the target.
- The engine and mode used are the ones locked at the proposal.
- HyperFrames work passed lint and validate before the render.
- Narration audible throughout; music balanced; loudness normalised.

## Approval

None. The review stage follows immediately.

## Tools

`video_compose`, `hyperframes_compose`, `audio_mix`, `color_grade`, `video_stitch`, `video_trimmer`, `source_edit`, `subtitle_gen`, `ffmpeg_caption_burn`, `media_probe`; planning: `describe`, `estimate`.
Runtimes: `guidance/runtimes/remotion.md`, `guidance/runtimes/hyperframes.md`, `guidance/runtimes/ffmpeg.md`, `guidance/runtimes/composition-modes.md`, `guidance/runtimes/scene-types.md`.
Vendor: `guidance/vendor/remotion-best-practices/SKILL.md`, `guidance/vendor/hyperframes/SKILL.md`, `guidance/vendor/hyperframes-cli/SKILL.md`, `guidance/vendor/ffmpeg/SKILL.md`.
Craft: `guidance/craft/color-grading.md`, `guidance/craft/sound-design.md`, `guidance/craft/captions.md`.
