// Checks for the HyperFrames/GSAP choreography example (kayiik/facet#10).
//
//   node --test examples/hyperframes-chunking/check.mjs
//
// The default block is offline: the plan, the cue document, the pure scene
// state and the static composition contract. When FACET_HYPERFRAMES points at
// the pinned HyperFrames CLI (and gsap is vendored), it also lints and renders
// the workspace for real.
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";
import test from "node:test";
import { fileURLToPath } from "node:url";

import {
  annotationGeometry,
  cameraRect,
  checkCueBoundaries,
  seekState,
} from "./assets/vendor/choreography.mjs";
import { CUES, PLAN, WORDS } from "./plan.mjs";
import { DURATION, paintScene, prepareMarks, sceneState } from "./compositions/chunking.mjs";

const dir = path.dirname(fileURLToPath(import.meta.url));
const html = readFileSync(path.join(dir, "index.html"), "utf8");
const composition = readFileSync(path.join(dir, "compositions", "chunking.mjs"), "utf8");
const cuesDocument = JSON.parse(readFileSync(path.join(dir, "cues.json"), "utf8"));
const props = JSON.parse(readFileSync(path.join(dir, "props.json"), "utf8"));
const workspace = JSON.parse(readFileSync(path.join(dir, "hyperframes.json"), "utf8"));

// The smallest DOM the composition touches: enough to prove each seek writes
// the camera transform, the anchored marks and the caption words, without a
// browser or a renderer harness.
function fakeNode(tag) {
  const classes = new Set();
  const node = {
    tagName: tag,
    attributes: new Map(),
    children: [],
    style: {},
    dataset: {},
    textContent: "",
    _id: "",
    _classes: classes,
    classList: {
      toggle(name, on) {
        if (on) classes.add(name);
        else classes.delete(name);
      },
    },
    appendChild(child) {
      node.children.push(child);
      return child;
    },
    replaceChildren() {
      node.children = [];
    },
    setAttribute(name, value) {
      node.attributes.set(name, String(value));
      if (name === "id") node._id = String(value);
    },
    getAttribute(name) {
      return node.attributes.has(name) ? node.attributes.get(name) : null;
    },
    querySelector(selector) {
      return collect(node, (n) => n._id === selector.slice(1))[0] ?? null;
    },
    querySelectorAll(selector) {
      return collect(node, (n) => n.tagName === selector);
    },
  };
  return node;
}

function collect(node, match, out = []) {
  for (const child of node.children) {
    if (match(child)) out.push(child);
    collect(child, match, out);
  }
  return out;
}

function fakeRoot() {
  const root = fakeNode("div");
  const camera = fakeNode("div");
  camera.setAttribute("id", "camera");
  const marks = fakeNode("svg");
  marks.setAttribute("id", "marks");
  const caption = fakeNode("div");
  caption.setAttribute("id", "caption");
  root.appendChild(camera);
  root.appendChild(marks);
  root.appendChild(caption);
  return { root, camera, caption };
}

test("paintScene renders camera, marks and captions offline", () => {
  const previous = globalThis.document;
  globalThis.document = {
    createElement: (name) => fakeNode(name),
    createElementNS: (_namespace, name) => fakeNode(name),
  };
  try {
    const { root, camera, caption } = fakeRoot();
    const marks = prepareMarks(root);
    const scene = { root, marks, words: WORDS, pace: 1 };
    const t = 4.5;
    const state = sceneState(t);
    paintScene(scene, state, t);

    assert.equal(
      camera.style.transform,
      `translate(${state.camera.x}px, ${state.camera.y}px) scale(${state.camera.scale})`,
    );

    const annotation = state.annotations.find((a) => a.id === "a_p1");
    assert.ok(annotation, "the passage highlight is active at 4.5s");
    const mark = marks.get("a_p1");
    assert.equal(mark.group.style.display, "");
    assert.equal(mark.shape.getAttribute("x"), String(annotation.bbox.x));
    assert.equal(mark.shape.getAttribute("y"), String(annotation.bbox.y));
    assert.equal(mark.shape.getAttribute("width"), String(annotation.bbox.width));
    assert.equal(mark.label.textContent, "passage");

    const inactive = marks.get("a_boundary");
    assert.equal(inactive.group.style.display, "none");

    const spans = caption.querySelectorAll("span");
    assert.ok(spans.map((span) => span.textContent).includes("passages."));
    assert.deepEqual(
      spans.filter((span) => span._classes.has("on")).map((span) => span.textContent),
      ["passages."],
    );
  } finally {
    globalThis.document = previous;
  }
});

test("both runtime examples run the same plan", async () => {
  const canvas = await import("../canvas-chunking/plan.mjs");
  assert.deepEqual(PLAN, canvas.PLAN);
  assert.deepEqual(CUES, canvas.CUES);
  assert.deepEqual(WORDS, canvas.WORDS);
});

test("hyperframes.json is the stock scaffold config", () => {
  assert.equal(workspace.registry, "https://raw.githubusercontent.com/heygen-com/hyperframes/main/registry");
  assert.deepEqual(workspace.paths, {
    blocks: "compositions",
    components: "compositions/components",
    assets: "assets",
  });
});

test("the plan passes the cue-boundary checks", () => {
  assert.deepEqual(checkCueBoundaries(PLAN, CUES), []);
});

test("cues.json and props.json carry the plan's cue times", () => {
  assert.equal(cuesDocument.version, "1.0");
  assert.deepEqual(
    cuesDocument.cues.map((cue) => [cue.id, cue.start_sec, cue.end_sec]),
    CUES.map((cue) => [cue.id, cue.start_sec, cue.end_sec]),
  );
  for (const cue of cuesDocument.cues) assert.deepEqual(props.cues[cue.id], cue);
  assert.equal(props.pace, 1);
});

test("scene state is a pure function of time", () => {
  for (const t of [0, 0.6, 4.5, 6.5, 7.7, 12, 17.9]) {
    assert.deepEqual(sceneState(t), sceneState(t), `t=${t}`);
  }
  assert.notDeepEqual(sceneState(4.5), sceneState(10.5));
});

test("one camera move frames the chunk region and holds", () => {
  assert.equal(sceneState(5.5).camera.scale, 1);
  assert.ok(sceneState(7).camera.scale > 1);
  assert.deepEqual(sceneState(12).camera, sceneState(8.4).camera);
});

test("annotations stay attached through the camera move and a pace change", () => {
  const annotation = PLAN.annotations.find((a) => a.id === "a_boundary");
  for (const [t, pace] of [[6.45, 1], [6.7, 1], [6.45 * 1.25, 1.25]]) {
    const state = seekState(PLAN, CUES, t, { pace });
    const beat = state.beats.find((b) => b.id === "b_boundary");
    assert.ok(beat, `beat inactive at t=${t} pace=${pace}`);
    const geometry = annotationGeometry(annotation, beat, state.camera, { width: PLAN.width, height: PLAN.height });
    assert.deepEqual(geometry.targetRect, cameraRect(state.camera, beat.targetRect));
    assert.ok(
      Math.abs(geometry.bbox.x - (geometry.targetRect.x + geometry.targetRect.width) - 8) < 1e-9,
      `t=${t} pace=${pace}`,
    );
  }
  // At 1.25x the same beat starts at 1.25x its cue second, and its mark is
  // still locked to the target.
  const stretched = sceneState(6.371 * 1.25 + 0.05, 1.25);
  assert.ok(stretched.beats.some((beat) => beat.id === "b_boundary"));
});

test("index.html is a self-contained HyperFrames root", () => {
  assert.match(html, /data-composition-id="root"/);
  assert.match(html, /data-duration="18"/);
  assert.match(html, /data-width="1080"/);
  assert.match(html, /data-height="1920"/);
  assert.match(html, /data-facet-cues="cues\.json"/);
  assert.match(html, /data-facet-pace="1"/);
  assert.match(html, /src="\.\/assets\/vendor\/gsap\.min\.js"/);
  assert.match(html, /import \{ install \} from "\.\/compositions\/chunking\.mjs"/);
  assert.match(html, /window\.__timelines\["root"\] = install\(\)/);
  assert.doesNotMatch(html, /https?:\/\//);
  assert.doesNotMatch(html, /Math\.random|Date\.now|fetch\s*\(/);
});

test("the composition builds one paused, seek-driven timeline", () => {
  assert.equal(DURATION, 18);
  assert.match(composition, /timeline = gsapApi\.timeline\(\{\s*paused: true,/);
  assert.match(composition, /seekState\(/);
  assert.match(composition, /paintScene\(/);
  assert.doesNotMatch(composition, /Math\.random|Date\.now|fetch\s*\(/);
  // The SVG namespace is the one allowed URL-looking string; nothing loads.
  assert.doesNotMatch(composition, /https?:\/\/(?!www\.w3\.org)/);
});

test("the HyperFrames CLI lints the workspace", (t) => {
  const cli = process.env.FACET_HYPERFRAMES || "";
  const gsap = path.join(dir, "assets", "vendor", "gsap.min.js");
  if (!cli || !existsSync(cli) || !existsSync(gsap)) {
    t.skip("set FACET_HYPERFRAMES to the pinned CLI and vendor gsap.min.js to run the real checks");
    return;
  }
  const lint = spawnSync(process.execPath, [cli, "lint", "--json"], {
    cwd: dir,
    encoding: "utf8",
    maxBuffer: 20 * 1024 * 1024,
  });
  assert.equal(lint.status, 0, `${lint.stdout}\n${lint.stderr}`);
});

test("the HyperFrames CLI renders the workspace offline", (t) => {
  const cli = process.env.FACET_HYPERFRAMES || "";
  const gsap = path.join(dir, "assets", "vendor", "gsap.min.js");
  if (process.env.FACET_HYPERFRAMES_RENDER !== "1") {
    t.skip("set FACET_HYPERFRAMES_RENDER=1 to run the full HyperFrames render");
    return;
  }
  if (!cli || !existsSync(cli) || !existsSync(gsap)) {
    t.skip("set FACET_HYPERFRAMES and vendor gsap.min.js to render");
    return;
  }
  const out = path.join(os.tmpdir(), `facet-hyperframes-chunking-${process.pid}.mp4`);
  const render = spawnSync(
    process.execPath,
    [cli, "render", "--output", out, "--fps", "30", "--workers", "1", "--quiet"],
    { cwd: dir, encoding: "utf8", maxBuffer: 20 * 1024 * 1024 },
  );
  assert.equal(render.status, 0, `${render.stdout}\n${render.stderr}`);
  assert.ok(existsSync(out));
});
