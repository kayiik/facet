# Stage: compose

Use the simplest route that delivers the agreed picture and sound. For an existing clip a single edit can be enough.

## Recipes and 3D shots

Read `result.installed_recipes` from `capabilities` or use `facet recipes list --json` for local directories. Inspect a recipe with `recipe_describe`. Search and install additional packs only as needed.

Call `canvas_compose` with `operation: "render"`, `recipe`, `props` and `output_path`. An ID uses the most recently installed version of its pack. For a specific version or project copy, use `recipe_dir` instead of `recipe`. The manifest selects canvas-frame, HyperFrames or Remotion. Supply a soundtrack with `audio_path`. See `guidance/runtimes/composition-modes.md` for audio modes and route limits.

For an animated GLB, copy the scene-player recipe into the project and put the model inside the copy. Pass that directory as `recipe_dir`, a relative `props.model` and the desired `clip` or `cuts`. Adjust look, camera, lens and timing without changing the installation.

## Local canvas-frame composition

If a project needs its own drawing code, a folder with `recipe.mjs` is enough. The existing runner supplies a 2D canvas and handles timing, encoding and the soundtrack.

```js
export const meta = { width: 1280, height: 720, fps: 30, duration: 4 }
export function renderFrame(ctx, { width, height, t, duration, props }) {
  ctx.fillStyle = "#101820"
  ctx.fillRect(0, 0, width, height)
  ctx.fillStyle = props.color ?? "white"
  ctx.fillRect(0, height / 2, width * t / duration, 8)
}
```

Save the example as `scene/recipe.mjs` in the project. Then call `canvas_compose` with `{"operation":"render","recipe_dir":"scene","output_path":"renders/draft.mp4","width":1280,"height":720,"fps":30,"duration":4}`. Add `audio_path` for narration or other soundtrack. The installed runner provides the runtime; keep your scene code and assets in the project rather than copying or inspecting the runner.

`t` and `duration` are seconds. Draw from the current time so a partial render can start anywhere. The runner also passes `frame`, `fps`, `cues` and a seeded `rng()`. For local assets, export an optional async `init(ctx, opts)` and load them once using URLs relative to `import.meta.url`. Keep assets inside the folder. Network access is blocked. For a slice use inclusive `from_frame` and `to_frame`. Set `"determinism_check": true` only for controlled frame comparisons.

## Timeline and finishing

- Use rendered shots as clips. `canvas-frame` is a recipe runtime. For a timeline use `video_compose` with Remotion or FFmpeg, or `hyperframes_compose` for an HTML workspace. For simple cuts use `source_edit` or `video_stitch`.
- Match the edit to the narration. Use `audio_mix` for balance, `color_grade` for picture matching and `ffmpeg_caption_burn` for burned captions where needed.
- For long jobs check `estimate`. When it reports `prefer_shell`, use `facet tools run <tool> --input <file>`. If a runtime fails, preserve the user's constraints when choosing an alternative. Consult them before changing an agreed requirement.
- Check playback, timing, sound and legibility against the brief. Keep a `render_report` for a formal handoff.

## Tools

`video_compose`, `hyperframes_compose`, `audio_mix`, `color_grade`, `video_stitch`, `video_trimmer`, `source_edit`, `subtitle_gen`, `ffmpeg_caption_burn`, `media_probe`; planning: `describe`, `estimate`.
Runtimes: `guidance/runtimes/remotion.md`, `guidance/runtimes/hyperframes.md`, `guidance/runtimes/ffmpeg.md`, `guidance/runtimes/composition-modes.md`, `guidance/runtimes/scene-types.md`.
Vendor: `guidance/vendor/remotion-best-practices/SKILL.md`, `guidance/vendor/hyperframes/SKILL.md`, `guidance/vendor/hyperframes-cli/SKILL.md`, `guidance/vendor/ffmpeg/SKILL.md`.
Craft: `guidance/craft/color-grading.md`, `guidance/craft/sound-design.md`, `guidance/craft/captions.md`.
