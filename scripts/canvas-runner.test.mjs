import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

import {
  validateManifest,
  createSeededRng,
  ffmpegAudioArgs,
  hashSeed,
  resolveSliceBounds,
  resolveEntryPath,
  posterFade,
  titleBaselineY,
  isBlankPoster,
  determinismSampleFrames,
  drawVideoFrame,
  runCanvasComposition,
  formatProgressLine,
  classifyWebGLBackend,
  chromiumCpuArgs,
  chromiumLaunchArgs,
  chromiumChildEnv,
  chromiumTempProfile,
  withStageTimeout,
  estimateScratchBytes,
  preflightScratch,
} from "./canvas-runner.mjs";

function findBinary(candidates) {
  for (const name of candidates) {
    try {
      const out = execFileSync("which", [name], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] }).trim();
      if (out) return out;
    } catch { /* ignore */ }
  }
  return "";
}

test("validateManifest accepts valid manifest and computes totalFrames", () => {
  const m = validateManifest({ width: 1280, height: 720, fps: 30, duration: 2.5, seed: 42 });
  assert.equal(m.width, 1280);
  assert.equal(m.height, 720);
  assert.equal(m.fps, 30);
  assert.equal(m.duration, 2.5);
  assert.equal(m.totalFrames, 75);
  assert.equal(m.seed, 42);
});

test("validateManifest rejects invalid dimensions, fps, and duration", () => {
  assert.throws(() => validateManifest({ width: 99999, height: 720, fps: 30, duration: 1 }), /width/);
  assert.throws(() => validateManifest(null), /manifest must be an object/);
  assert.throws(() => validateManifest({ width: 0, height: 720, fps: 30, duration: 1 }), /width/);
  assert.throws(() => validateManifest({ width: 1280, height: -1, fps: 30, duration: 1 }), /height/);
  assert.throws(() => validateManifest({ width: 1280, height: 720, fps: 0, duration: 1 }), /fps/);
  assert.throws(() => validateManifest({ width: 1280, height: 720, fps: 30, duration: 0 }), /duration/);
});

test("createSeededRng is deterministic and distinct across seeds", () => {
  const a1 = createSeededRng(hashSeed("scene-1", 5));
  const a2 = createSeededRng(hashSeed("scene-1", 5));
  const b = createSeededRng(hashSeed("scene-1", 6));
  const seq1 = Array.from({ length: 8 }, () => a1());
  const seq2 = Array.from({ length: 8 }, () => a2());
  const seqB = Array.from({ length: 8 }, () => b());
  assert.deepEqual(seq1, seq2);
  assert.notDeepEqual(seq1, seqB);
  for (const v of seq1) {
    assert.ok(v >= 0 && v < 1);
  }
});

test("audio args seek a sliced render into the track and cap it at the slice", () => {
  // A slice starting at frame 30 of 30 fps starts 1s into the audio, and
  // runs 2s: -ss goes before the audio -i, -t caps the segment (C3-9).
  const args = ffmpegAudioArgs({ audioPath: "track.mp3", audioOffsetSec: 1, audioDurationSec: 2 });
  assert.ok(args.indexOf("-ss") < args.indexOf("-i"), "-ss must precede the audio -i");
  assert.deepEqual(args.slice(args.indexOf("-ss"), args.indexOf("-ss") + 2), ["-ss", "1"]);
  assert.equal(args[args.indexOf("-t") + 1], "2");
  // A track shorter than the slice is padded, never -shortest: ffmpeg
  // must not exit while frames are still being written (EPIPE).
  assert.equal(args[args.indexOf("-af") + 1], "apad");
  assert.ok(!args.includes("-shortest"));
  // No slice, no seek: a render from frame 0 passes the whole track.
  assert.deepEqual(ffmpegAudioArgs({ audioPath: "track.mp3" }), [
    "-i", "track.mp3", "-map", "0:v:0", "-map", "1:a:0", "-c:a", "aac", "-b:a", "192k", "-shortest",
  ]);
  assert.deepEqual(ffmpegAudioArgs({}), []);
});

test("resolveSliceBounds defaults and validates bounds", () => {
  assert.deepEqual(resolveSliceBounds(60, undefined, undefined), { fromFrame: 0, toFrame: 59, count: 60 });
  assert.deepEqual(resolveSliceBounds(60, 10, 20), { fromFrame: 10, toFrame: 20, count: 11 });
  assert.throws(() => resolveSliceBounds(0), /totalFrames/);
  assert.throws(() => resolveSliceBounds(60, -1, 10), /out of bounds/);
  assert.throws(() => resolveSliceBounds(60, 0, 60), /out of bounds/);
  assert.throws(() => resolveSliceBounds(60, 25, 10), /cannot exceed/);
});

const browserPath = findBinary(["chromium", "chromium-browser", "google-chrome"]);
const ffmpegPath = findBinary(["ffmpeg"]);

test("offline render + determinism regression produces byte-identical frame hashes", { skip: !browserPath || !ffmpegPath }, async (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "facet-canvas-ok-"));
  try {
    const recipeSrc = `
      export const meta = { id: "fixture-ok", width: 320, height: 180, fps: 10, duration: 0.4, seed: "demo-seed" };
      export async function init(ctx, opts) {
        ctx.textBaseline = "top";
      }
      export function renderFrame(ctx, { frame, t, duration, width, height, props, rng }) {
        ctx.fillStyle = "#101820";
        ctx.fillRect(0, 0, width, height);
        const jitter = Math.floor(rng() * 10);
        const x = Math.floor((t / duration) * (width - 40)) + jitter;
        ctx.fillStyle = props.accent || "#f2aa4c";
        ctx.fillRect(x, 60, 32, 32);
      }
    `;
    fs.writeFileSync(path.join(dir, "recipe.mjs"), recipeSrc, "utf8");

    const out1 = path.join(dir, "render1.mp4");
    const out2 = path.join(dir, "render2.mp4");

    let r1;
    try {
      r1 = await runCanvasComposition({
        recipeDir: dir,
        outputPath: out1,
        browserPath,
        ffmpegPath,
        determinismCheck: true,
        props: { accent: "#00d4ff" },
      });
    } catch (err) {
      if (String(err?.message || "").includes("ERR_BLOCKED_BY_ADMINISTRATOR")) {
        t.skip("Chromium enterprise policy blocks loopback navigation in this environment");
        return;
      }
      throw err;
    }
    const r2 = await runCanvasComposition({
      recipeDir: dir,
      outputPath: out2,
      determinismCheck: true,
      browserPath,
      ffmpegPath,
      props: { accent: "#00d4ff" },
    });

    assert.equal(r1.ok, true);
    assert.equal(r1.rendered_frames, 4);
    assert.equal(r1.determinism_check.passed, true);
    assert.ok(fs.existsSync(out1) && fs.statSync(out1).size > 0);
    assert.ok(fs.existsSync(out2) && fs.statSync(out2).size > 0);
    assert.equal(r1.frame_hashes.length, 4);
    assert.deepEqual(r1.frame_hashes, r2.frame_hashes);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("negative control: recipe calling Math.random() fails validation", { skip: !browserPath }, async (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "facet-canvas-rand-"));
  try {
    fs.writeFileSync(
      path.join(dir, "recipe.mjs"),
      `export const meta = { width: 160, height: 90, fps: 10, duration: 0.2 };
       export function renderFrame(ctx) {
         ctx.fillRect(Math.random() * 50, 10, 20, 20);
       }\n`,
      "utf8"
    );
    try {
      await runCanvasComposition({ recipeDir: dir, browserPath, validateOnly: true });
      assert.fail("expected validation failure");
    } catch (err) {
      const msg = String(err?.message || "");
      if (msg.includes("ERR_BLOCKED_BY_ADMINISTRATOR")) {
        t.skip("Chromium enterprise policy blocks loopback navigation in this environment");
        return;
      }
      assert.match(msg, /Math\.random\(\) is forbidden/);
    }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("negative control: recipe attempting external network request fails validation", { skip: !browserPath }, async (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "facet-canvas-net-"));
  try {
    fs.writeFileSync(
      path.join(dir, "recipe.mjs"),
      `export const meta = { width: 160, height: 90, fps: 10, duration: 0.2 };
       export async function renderFrame(ctx) {
         try { await fetch("https://example.com/pixel.png"); } catch {}
         ctx.fillRect(0, 0, 10, 10);
       }\n`,
      "utf8"
    );
    try {
      await runCanvasComposition({ recipeDir: dir, browserPath, validateOnly: true });
      assert.fail("expected validation failure");
    } catch (err) {
      const msg = String(err?.message || "");
      if (msg.includes("ERR_BLOCKED_BY_ADMINISTRATOR")) {
        t.skip("Chromium enterprise policy blocks loopback navigation in this environment");
        return;
      }
      assert.match(msg, /External network request blocked/);
    }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("hashSeed and createSeededRng match the browser FNV-1a Mulberry32 golden vector", () => {
  const h = hashSeed("demo", 12);
  assert.equal(h, 3572042439);
  const rng = createSeededRng(h);
  assert.deepEqual([rng(), rng(), rng()], [
    0.12095704255625606,
    0.3890987716149539,
    0.22692494234070182,
  ]);
});

test("resolveEntryPath confines entry to recipeDir and normalizes separators", () => {
  const base = path.resolve(os.tmpdir(), "facet-entry-test");
  const norm = resolveEntryPath(base, "./sub/recipe.mjs");
  assert.equal(norm.relPosix, "sub/recipe.mjs");
  assert.equal(norm.entryAbs, path.join(base, "sub", "recipe.mjs"));

  assert.throws(() => resolveEntryPath(base, "../../outside.mjs"), /escapes recipe_dir/);
  assert.throws(() => resolveEntryPath(base, path.resolve(base, "..", "other.mjs")), /escapes recipe_dir/);
  assert.throws(() => resolveEntryPath(base, "."), /escapes recipe_dir/);
  assert.throws(() => resolveEntryPath(base, ""), /non-empty/);
});

test("top-level browser globals work without Node import and top-level violations are blocked", { skip: !browserPath }, async (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "facet-canvas-toplevel-"));
  try {
    // 1. Recipe touching window.document at top level in a plain .js file (no Node import possible).
    fs.writeFileSync(
      path.join(dir, "browser_only.js"),
      `const docTitle = window.document.title;
       export const meta = { width: 160, height: 90, fps: 10, duration: 0.2, name: docTitle };
       export function renderFrame(ctx, { width, height }) {
         ctx.fillStyle = "#224466";
         ctx.fillRect(0, 0, width, height);
       }
`,
      "utf8"
    );
    try {
      const res = await runCanvasComposition({
        recipeDir: dir,
        entry: "./browser_only.js",
        browserPath,
        validateOnly: true,
      });
      assert.equal(res.ok, true);
      assert.equal(res.determinism_check.passed, true);
    } catch (err) {
      if (String(err?.message || "").includes("ERR_BLOCKED_BY_ADMINISTRATOR")) {
        t.skip("Chromium enterprise policy blocks loopback navigation in this environment");
        return;
      }
      throw err;
    }

    // 2. Top-level Math.random() must fail inside Chromium sandbox.
    fs.writeFileSync(
      path.join(dir, "top_rand.mjs"),
      `const bad = Math.random();
       export const meta = { width: 160, height: 90, fps: 10, duration: 0.2 };
       export function renderFrame(ctx) { ctx.fillRect(bad * 10, 0, 10, 10); }
`,
      "utf8"
    );
    await assert.rejects(
      () => runCanvasComposition({ recipeDir: dir, entry: "top_rand.mjs", browserPath, validateOnly: true }),
      /Math\.random\(\) is forbidden/
    );

    // 3. Top-level external fetch() must fail inside Chromium sandbox.
    fs.writeFileSync(
      path.join(dir, "top_net.mjs"),
      `fetch("https://example.com/top.json").catch(() => {});
       export const meta = { width: 160, height: 90, fps: 10, duration: 0.2 };
       export function renderFrame(ctx) { ctx.fillRect(0, 0, 10, 10); }
`,
      "utf8"
    );
    await assert.rejects(
      () => runCanvasComposition({ recipeDir: dir, entry: "top_net.mjs", browserPath, validateOnly: true }),
      /External network request blocked/
    );
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("poster rule: frame 0 settled, title baseline clears overlay band (#89)", () => {
  // fadeIn(t, 0.8) was 0 at t=0 and blanked frame 0 (C3-8).
  assert.equal(posterFade(0, 0.8), 1);
  assert.equal(posterFade(0), 1);
  assert.equal(posterFade(0.4, 0.8), 0.5);
  assert.equal(posterFade(2, 0.8), 1);
  // Title baselines sit at or below 0.14h (C3-7), portrait and landscape.
  assert.equal(titleBaselineY(1920), 269);
  assert.ok(titleBaselineY(1080) >= 0.14 * 1080);
  assert.ok(titleBaselineY(720) >= 0.14 * 720);
  // Blank-poster detection matches the dead-air reading.
  assert.equal(isBlankPoster({ uniformFraction: 1 }), true);
  assert.equal(isBlankPoster({ uniformFraction: 0.995 }), true);
  assert.equal(isBlankPoster({ uniformFraction: 0.9 }), false);
  assert.equal(isBlankPoster(null), false);
});

test("determinism check samples poster + 25% + 75% frames (#90)", () => {
  assert.deepEqual(determinismSampleFrames(0, 119), [0, 30, 89]);
  assert.deepEqual(determinismSampleFrames(30, 89), [30, 45, 74]);
  assert.deepEqual(determinismSampleFrames(0, 0), [0]);
  assert.deepEqual(determinismSampleFrames(0, 3), [0, 1, 2]);
});

test("drawVideo awaits seeked before drawing; timeout fallback draws held frame (#90)", async () => {
  const drawn = [];
  const ctx = { drawImage: (...a) => drawn.push(a) };
  // Fake decoder: seek lands asynchronously, like a real <video>.
  const listeners = {};
  const video = {
    currentTime: 0,
    readyState: 4,
    addEventListener: (ev, fn) => { listeners[ev] = fn; },
    removeEventListener: (ev) => { delete listeners[ev]; },
  };
  Object.defineProperty(video, "currentTime", {
    get() { return this._t || 0; },
    set(v) { this._t = v; setTimeout(() => listeners.seeked && listeners.seeked(), 5); },
  });
  const res = await drawVideoFrame(ctx, video, 1.25, 0, 0, 320, 180);
  assert.deepEqual(res, { seeked: true, timedOut: false });
  assert.equal(drawn.length, 1);
  assert.deepEqual(drawn[0].slice(1), [0, 0, 320, 180]);

  // Already at the frame: no seek, draws immediately.
  const res2 = await drawVideoFrame(ctx, video, 1.25, 0, 0);
  assert.deepEqual(res2, { seeked: true, timedOut: false });

  // Wedged decoder (seeked never fires): fallback still draws, and
  // reports the timeout instead of hanging. Shrink the wait by
  // stubbing the real-timer hook the harness provides.
  const orig = globalThis.__facetRealSetTimeout;
  globalThis.__facetRealSetTimeout = (fn) => setTimeout(fn, 10);
  try {
    const wedged = { currentTime: 0, readyState: 4, addEventListener() {}, removeEventListener() {} };
    const res3 = await drawVideoFrame(ctx, wedged, 2, 0, 0);
    assert.deepEqual(res3, { seeked: false, timedOut: true });
  } finally {
    if (orig === undefined) delete globalThis.__facetRealSetTimeout;
    else globalThis.__facetRealSetTimeout = orig;
  }
  assert.equal(drawn.length, 3);
});

test("formatProgressLine emits the facet-progress stderr protocol", () => {
  const line = formatProgressLine({ stage: "render", done: 40, total: 120 });
  assert.equal(line, 'facet-progress {"stage":"render","done":40,"total":120}');
  assert.deepEqual(JSON.parse(line.slice("facet-progress ".length)), {
    stage: "render", done: 40, total: 120,
  });
});

test("WebGL backend classification forbids silent hardware/unknown (facet#119)", () => {
  assert.equal(classifyWebGLBackend("ANGLE (Google, Vulkan 1.3.0 (SwiftShader Device))", "Google Inc."), "software");
  assert.equal(classifyWebGLBackend("llvmpipe (LLVM 17)", "Mesa"), "software");
  assert.equal(classifyWebGLBackend("ANGLE (Microsoft, Microsoft Basic Render Driver Direct3D11)", "Google Inc."), "software");
  assert.equal(classifyWebGLBackend("NVIDIA GeForce RTX 4070", "NVIDIA"), "hardware");
  assert.equal(classifyWebGLBackend("Apple M3", "Apple"), "hardware");
  assert.equal(classifyWebGLBackend("", ""), "unknown");
  assert.ok(chromiumCpuArgs().includes("--use-angle=swiftshader"));
});

test("chromiumLaunchArgs splices SwiftShader CPU flags replacing --disable-gpu (facet#119)", () => {
  const cpu = chromiumLaunchArgs(true, "/tmp/facet-profile");
  for (const flag of chromiumCpuArgs()) assert.ok(cpu.includes(flag), `CPU launch missing ${flag}`);
  assert.ok(!cpu.includes("--disable-gpu"), "CPU launch must not keep --disable-gpu");
  assert.ok(cpu.includes("--user-data-dir=/tmp/facet-profile"));
  const plain = chromiumLaunchArgs(false, "/tmp/facet-profile");
  assert.ok(plain.includes("--disable-gpu"));
  assert.ok(!plain.includes("--use-angle=swiftshader"));
});

test("chromiumChildEnv isolates HOME/XDG/Windows profile in temp profile, strips proxies (facet#119)", () => {
  const env = chromiumChildEnv("/tmp/facet-profile", {
    HOME: "/home/user", XDG_CACHE_HOME: "/home/user/.cache",
    USERPROFILE: "C:\\Users\\user", APPDATA: "C:\\Users\\user\\AppData\\Roaming",
    LOCALAPPDATA: "C:\\Users\\user\\AppData\\Local",
    HTTP_PROXY: "http://proxy:1", https_proxy: "http://proxy:2", PATH: "/usr/bin",
  });
  assert.equal(env.HOME, "/tmp/facet-profile");
  assert.equal(env.XDG_CACHE_HOME, path.join("/tmp/facet-profile", ".cache"));
  assert.equal(env.XDG_CONFIG_HOME, path.join("/tmp/facet-profile", ".config"));
  assert.equal(env.XDG_DATA_HOME, path.join("/tmp/facet-profile", ".local", "share"));
  assert.equal(env.XDG_STATE_HOME, path.join("/tmp/facet-profile", ".local", "state"));
  assert.equal(env.USERPROFILE, "/tmp/facet-profile");
  assert.equal(env.APPDATA, path.join("/tmp/facet-profile", "AppData", "Roaming"));
  assert.equal(env.LOCALAPPDATA, path.join("/tmp/facet-profile", "AppData", "Local"));
  assert.equal(env.HTTP_PROXY, undefined);
  assert.equal(env.https_proxy, undefined);
  assert.equal(env.PATH, "/usr/bin");
});

test("chromiumTempProfile separates profile root from user-data-dir, pre-creates AppData (facet#119)", () => {
  const { profileRoot, userDataDir } = chromiumTempProfile();
  try {
    assert.notEqual(userDataDir, profileRoot);
    assert.equal(path.dirname(userDataDir), profileRoot);
    assert.ok(fs.statSync(userDataDir).isDirectory());
    assert.ok(fs.statSync(path.join(profileRoot, "AppData", "Roaming")).isDirectory());
    assert.ok(fs.statSync(path.join(profileRoot, "AppData", "Local")).isDirectory());
    const env = chromiumChildEnv(profileRoot, {});
    assert.equal(env.HOME, profileRoot);
    assert.equal(env.USERPROFILE, profileRoot);
    assert.notEqual(env.APPDATA, userDataDir);
    assert.ok(chromiumLaunchArgs(true, userDataDir).includes(`--user-data-dir=${userDataDir}`));
  } finally {
    fs.rmSync(profileRoot, { recursive: true, force: true });
  }
});

test("browser startup failure explains how to select the managed browser", () => {
  const runner = fileURLToPath(new URL("./canvas-runner.mjs", import.meta.url));
  // An existing executable that cannot start Chromium's capture endpoint.
  assert.throws(
    () => execFileSync(process.execPath, [runner, "--probe-only", "--browser", process.execPath], {
      encoding: "utf8",
      env: { ...process.env, CHROME_PATH: process.execPath },
      stdio: ["ignore", "pipe", "pipe"],
      timeout: 5_000,
    }),
    (error) => {
      assert.match(error.stderr, /Chromium could not start headless capture/);
      assert.match(error.stderr, /`facet install browser --force`, clear CHROME_PATH/);
      return true;
    },
  );
});

test("withStageTimeout fails fast naming the stage (facet#119)", async () => {
  await assert.rejects(
    withStageTimeout(new Promise(() => {}), "render frame 0 Page.captureScreenshot", 20),
    /Timed out after 20ms waiting for render frame 0 Page\.captureScreenshot/
  );
  assert.equal(await withStageTimeout(Promise.resolve(42), "render Page.loadEventFired", 1000), 42);
});

test("scratch preflight estimates streaming output and fails actionably (facet#119)", () => {
  const small = estimateScratchBytes({ width: 90, height: 160, fps: 12, duration: 4 });
  const long = estimateScratchBytes({ width: 1920, height: 1080, fps: 30, duration: 3600 });
  assert.ok(long > small * 100);
  const ok = preflightScratch({ dir: os.tmpdir(), width: 90, height: 160, fps: 12, duration: 4 });
  assert.equal(ok.streaming, true);
  assert.ok(ok.free_scratch_bytes === null || ok.free_scratch_bytes > 0);
});
