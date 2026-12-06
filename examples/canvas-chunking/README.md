# Canvas-frame choreography example

The same 18 second chunking explainer as `remotion-composer/src/examples/ChunkingExplainer.tsx`,
drawn through the stock canvas-frame contract (`meta` + `renderFrame`) instead
of React. One persistent document, sequential annotations, one camera move and
synced captions; the caption, chapter and presenter lanes stay outside the
camera.

- `plan.mjs` — targets, phrases, beats, marks, overlay lanes and the camera move.
- `recipe.mjs` — the art direction and `renderFrame`.
- `lib/choreography.mjs` — vendored from `remotion-composer/runtime/choreography.mjs`; do not edit.

Check it (offline, no browser):

```sh
node --test examples/canvas-chunking/check.mjs
```

Run the real stopped-clock runner (set `FACET_BROWSER` to the Chromium binary
Facet installs, or the headless shell Remotion uses):

```sh
FACET_BROWSER=/path/to/chrome-headless-shell \
  node --test examples/canvas-chunking/check.mjs
```

The recipe takes cue times from the `cues` argument the runner already passes,
so replacing the narration or changing the pace moves the annotations with it.
