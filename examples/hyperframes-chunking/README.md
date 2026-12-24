# HyperFrames/GSAP choreography example

The same 18 second chunking explainer, written for HyperFrames: a plain HTML
root, one paused GSAP timeline registered on `window.__timelines["root"]`, and
one screen-space SVG layer for the anchored marks.

- `plan.mjs` — targets, phrases, beats, marks, overlay lanes and the camera move.
- `cues.json`, `props.json` — the Facet cue document and its pace/cue map.
- `hyperframes.json` — the stock scaffold config, unchanged.
- `compositions/chunking.mjs` — paints `seekState(timeline.time())` on every seek.
- `assets/vendor/choreography.mjs` — vendored from `remotion-composer/runtime/choreography.mjs`; do not edit.

Check it (offline, no browser):

```sh
node --test examples/hyperframes-chunking/check.mjs
```

HyperFrames needs its locally installed GSAP bundle. `hyperframes_compose` with
`operation: "doctor"` reports the install; under it the bundle is
`node_modules/gsap/dist/gsap.min.js`. Copy it to `assets/vendor/gsap.min.js`
(gitignored), then lint and render with that same pinned CLI:

```sh
INSTALL=/path/to/dependencies/hyperframes
cp "$INSTALL/node_modules/gsap/dist/gsap.min.js" assets/vendor/
CLI="$INSTALL/node_modules/hyperframes/bin/hyperframes.mjs"
node "$CLI" lint
node "$CLI" render --output /tmp/chunking.mp4
```

`index.html` is already a complete workspace; do not run
`scaffold_workspace` over it, because that rewrites `index.html`.
