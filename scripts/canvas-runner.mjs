#!/usr/bin/env node
/**
 * Zero-dependency stopped-clock Chromium CDP runner for Facet's `canvas-frame`
 * deterministic composition runtime.
 *
 * Recipe contract:
 *   export const meta = { width, height, fps, duration, seed? };
 *   export async function init(ctx, opts) { ... }        // optional
 *   export function renderFrame(ctx, frameOpts) { ... }  // required
 *
 * Standard long-form props (facet#100): duration (alias durationSeconds)
 * stretches the animation — progress is t/duration, never a loop —
 * title/subtitle carry content text, beats are content lines sequenced
 * across the duration, and footer is an opt-in label. They arrive in
 * opts.props / frameOpts.props alongside recipe-specific props.
 *
 * Poster rule (facet#89): frame 0 is the poster — settled, never a
 * fade-from-blank. Use frameOpts.posterFade(t, seconds) for entrances
 * (1 at t=0) and keep title baselines at or below
 * frameOpts.titleBaselineY(height) = 0.14h, clear of the top overlay
 * band. Validate reports a poster_check and warns on a blank frame 0.
 *
 * Stock video (facet#90): use frameOpts.drawVideo(ctx, video, t, ...)
 * — it seeks and awaits the `seeked` event (timeout fallback) before
 * drawing, so stock renders are frame-deterministic. Setting
 * currentTime and drawing immediately captures whatever frame the
 * decoder happened to hold. Validate's determinism check samples
 * frame 0 plus the 25% and 75% frames.
 *
 * Works offline on Node 18+ using only Node built-in modules, Chromium CDP, and
 * FFmpeg. Never allows external network requests or Math.random().
 */

import crypto from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { spawn, spawnSync } from "node:child_process";
import { fileURLToPath, pathToFileURL } from "node:url";

// Progress lines go to stderr as `facet-progress {json}` so stdout stays
// the single result JSON. The Go caller streams stderr and turns these
// into progress milestones (facet#97: renders were silent for minutes).
export function formatProgressLine({ stage, done, total }) {
  return "facet-progress " + JSON.stringify({ stage, done, total });
}

// Every CDP call / page-load wait is bounded and names its stage: a wedged
// Chromium (seen on Windows in facet#119) must fail fast with the stage in
// the error, not hang until the Go caller's 1800s default timeout.
export const CDP_CALL_TIMEOUT_MS = 60000;

export function withStageTimeout(promise, stage, timeoutMs = CDP_CALL_TIMEOUT_MS) {
  let timer;
  const timeout = new Promise((_, reject) => {
    timer = setTimeout(
      () => reject(new Error(`Timed out after ${timeoutMs}ms waiting for ${stage}; failing fast instead of hanging`)),
      timeoutMs
    );
  });
  return Promise.race([promise, timeout]).finally(() => clearTimeout(timer));
}

// ---------------------------------------------------------------------------
// Manifest validation, seeded RNG, and slice bounds (exported for unit tests)
// ---------------------------------------------------------------------------

export function validateManifest(meta) {
  if (!meta || typeof meta !== "object" || Array.isArray(meta)) {
    throw new Error("canvas-frame manifest must be an object");
  }
  const { width, height, fps, duration } = meta;
  if (!Number.isInteger(width) || width <= 0 || width > 7680) {
    throw new Error(`manifest width must be an integer in 1..7680, got ${width}`);
  }
  if (!Number.isInteger(height) || height <= 0 || height > 4320) {
    throw new Error(`manifest height must be an integer in 1..4320, got ${height}`);
  }
  if (typeof fps !== "number" || !Number.isFinite(fps) || fps <= 0 || fps > 240) {
    throw new Error(`manifest fps must be a finite number in (0, 240], got ${fps}`);
  }
  if (typeof duration !== "number" || !Number.isFinite(duration) || duration <= 0 || duration > 3600) {
    throw new Error(`manifest duration must be a finite number in (0, 3600], got ${duration}`);
  }
  const totalFrames = Math.max(1, Math.round(duration * fps));
  return {
    id: typeof meta.id === "string" ? meta.id : "",
    name: typeof meta.name === "string" ? meta.name : "",
    width,
    height,
    fps,
    duration,
    seed: meta.seed !== undefined ? meta.seed : 0,
    totalFrames,
  };
}

export function hashSeed(seed, frame = 0) {
  const str = String(seed ?? 0) + ":" + String(frame);
  let h = 2166136261 >>> 0;
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i);
    h = Math.imul(h, 16777619) >>> 0;
  }
  return h >>> 0;
}

export function resolveEntryPath(recipeDir, entryRel = "recipe.mjs") {
  const rootAbs = path.resolve(recipeDir);
  if (typeof entryRel !== "string" || entryRel.trim() === "") {
    throw new Error("recipe entry path must be a non-empty relative path");
  }
  const entryAbs = path.resolve(rootAbs, entryRel);
  if (entryAbs === rootAbs || !entryAbs.startsWith(rootAbs + path.sep)) {
    throw new Error(`recipe entry escapes recipe_dir: ${entryRel}`);
  }
  const relPosix = path.relative(rootAbs, entryAbs).split(path.sep).join("/");
  return { rootAbs, entryAbs, relPosix };
}

/**
 * Mulberry32 deterministic PRNG returning floats in [0, 1).
 */
export function createSeededRng(seed) {
  let state = (typeof seed === "number" && Number.isFinite(seed))
    ? (seed >>> 0)
    : hashSeed(seed, 0);
  return function rng() {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

export function resolveSliceBounds(totalFrames, fromFrame, toFrame) {
  if (!Number.isInteger(totalFrames) || totalFrames <= 0) {
    throw new Error(`totalFrames must be a positive integer, got ${totalFrames}`);
  }
  const start = fromFrame === undefined || fromFrame === null ? 0 : fromFrame;
  const end = toFrame === undefined || toFrame === null ? totalFrames - 1 : toFrame;
  if (!Number.isInteger(start) || start < 0 || start >= totalFrames) {
    throw new Error(`from_frame ${start} out of bounds [0, ${totalFrames - 1}]`);
  }
  if (!Number.isInteger(end) || end < 0 || end >= totalFrames) {
    throw new Error(`to_frame ${end} out of bounds [0, ${totalFrames - 1}]`);
  }
  if (start > end) {
    throw new Error(`from_frame (${start}) cannot exceed to_frame (${end})`);
  }
  return { fromFrame: start, toFrame: end, count: end - start + 1 };
}

/**
 * Entrance fade that honours the poster rule: fully settled at t=0
 * (frame 0 is never blank), then the same ramp a plain fadeIn would
 * give. Recipes that faded in from alpha 0 produced a blank poster
 * frame (facet#89, C3-8).
 */
export function posterFade(t, fadeSeconds = 0.8) {
  if (!(t > 0)) return 1;
  if (!(fadeSeconds > 0)) return 1;
  return Math.min(1, t / fadeSeconds);
}

/**
 * Smallest title baseline (px from the top) that clears the top
 * overlay band: 0.14 of the frame height (facet#89, C3-7).
 */
export function titleBaselineY(height) {
  return Math.ceil(height * 0.14);
}

/**
 * A poster frame is blank when one colour covers (nearly) all of it —
 * the dead-air gate's reading of a fade-from-blank frame 0.
 */
export function isBlankPoster(stats) {
  return Boolean(stats) && stats.uniformFraction >= 0.99;
}

/**
 * Frames the determinism check samples: the slice start (poster) plus
 * 25% and 75% through the slice, so a stock-video seek that lands on
 * the wrong frame mid-clip is caught, not just frame 0 (facet#90).
 */
export function determinismSampleFrames(fromFrame, toFrame) {
  const span = toFrame - fromFrame;
  return Array.from(new Set([
    fromFrame,
    fromFrame + Math.round(span * 0.25),
    fromFrame + Math.round(span * 0.75),
  ]));
}

/**
 * Seek a <video> to `time` and draw it only once the decoder reports
 * the seek landed (`seeked`), with a timeout fallback so a wedged
 * decoder degrades to drawing the held frame instead of hanging the
 * render. The stopped-clock preload freezes window.setTimeout, so the
 * fallback timer must be the real one stashed before freezing —
 * a recipe-side setTimeout fallback would never fire (facet#90).
 * Extra args pass through to ctx.drawImage after the video.
 * Resolves { seeked, timedOut }.
 */
export async function drawVideoFrame(ctx, video, time, ...drawArgs) {
  const realSetTimeout = globalThis.__facetRealSetTimeout || setTimeout;
  const realClearTimeout = globalThis.__facetRealClearTimeout || clearTimeout;
  let seeked = false;
  let timedOut = false;
  const needsSeek =
    typeof video.currentTime !== "number" ||
    Math.abs(video.currentTime - time) > 1e-4 ||
    (typeof video.readyState === "number" && video.readyState < 2);
  if (needsSeek) {
    await new Promise((resolve) => {
      let settled = false;
      const finish = (ok) => {
        if (settled) return;
        settled = true;
        seeked = ok;
        timedOut = !ok;
        realClearTimeout(timer);
        if (typeof video.removeEventListener === "function") {
          video.removeEventListener("seeked", onSeeked);
        }
        resolve();
      };
      const onSeeked = () => finish(true);
      const timer = realSetTimeout(() => finish(false), 2000);
      if (typeof video.addEventListener === "function") {
        video.addEventListener("seeked", onSeeked);
      }
      try {
        video.currentTime = time;
      } catch {
        finish(false);
      }
    });
  } else {
    seeked = true;
  }
  ctx.drawImage(video, ...drawArgs);
  return { seeked, timedOut };
}

// ---------------------------------------------------------------------------
// Minimal RFC 6455 WebSocket client over node:net (Node 18+ zero-dependency)
// ---------------------------------------------------------------------------

class RawCDPClient {
  constructor(wsUrl) {
    this.wsUrl = new URL(wsUrl);
    this.socket = null;
    this.buffer = Buffer.alloc(0);
    this.nextId = 1;
    this.pending = new Map();
    this.listeners = new Map();
    this.closed = false;
    this.stage = "CDP";
  }

  connect() {
    const attempt = new Promise((resolve, reject) => {
      const key = crypto.randomBytes(16).toString("base64");
      const port = Number(this.wsUrl.port) || 80;
      const host = this.wsUrl.hostname;
      const reqPath = this.wsUrl.pathname + this.wsUrl.search;

      const sock = net.createConnection({ host, port }, () => {
        const headers = [
          `GET ${reqPath} HTTP/1.1`,
          `Host: ${host}:${port}`,
          "Upgrade: websocket",
          "Connection: Upgrade",
          `Sec-WebSocket-Key: ${key}`,
          "Sec-WebSocket-Version: 13",
          "\r\n",
        ].join("\r\n");
        sock.write(headers);
      });

      this.socket = sock;
      let upgraded = false;
      let headerBuf = Buffer.alloc(0);

      const onError = (err) => {
        if (!upgraded) reject(err);
        else this._rejectAll(err);
      };
      sock.on("error", onError);
      sock.on("close", () => {
        this.closed = true;
        this._rejectAll(new Error("CDP WebSocket closed"));
      });

      sock.on("data", (chunk) => {
        if (!upgraded) {
          headerBuf = Buffer.concat([headerBuf, chunk]);
          const idx = headerBuf.indexOf("\r\n\r\n");
          if (idx === -1) return;
          const head = headerBuf.subarray(0, idx).toString("utf8");
          if (!head.startsWith("HTTP/1.1 101")) {
            reject(new Error(`CDP WebSocket upgrade failed: ${head.split("\r\n")[0]}`));
            sock.destroy();
            return;
          }
          upgraded = true;
          const rest = headerBuf.subarray(idx + 4);
          if (rest.length > 0) this._onData(rest);
          resolve();
          return;
        }
        this._onData(chunk);
      });
    });
    return withStageTimeout(attempt, `${this.stage} CDP WebSocket connect`, 20000).catch((err) => {
      try { this.socket?.destroy(); } catch { /* ignore */ }
      throw err;
    });
  }

  _rejectAll(err) {
    for (const { reject } of this.pending.values()) reject(err);
    this.pending.clear();
  }

  _onData(chunk) {
    this.buffer = Buffer.concat([this.buffer, chunk]);
    while (this.buffer.length >= 2) {
      const b0 = this.buffer[0];
      const b1 = this.buffer[1];
      const opcode = b0 & 0x0f;
      const masked = (b1 & 0x80) !== 0;
      let payloadLen = b1 & 0x7f;
      let offset = 2;

      if (payloadLen === 126) {
        if (this.buffer.length < 4) return;
        payloadLen = this.buffer.readUInt16BE(2);
        offset = 4;
      } else if (payloadLen === 127) {
        if (this.buffer.length < 10) return;
        const hi = this.buffer.readUInt32BE(2);
        const lo = this.buffer.readUInt32BE(6);
        payloadLen = hi * 4294967296 + lo;
        offset = 10;
      }

      const maskLen = masked ? 4 : 0;
      if (this.buffer.length < offset + maskLen + payloadLen) return;

      let payload = this.buffer.subarray(offset + maskLen, offset + maskLen + payloadLen);
      if (masked) {
        const mask = this.buffer.subarray(offset, offset + 4);
        const unmasked = Buffer.alloc(payloadLen);
        for (let i = 0; i < payloadLen; i++) unmasked[i] = payload[i] ^ mask[i & 3];
        payload = unmasked;
      }
      this.buffer = this.buffer.subarray(offset + maskLen + payloadLen);

      if (opcode === 0x08) {
        this.close();
        return;
      }
      if (opcode === 0x09) {
        this._sendFrame(0x0a, payload);
        continue;
      }
      if (opcode === 0x01 || opcode === 0x00) {
        if (opcode === 0x01) {
          this._fragment = payload;
        } else if (this._fragment) {
          this._fragment = Buffer.concat([this._fragment, payload]);
        }
        const fin = (b0 & 0x80) !== 0;
        if (fin && this._fragment) {
          const text = this._fragment.toString("utf8");
          this._fragment = null;
          this._handleMessage(text);
        }
      }
    }
  }

  _handleMessage(text) {
    let msg;
    try {
      msg = JSON.parse(text);
    } catch {
      return;
    }
    if (msg.id && this.pending.has(msg.id)) {
      const { resolve, reject } = this.pending.get(msg.id);
      this.pending.delete(msg.id);
      if (msg.error) {
        reject(new Error(`CDP ${msg.error.code}: ${msg.error.message}`));
      } else {
        resolve(msg.result);
      }
      return;
    }
    if (msg.method) {
      const handlers = this.listeners.get(msg.method);
      if (handlers) {
        for (const fn of handlers) {
          try { fn(msg.params || {}); } catch { /* ignore listener errors */ }
        }
      }
    }
  }

  _sendFrame(opcode, payloadBuf) {
    if (this.closed || !this.socket) return;
    const len = payloadBuf.length;
    let header;
    if (len < 126) {
      header = Buffer.alloc(2);
      header[0] = 0x80 | opcode;
      header[1] = 0x80 | len;
    } else if (len < 65536) {
      header = Buffer.alloc(4);
      header[0] = 0x80 | opcode;
      header[1] = 0x80 | 126;
      header.writeUInt16BE(len, 2);
    } else {
      header = Buffer.alloc(10);
      header[0] = 0x80 | opcode;
      header[1] = 0x80 | 127;
      header.writeUInt32BE(Math.floor(len / 4294967296), 2);
      header.writeUInt32BE(len >>> 0, 6);
    }
    const mask = crypto.randomBytes(4);
    const masked = Buffer.alloc(len);
    for (let i = 0; i < len; i++) masked[i] = payloadBuf[i] ^ mask[i & 3];
    this.socket.write(Buffer.concat([header, mask, masked]));
  }

  send(method, params = {}, stage = "") {
    return new Promise((resolve, reject) => {
      if (this.closed) {
        reject(new Error(`CDP client closed before ${method}`));
        return;
      }
      const id = this.nextId++;
      const label = stage || `${this.stage} ${method}`;
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error(`Timed out after ${CDP_CALL_TIMEOUT_MS}ms waiting for ${label}; failing fast instead of hanging`));
      }, CDP_CALL_TIMEOUT_MS);
      // Unref: a pending send abandoned at close must not keep the
      // runner process alive for the full timeout after its result.
      timer.unref?.();
      this.pending.set(id, {
        resolve: (v) => { clearTimeout(timer); resolve(v); },
        reject: (e) => { clearTimeout(timer); reject(e); },
      });
      this._sendFrame(0x01, Buffer.from(JSON.stringify({ id, method, params }), "utf8"));
    });
  }

  on(method, fn) {
    if (!this.listeners.has(method)) this.listeners.set(method, []);
    this.listeners.get(method).push(fn);
  }

  close() {
    if (this.closed) return;
    this.closed = true;
    this._rejectAll(new Error("CDP client closed"));
    try { this.socket?.end(); } catch { /* ignore */ }
    try { this.socket?.destroy(); } catch { /* ignore */ }
  }
}

// ---------------------------------------------------------------------------
// Static loopback HTTP server (127.0.0.1:0, zero external network)
// ---------------------------------------------------------------------------

const MIME = {
  ".html": "text/html; charset=utf-8",
  ".js": "application/javascript; charset=utf-8",
  ".mjs": "application/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".jpeg": "image/jpeg",
  ".webp": "image/webp",
  ".woff2": "font/woff2",
  ".woff": "font/woff",
  ".ttf": "font/ttf",
  ".mp4": "video/mp4",
  ".m4v": "video/mp4",
  ".webm": "video/webm",
  ".mov": "video/quicktime",
};

function buildHarnessHTML(entryRelUrl) {
  return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<style>
  html, body { margin: 0; padding: 0; overflow: hidden; background: transparent; }
  canvas { display: block; }
</style>
</head>
<body>
<canvas id="facet-canvas"></canvas>
<script type="module">
  import * as recipe from ${JSON.stringify(entryRelUrl)};

  function mulberry32(seed) {
    let a = seed >>> 0;
    return function() {
      a = (a + 0x6d2b79f5) >>> 0;
      let t = Math.imul(a ^ (a >>> 15), 1 | a);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  function hashSeed32(seed, frame) {
    const str = String(seed ?? 0) + ":" + String(frame);
    let h = 2166136261 >>> 0;
    for (let i = 0; i < str.length; i++) {
      h ^= str.charCodeAt(i);
      h = Math.imul(h, 16777619) >>> 0;
    }
    return h >>> 0;
  }

  window.__facetState = {
    initialized: false,
    meta: null,
    ctx: null,
    canvas: null,
    props: {},
    cues: [],
    seed: 0,
    totalFrames: 1,
  };

  window.__facetBootstrap = async function(config) {
    if (!recipe || typeof recipe.renderFrame !== "function") {
      throw new Error("recipe must export renderFrame(ctx, frameOpts)");
    }
    if (!recipe.meta || typeof recipe.meta !== "object") {
      throw new Error("recipe must export meta object");
    }
    const meta = recipe.meta;
    const width = Number(config.width || meta.width);
    const height = Number(config.height || meta.height);
    const fps = Number(config.fps || meta.fps);
    const propDuration = Number((config.props || {}).duration || (config.props || {}).durationSeconds || 0);
    const duration = Number(config.duration || propDuration || meta.duration);
    const totalFrames = Math.max(1, Math.round(duration * fps));
    const seed = config.seed !== undefined && config.seed !== null ? config.seed : (meta.seed ?? 0);

    const canvas = document.getElementById("facet-canvas");
    canvas.width = width;
    canvas.height = height;
    canvas.style.width = width + "px";
    canvas.style.height = height + "px";
    const ctx = canvas.getContext("2d");

    window.__facetState = {
      initialized: true,
      meta: { ...meta, width, height, fps, duration },
      ctx,
      canvas,
      props: config.props || {},
      cues: config.cues || [],
      seed,
      totalFrames,
    };

    window.__facetSetClockMs(0);
    if (typeof recipe.init === "function") {
      const initRng = mulberry32(hashSeed32(seed, -1));
      await recipe.init(ctx, {
        width,
        height,
        fps,
        duration,
        totalFrames,
        props: window.__facetState.props,
        cues: window.__facetState.cues,
        seed,
        rng: initRng,
        canvas,
        document,
        posterFade,
        titleBaselineY,
        drawVideo,
      });
    }
    return window.__facetState.meta;
  };

  window.__facetRenderFrame = async function(frame) {
    const st = window.__facetState;
    const t = frame / st.meta.fps;
    window.__facetSetClockMs(t * 1000);
    const rng = mulberry32(hashSeed32(st.seed, frame));
    await recipe.renderFrame(st.ctx, {
      frame,
      t,
      duration: st.meta.duration,
      fps: st.meta.fps,
      width: st.meta.width,
      height: st.meta.height,
      props: st.props,
      cues: st.cues,
      rng,
      canvas: st.canvas,
      posterFade,
      titleBaselineY,
      drawVideo,
    });
    // Violations ride back with the frame: a separate evaluate per frame
    // was a third CDP round-trip for every frame rendered (facet#97).
    return { frame, t, violations: window.__facetViolations || [] };
  };

  ${posterFade.toString()}
  ${titleBaselineY.toString()}
  ${drawVideoFrame.toString()}
  const drawVideo = drawVideoFrame;

  // Sampled pixel stats for the poster check: how much of the frame is
  // its single most common colour. Strided so validate stays cheap.
  window.__facetFrameStats = function() {
    try {
      const st = window.__facetState;
      const { width, height } = st.meta;
      const data = st.ctx.getImageData(0, 0, width, height).data;
      const counts = new Map();
      let total = 0;
      const stride = Math.max(1, Math.floor(Math.min(width, height) / 90));
      for (let y = 0; y < height; y += stride) {
        for (let x = 0; x < width; x += stride) {
          const i = (y * width + x) * 4;
          const key = ((data[i] >> 4) << 8) | ((data[i + 1] >> 4) << 4) | (data[i + 2] >> 4);
          counts.set(key, (counts.get(key) || 0) + 1);
          total++;
        }
      }
      let top = 0;
      for (const n of counts.values()) if (n > top) top = n;
      return { uniformFraction: total ? top / total : 1, distinctColors: counts.size, samples: total };
    } catch {
      return null;
    }
  };

  window.__facetReady = true;
</script>
</body>
</html>`;
}

function buildStoppedClockPreload() {
  return `(() => {
    let frozenMs = 0;
    window.__facetSetClockMs = (ms) => { frozenMs = Number(ms) || 0; };
    window.__facetViolations = [];

    const OrigDate = Date;
    function FrozenDate(...args) {
      if (!(this instanceof FrozenDate)) {
        return new OrigDate(frozenMs).toString();
      }
      if (args.length === 0) return new OrigDate(frozenMs);
      return new OrigDate(...args);
    }
    FrozenDate.prototype = OrigDate.prototype;
    FrozenDate.now = () => frozenMs;
    FrozenDate.parse = OrigDate.parse;
    FrozenDate.UTC = OrigDate.UTC;
    window.Date = FrozenDate;

    if (window.performance) {
      try {
        Object.defineProperty(window.performance, "now", {
          configurable: true,
          value: () => frozenMs,
        });
      } catch {}
    }

    // Stash the real timers first: drawVideo's seeked timeout fallback
    // needs a timer that actually fires (facet#90).
    window.__facetRealSetTimeout = window.setTimeout.bind(window);
    window.__facetRealClearTimeout = window.clearTimeout.bind(window);

    // Freeze wall-clock timers so animations only advance when stepped.
    window.requestAnimationFrame = () => 0;
    window.cancelAnimationFrame = () => {};
    window.setInterval = () => 0;
    window.clearInterval = () => {};
    window.setTimeout = () => 0;
    window.clearTimeout = () => {};

    // Forbid Math.random() so recipes must use injected seeded rng().
    Math.random = function() {
      const msg = "Math.random() is forbidden in canvas-frame recipes; use the injected seeded rng() instead";
      window.__facetViolations.push(msg);
      throw new Error(msg);
    };
  })();`;
}

function startRecipeServer(recipeDir, entryRelPath) {
  const { rootAbs, relPosix } = resolveEntryPath(recipeDir, entryRelPath);
  const entryUrl = "/" + relPosix;
  const harnessHTML = buildHarnessHTML(entryUrl);

  return new Promise((resolve, reject) => {
    const server = http.createServer((req, res) => {
      const reqUrl = new URL(req.url || "/", "http://127.0.0.1");
      if (reqUrl.pathname === "/__facet_host__.html") {
        res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
        res.end(harnessHTML);
        return;
      }
      const rel = decodeURIComponent(reqUrl.pathname).replace(/^\/+/, "");
      const target = path.resolve(rootAbs, rel);
      if (target !== rootAbs && !target.startsWith(rootAbs + path.sep)) {
        res.writeHead(403);
        res.end("Forbidden");
        return;
      }
      fs.readFile(target, (err, data) => {
        if (err) {
          res.writeHead(404);
          res.end("Not found");
          return;
        }
        const ext = path.extname(target).toLowerCase();
        res.writeHead(200, { "Content-Type": MIME[ext] || "application/octet-stream" });
        res.end(data);
      });
    });

    server.on("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({ server, port: addr.port, origin: `http://127.0.0.1:${addr.port}` });
    });
  });
}

// ---------------------------------------------------------------------------
// Software renderer probe (facet#119): explicit CPU mode, no silent hardware
// ---------------------------------------------------------------------------

export function chromiumCpuArgs() {
  // --disable-gpu-compositing stays: dropping it turned ubuntu Checks
  // red at 4f1755d (capture needs it headless), so it was not the
  // Windows wedge. That wedge is bounded by the stage timeouts and
  // the Windows process-tree kill in launchChromium cleanup.
  return ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--disable-gpu-compositing"];
}

// Full Chromium launch arguments. In CPU mode the SwiftShader flags are
// spliced in replacing --disable-gpu (which can drop WebGL or pick an
// implicit backend); every launch (probe and capture passes) uses this.
export function chromiumLaunchArgs(cpuMode = false, userDataDir = "") {
  return [
    "--headless=new",
    ...(cpuMode ? chromiumCpuArgs() : ["--disable-gpu"]),
    "--no-sandbox",
    "--disable-dev-shm-usage",
    "--disable-background-networking",
    "--disable-component-update",
    "--disable-default-apps",
    "--disable-sync",
    "--metrics-recording-only",
    "--mute-audio",
    "--no-first-run",
    "--no-proxy-server",
    "--remote-debugging-address=127.0.0.1",
    "--remote-debugging-port=0",
    `--user-data-dir=${userDataDir}`,
    "about:blank",
  ];
}

export function classifyWebGLBackend(renderer = "", vendor = "") {
  const text = `${vendor} ${renderer}`.toLowerCase();
  if (/swiftshader|llvmpipe|softpipe|software|basic render|warp|microsoft basic/.test(text)) return "software";
  if (/nvidia|amd|radeon|intel|apple|adreno|mali|powervr|geforce|quadro|arc|iris|uhd|hd graphics/.test(text)) return "hardware";
  return "unknown";
}

export function estimateScratchBytes({ width = 0, height = 0, fps = 0, duration = 0, frames = 0 } = {}) {
  const count = frames > 0 ? frames : Math.max(1, Math.round(duration * fps));
  // Frames stream through a pipe to ffmpeg; scratch is the encoded output
  // estimate (~0.12 bytes/pixel/frame at veryfast CRF defaults) plus one
  // raw frame buffer and fixed headroom, not every raw frame on disk.
  return Math.ceil(count * width * height * 0.12 + width * height * 4 + 64 * 1024 * 1024);
}

export function freeScratchBytes(dir) {
  try {
    const st = fs.statfsSync(dir || os.tmpdir());
    return Number(st.bavail) * Number(st.bsize);
  } catch { return null; }
}

export function preflightScratch({ dir, width, height, fps, duration, frames } = {}) {
  const required = estimateScratchBytes({ width, height, fps, duration, frames });
  const free = freeScratchBytes(dir);
  const report = { scratch_dir: dir || os.tmpdir(), free_scratch_bytes: free, required_scratch_bytes: required, streaming: true };
  if (free !== null && free < required) {
    throw new Error(`insufficient scratch space in ${report.scratch_dir}: ${free} bytes free, need ~${required} bytes for this render (frames already stream to ffmpeg; free space, shorten the render, or choose an output on a larger volume)`);
  }
  return report;
}

const WEBGL_PROBE_EXPRESSION = `(() => {
  const canvas = document.createElement('canvas'); canvas.width = 64; canvas.height = 64;
  const gl = canvas.getContext('webgl2', { failIfMajorPerformanceCaveat: false, preserveDrawingBuffer: true });
  if (!gl) return { ok: false, error: 'WebGL2 context unavailable' };
  const ext = gl.getExtension('WEBGL_debug_renderer_info');
  const vendor = ext ? gl.getParameter(ext.UNMASKED_VENDOR_WEBGL) : gl.getParameter(gl.VENDOR);
  const renderer = ext ? gl.getParameter(ext.UNMASKED_RENDERER_WEBGL) : gl.getParameter(gl.RENDERER);
  const vs = gl.createShader(gl.VERTEX_SHADER);
  gl.shaderSource(vs, '#version 300 es\\nlayout(location=0) in vec2 p; layout(location=1) in float bone; uniform mat3 bones[2]; out float v; void main(){ vec3 q = bones[int(bone)] * vec3(p,1.0); v = bone; gl_Position = vec4(q.xy,0.0,1.0); }');
  gl.compileShader(vs);
  const fs2 = gl.createShader(gl.FRAGMENT_SHADER);
  gl.shaderSource(fs2, '#version 300 es\\nprecision mediump float; in float v; out vec4 c; void main(){ c = v < 0.5 ? vec4(0.1,0.8,0.2,1.0) : vec4(0.9,0.2,0.1,1.0); }');
  gl.compileShader(fs2);
  const prog = gl.createProgram(); gl.attachShader(prog, vs); gl.attachShader(prog, fs2); gl.linkProgram(prog);
  if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) return { ok: false, error: 'WebGL2 program link failed: ' + gl.getProgramInfoLog(prog), vendor, renderer };
  gl.useProgram(prog);
  const loc = gl.getUniformLocation(prog, 'bones');
  // 48-frame valley + skinned fixture in one draw: two bone-weighted
  // triangles (valley floor / skinned limb), read back both colours.
  let last = null;
  for (let frame = 0; frame < 48; frame++) {
    const lift = Math.sin(frame / 47 * Math.PI) * 0.2;
    gl.uniformMatrix3fv(loc, false, new Float32Array([1,0,0, 0,1,0, 0,lift,1, 1,0,0, 0,1,0, 0,-lift,1]));
    const buf = gl.createBuffer(); gl.bindBuffer(gl.ARRAY_BUFFER, buf);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1,-1,0, 0,-1,0, -1,1,0, 0,-1,1, 1,-1,1, 1,1,1]), gl.STATIC_DRAW);
    gl.enableVertexAttribArray(0); gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 12, 0);
    gl.enableVertexAttribArray(1); gl.vertexAttribPointer(1, 1, gl.FLOAT, false, 12, 8);
    gl.viewport(0,0,64,64); gl.clearColor(0,0,0,1); gl.clear(gl.COLOR_BUFFER_BIT);
    gl.drawArrays(gl.TRIANGLES, 0, 6);
    const px = new Uint8Array(4); gl.readPixels(8, 32, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, px);
    const px2 = new Uint8Array(4); gl.readPixels(56, 32, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, px2);
    last = { left: Array.from(px), right: Array.from(px2) };
    gl.deleteBuffer(buf);
  }
  const err = gl.getError();
  return { ok: err === gl.NO_ERROR && last.left[1] > 100 && last.right[0] > 100, vendor, renderer,
    version: gl.getParameter(gl.VERSION), shading_language: gl.getParameter(gl.SHADING_LANGUAGE_VERSION),
    frames: 48, readback: last, gl_error: err };
})()`;

export async function probeWebGLRenderer(browserPath, scratchDir) {
  const chrome = launchChromium(browserPath, true);
  let cdp = null;
  try {
    const browserWs = await chrome.wsUrlPromise;
    // Browser version from the browser target.
    let browserVersion = "";
    try {
      const b = new RawCDPClient(browserWs); b.stage = "renderer probe"; await b.connect();
      const v = await b.send("Browser.getVersion", {});
      browserVersion = v.product || v.userAgent || ""; b.close();
    } catch { /* version stays empty, reported as unknown */ }
    const pageWs = await getPageWsUrl(browserWs);
    cdp = new RawCDPClient(pageWs); cdp.stage = "renderer probe"; await cdp.connect();
    await cdp.send("Runtime.enable");
    const probe = await evalChecked(cdp, WEBGL_PROBE_EXPRESSION, "renderer probe WebGL2 eval");
    const backend = classifyWebGLBackend(probe?.renderer || "", probe?.vendor || "");
    const report = {
      mode: "cpu", backend, vendor: probe?.vendor || "", renderer: probe?.renderer || "",
      webgl_version: probe?.version || "", shading_language: probe?.shading_language || "",
      browser_path: browserPath, browser_version: browserVersion,
      frames: probe?.frames || 0, readback: probe?.readback || null,
      free_scratch_bytes: freeScratchBytes(scratchDir), scratch_dir: scratchDir || os.tmpdir(),
      capability: probe?.ok && backend === "software" ? "webgl2-software" : "unsupported",
    };
    if (!probe?.ok) throw new Error(`WebGL2 software renderer unavailable (${probe?.error || "draw/readback failed"}); install Facet's browser component or use a Chromium build with SwiftShader — hardware rendering is never used silently`);
    if (backend !== "software") throw new Error(`WebGL2 backend is ${backend} (${report.renderer || "unknown renderer"}), not verified software; refusing silent hardware/unknown rendering — use a Chromium build where SwiftShader is available`);
    return report;
  } finally { cdp?.close(); chrome.cleanup(); }
}

// ---------------------------------------------------------------------------
// Chromium launcher & CDP session helpers
// ---------------------------------------------------------------------------

// Child env for every Chromium launch: proxies stripped (offline), and
// HOME/XDG_* (POSIX) plus USERPROFILE/APPDATA/LOCALAPPDATA (Windows)
// pointed at a temp profile root so Chrome (crashpad etc.) never writes
// ~/.cache, ~/.config, ~/.local or AppData — doctor is read-only for
// real users too, not just in tests (facet#119). The profile root is
// deliberately distinct from --user-data-dir (a subdir of it): Chrome
// treats the user-data dir as its own profile store, and conflating it
// with the home/AppData root wedges Windows launches.
export function chromiumChildEnv(profileRoot, baseEnv = process.env) {
  const childEnv = { ...baseEnv };
  for (const k of ["HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"]) {
    delete childEnv[k];
  }
  childEnv.HOME = profileRoot;
  childEnv.XDG_CACHE_HOME = path.join(profileRoot, ".cache");
  childEnv.XDG_CONFIG_HOME = path.join(profileRoot, ".config");
  childEnv.XDG_DATA_HOME = path.join(profileRoot, ".local", "share");
  childEnv.XDG_STATE_HOME = path.join(profileRoot, ".local", "state");
  childEnv.USERPROFILE = profileRoot;
  childEnv.APPDATA = path.join(profileRoot, "AppData", "Roaming");
  childEnv.LOCALAPPDATA = path.join(profileRoot, "AppData", "Local");
  return childEnv;
}

// Fresh temp profile root with a distinct --user-data-dir subdir.
// AppData/Roaming + AppData/Local are created before spawn: Windows
// Chrome/crashpad expect them to exist under USERPROFILE and can wedge
// or fall back to the real profile when they don't (facet#119).
export function chromiumTempProfile() {
  const profileRoot = fs.mkdtempSync(path.join(os.tmpdir(), "facet-canvas-profile-"));
  const userDataDir = path.join(profileRoot, "user-data");
  fs.mkdirSync(userDataDir, { recursive: true });
  fs.mkdirSync(path.join(profileRoot, "AppData", "Roaming"), { recursive: true });
  fs.mkdirSync(path.join(profileRoot, "AppData", "Local"), { recursive: true });
  return { profileRoot, userDataDir };
}

function launchChromium(browserPath, cpuMode = false) {
  const { profileRoot, userDataDir } = chromiumTempProfile();
  const args = chromiumLaunchArgs(cpuMode, userDataDir);
  const childEnv = chromiumChildEnv(profileRoot);
  const proc = spawn(browserPath, args, { stdio: ["ignore", "pipe", "pipe"], env: childEnv });
  let stderr = "";

  const wsUrlPromise = new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      reject(new Error(`Timed out waiting for Chromium CDP endpoint. stderr: ${stderr.slice(-800)}`));
    }, 20000);

    const onData = (chunk) => {
      const text = chunk.toString("utf8");
      stderr += text;
      const m = stderr.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) {
        clearTimeout(timer);
        resolve(m[1]);
      }
    };
    proc.stderr.on("data", onData);
    proc.stdout.on("data", onData);
    proc.on("error", (err) => {
      clearTimeout(timer);
      reject(err);
    });
    proc.on("exit", (code) => {
      clearTimeout(timer);
      reject(new Error(`Chromium exited early with code ${code}. stderr: ${stderr.slice(-800)}`));
    });
  });

  const cleanup = () => {
    try {
      // Windows proc.kill() terminates only the browser main process;
      // orphaned GPU/renderer/crashpad children keep the profile and
      // recipe-server connections open and wedge later passes / server
      // close (facet#119). Kill the whole tree there.
      if (process.platform === "win32" && proc.pid && proc.exitCode === null) {
        spawnSync("taskkill", ["/PID", String(proc.pid), "/T", "/F"], { stdio: "ignore", timeout: 10000 });
      } else {
        proc.kill("SIGKILL");
      }
    } catch { try { proc.kill("SIGKILL"); } catch { /* ignore */ } }
    try { proc.stdout?.destroy(); proc.stderr?.destroy(); proc.unref?.(); } catch { /* ignore */ }
    try { fs.rmSync(profileRoot, { recursive: true, force: true }); } catch { /* ignore */ }
  };

  return { proc, wsUrlPromise, cleanup };
}

async function getPageWsUrl(browserWsUrl) {
  const u = new URL(browserWsUrl);
  const listUrl = `http://${u.hostname}:${u.port}/json/list`;
  for (let attempt = 0; attempt < 40; attempt++) {
    try {
      const data = await new Promise((resolve, reject) => {
        const req = http.get(listUrl, (res) => {
          let body = "";
          res.on("data", (c) => (body += c));
          res.on("end", () => {
            try { resolve(JSON.parse(body)); } catch (e) { reject(e); }
          });
        });
        req.setTimeout(2000, () => req.destroy(new Error("Timed out after 2000ms waiting for Chromium page-target list; failing fast instead of hanging")));
        req.on("error", reject);
      });
      const page = Array.isArray(data) && data.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
      if (page) return page.webSocketDebuggerUrl;
    } catch { /* retry briefly */ }
    await new Promise((r) => setTimeout(r, 50));
  }
  throw new Error("No page target found in Chromium");
}

async function evalChecked(cdp, expression, stage = "") {
  const res = await cdp.send("Runtime.evaluate", {
    expression,
    awaitPromise: true,
    returnByValue: true,
  }, stage);
  if (res.exceptionDetails) {
    const desc =
      res.exceptionDetails.exception?.description ||
      res.exceptionDetails.text ||
      "Uncaught recipe exception";
    throw new Error(desc);
  }
  return res.result?.value;
}

async function captureFramesPass({
  browserPath,
  origin,
  frames,
  selectFrames,
  config,
  onReady,
  onFrameBuffer,
  stage = "render",
  onProgress,
}) {
  const chrome = launchChromium(browserPath, true);
  let cdp = null;
  const networkViolations = [];
  const consoleErrors = [];

  try {
    const browserWs = await chrome.wsUrlPromise;
    const pageWs = await getPageWsUrl(browserWs);
    cdp = new RawCDPClient(pageWs);
    cdp.stage = stage;
    await cdp.connect();

    await cdp.send("Page.enable");
    await cdp.send("Runtime.enable");
    await cdp.send("Network.enable");

    cdp.on("Fetch.requestPaused", async (params) => {
      const reqUrl = params.request?.url || "";
      const allowed =
        reqUrl.startsWith(origin + "/") ||
        reqUrl === origin ||
        reqUrl.startsWith("data:") ||
        reqUrl.startsWith("blob:") ||
        reqUrl === "about:blank";
      if (!allowed) {
        networkViolations.push(reqUrl);
        try {
          await cdp.send("Fetch.failRequest", {
            requestId: params.requestId,
            errorReason: "BlockedByClient",
          });
        } catch { /* ignore */ }
        return;
      }
      try {
        await cdp.send("Fetch.continueRequest", { requestId: params.requestId });
      } catch { /* ignore */ }
    });

    cdp.on("Runtime.exceptionThrown", (params) => {
      const desc =
        params.exceptionDetails?.exception?.description ||
        params.exceptionDetails?.text ||
        "Runtime exception";
      consoleErrors.push(desc);
    });

    await cdp.send("Fetch.enable", { patterns: [{ urlPattern: "*" }] });
    await cdp.send("Page.addScriptToEvaluateOnNewDocument", {
      source: buildStoppedClockPreload(),
    });

    const loaded = new Promise((resolve) => cdp.on("Page.loadEventFired", resolve));
    const navRes = await cdp.send("Page.navigate", { url: `${origin}/__facet_host__.html` });
    if (navRes?.errorText) {
      throw new Error(`Page.navigate failed: ${navRes.errorText}`);
    }
    await withStageTimeout(loaded, `${stage} Page.loadEventFired`);

    // Wait briefly for module script to register __facetReady (or fail early on top-level violation).
    let ready = false;
    for (let i = 0; i < 100; i++) {
      if (networkViolations.length > 0) {
        throw new Error(
          `External network request blocked during load: ${networkViolations.join(", ")}`
        );
      }
      if (consoleErrors.length > 0) {
        throw new Error(`Recipe load error: ${consoleErrors[0]}`);
      }
      ready = await evalChecked(cdp, "Boolean(window.__facetReady)", `${stage} harness-ready poll`);
      if (ready) break;
      await new Promise((r) => setTimeout(r, 25));
    }
    if (!ready) {
      const href = await evalChecked(cdp, "location.href", `${stage} harness-ready poll`);
      throw new Error(`Harness did not initialize (href=${href}, consoleErrors=${JSON.stringify(consoleErrors)}, networkViolations=${JSON.stringify(networkViolations)})`);
    }

    if (networkViolations.length > 0) {
      throw new Error(
        `External network request blocked during load: ${networkViolations.join(", ")}`
      );
    }
    const initViolations = await evalChecked(cdp, "window.__facetViolations || []", `${stage} init violations`);
    if (Array.isArray(initViolations) && initViolations.length > 0) {
      throw new Error(initViolations[0]);
    }

    const meta = await evalChecked(
      cdp,
      `window.__facetBootstrap(${JSON.stringify(config)})`,
      `${stage} bootstrap/init`
    );
    const validated = validateManifest(meta);

    await cdp.send("Emulation.setDeviceMetricsOverride", {
      width: validated.width,
      height: validated.height,
      deviceScaleFactor: 1,
      mobile: false,
    });

    const targetFrames = selectFrames ? selectFrames(validated) : frames;
    if (onReady) {
      await onReady(validated, targetFrames);
    }

    const hashes = [];
    let posterStats = null;
    if (onProgress) onProgress({ stage, done: 0, total: targetFrames.length });
    let doneFrames = 0;
    for (const frame of targetFrames) {
      const rendered = await evalChecked(cdp, `window.__facetRenderFrame(${frame})`, `${stage} frame ${frame} render`);
      if (networkViolations.length > 0) {
        throw new Error(
          `External network request blocked during render: ${networkViolations.join(", ")}`
        );
      }
      const violations = rendered?.violations;
      if (Array.isArray(violations) && violations.length > 0) {
        throw new Error(violations[0]);
      }
      const shot = await cdp.send("Page.captureScreenshot", {
        format: "png",
        fromSurface: true,
        // No optimizeForSpeed: it changes the PNG bytes, and frame_hashes
        // are receipts that must stay comparable across versions.
      }, `${stage} frame ${frame} Page.captureScreenshot`);
      const pngBuf = Buffer.from(shot.data, "base64");
      const sha256 = crypto.createHash("sha256").update(pngBuf).digest("hex");
      const md5 = crypto.createHash("md5").update(pngBuf).digest("hex");
      hashes.push({ frame, sha256, md5 });
      if (frame === 0) {
        posterStats = await evalChecked(cdp, "window.__facetFrameStats()", `${stage} frame 0 stats`);
      }
      if (onFrameBuffer) {
        await onFrameBuffer(pngBuf, frame);
      }
      doneFrames++;
      if (onProgress) onProgress({ stage, done: doneFrames, total: targetFrames.length });
    }

    if (networkViolations.length > 0) {
      throw new Error(
        `External network request blocked during render: ${networkViolations.join(", ")}`
      );
    }
    if (consoleErrors.length > 0) {
      throw new Error(`Recipe runtime error: ${consoleErrors[0]}`);
    }

    return { meta: validated, hashes, posterStats };
  } finally {
    cdp?.close();
    chrome.cleanup();
  }
}

// ---------------------------------------------------------------------------
// FFmpeg video encoding + optional audio muxing
// ---------------------------------------------------------------------------

// ffmpegAudioArgs builds the ffmpeg arguments that mux one audio track
// under the rendered frames. A sliced render starts mid-track: -ss seeks
// the audio to the slice's first frame before its -i, and -t caps it at
// the slice's length, so the muxed audio starts with the sliced video.
export function ffmpegAudioArgs({ audioPath, audioOffsetSec = 0, audioDurationSec = 0 }) {
  if (!audioPath) return [];
  const args = [];
  if (audioOffsetSec > 0) args.push("-ss", String(audioOffsetSec));
  args.push("-i", audioPath, "-map", "0:v:0", "-map", "1:a:0", "-c:a", "aac", "-b:a", "192k");
  if (audioDurationSec > 0) {
    // Pad a track shorter than the video with silence and cap at the
    // slice length: -shortest would end ffmpeg while frames are still
    // being written, failing the render with EPIPE and truncating the
    // film to the audio length instead of the requested duration.
    args.push("-af", "apad", "-t", String(audioDurationSec));
  } else {
    args.push("-shortest");
  }
  return args;
}

function startFFmpegEncoder({ ffmpegPath, fps, outputPath, audioPath, audioOffsetSec = 0, audioDurationSec = 0 }) {
  fs.mkdirSync(path.dirname(path.resolve(outputPath)), { recursive: true });
  const args = [
    "-y",
    "-loglevel", "error",
    "-f", "image2pipe",
    "-vcodec", "png",
    "-framerate", String(fps),
    "-i", "pipe:0",
  ];
  args.push(...ffmpegAudioArgs({ audioPath, audioOffsetSec, audioDurationSec }));
  args.push(
    "-c:v", "libx264",
    // veryfast at the same CRF: ~2x the encode speed of the medium
    // default for ~2% larger files (measured, facet#97). Capture is
    // usually the bottleneck; a cheaper encode stops competing with it
    // for CPU on small machines.
    "-preset", "veryfast",
    "-pix_fmt", "yuv420p",
    "-movflags", "+faststart",
    outputPath
  );

  const proc = spawn(ffmpegPath, args, { stdio: ["pipe", "ignore", "pipe"] });
  let stderr = "";
  proc.stderr.on("data", (c) => (stderr += c.toString("utf8")));

  const done = new Promise((resolve, reject) => {
    proc.on("error", reject);
    proc.on("close", (code) => {
      if (code === 0) resolve();
      else reject(new Error(`ffmpeg exited with code ${code}: ${stderr.trim()}`));
    });
  });

  let stdinError = null;
  proc.stdin.on("error", (err) => { stdinError = err; });
  const writeFrame = (buf) =>
    new Promise((resolve, reject) => {
      if (stdinError) {
        reject(stdinError);
      } else if (!proc.stdin.write(buf)) {
        proc.stdin.once("drain", () => (stdinError ? reject(stdinError) : resolve()));
      } else {
        resolve();
      }
    });

  const finish = async () => {
    proc.stdin.end();
    await done;
  };

  return { writeFrame, finish, kill: () => { try { proc.kill("SIGKILL"); } catch {} } };
}

// ---------------------------------------------------------------------------
// High-level runner orchestration
// ---------------------------------------------------------------------------

export async function runCanvasComposition(opts) {
  const { rootAbs: recipeDir, entryAbs, relPosix } = resolveEntryPath(
    opts.recipeDir,
    opts.entry || "recipe.mjs"
  );
  if (!fs.existsSync(entryAbs)) {
    throw new Error(`recipe entry not found: ${entryAbs}`);
  }

  const config = {
    width: opts.width,
    height: opts.height,
    fps: opts.fps,
    duration: opts.duration,
    seed: opts.seed,
    props: opts.props || {},
    cues: opts.cues || [],
  };

  const renderer = await probeWebGLRenderer(opts.browserPath, opts.outputPath ? path.dirname(path.resolve(opts.outputPath)) : os.tmpdir());
  const { server, origin } = await startRecipeServer(recipeDir, relPosix);
  try {
    let determinismResult = null;
    let effectiveMeta = null;
    let slice = null;
    let posterCheck = null;
    const collectPoster = (stats) => {
      if (!stats) return;
      const blank = isBlankPoster(stats);
      posterCheck = {
        frame: 0,
        uniform_fraction: stats.uniformFraction,
        distinct_colors: stats.distinctColors,
        settled: !blank,
        rule: "frame 0 is the poster: settled, never fade-from-blank; title baselines >= 0.14h",
      };
    };
    const posterWarnings = () =>
      posterCheck && !posterCheck.settled
        ? [`frame 0 is blank (${(posterCheck.uniform_fraction * 100).toFixed(1)}% one colour): the poster frame must be settled — use posterFade(t) for entrances instead of fading in from alpha 0`]
        : [];

    if (opts.determinismCheck || opts.validateOnly) {
      let checkFrames = null;
      const pass1 = await captureFramesPass({
        browserPath: opts.browserPath,
        origin,
        config,
        stage: "validate pass 1",
        onProgress: opts.onProgress,
        selectFrames: (meta) => {
          effectiveMeta = meta;
          slice = resolveSliceBounds(meta.totalFrames, opts.fromFrame, opts.toFrame);
          checkFrames = determinismSampleFrames(slice.fromFrame, slice.toFrame);
          return checkFrames;
        },
      });
      const pass2 = await captureFramesPass({
        browserPath: opts.browserPath,
        origin,
        frames: checkFrames,
        config,
        stage: "validate pass 2",
        onProgress: opts.onProgress,
      });
      const comparisons = [];
      for (let i = 0; i < checkFrames.length; i++) {
        const a = pass1.hashes[i];
        const b = pass2.hashes[i];
        const match = a.sha256 === b.sha256 && a.md5 === b.md5;
        comparisons.push({
          frame: a.frame,
          sha256: a.sha256,
          md5: a.md5,
          pass2_sha256: b.sha256,
          pass2_md5: b.md5,
          match,
        });
        if (!match) {
          throw new Error(
            `Determinism check failed on frame ${a.frame}: pass1=${a.sha256} != pass2=${b.sha256}`
          );
        }
      }
      collectPoster(pass1.posterStats);
      determinismResult = { passed: true, frames: comparisons };
      if (opts.validateOnly) {
        const result = {
          ok: true,
          operation: "validate",
          width: effectiveMeta.width,
          height: effectiveMeta.height,
          fps: effectiveMeta.fps,
          duration: effectiveMeta.duration,
          total_frames: effectiveMeta.totalFrames,
          from_frame: slice.fromFrame,
          to_frame: slice.toFrame,
          determinism_check: determinismResult,
        };
        if (posterCheck) result.poster_check = posterCheck;
        result.renderer = renderer;
        const warnings = posterWarnings();
        if (warnings.length) result.warnings = warnings;
        return result;
      }
    }

    let enc = null;
    let pass;
    try {
      pass = await captureFramesPass({
        browserPath: opts.browserPath,
        origin,
        config,
        stage: "render",
        onProgress: opts.onProgress,
        selectFrames: (meta) => {
          effectiveMeta = meta;
          slice = resolveSliceBounds(meta.totalFrames, opts.fromFrame, opts.toFrame);
          const frames = [];
          for (let f = slice.fromFrame; f <= slice.toFrame; f++) frames.push(f);
          return frames;
        },
        onReady: (meta) => {
          preflightScratch({ dir: path.dirname(path.resolve(opts.outputPath)), width: meta.width, height: meta.height, fps: meta.fps, frames: slice.count });
          enc = startFFmpegEncoder({
            ffmpegPath: opts.ffmpegPath || "ffmpeg",
            fps: meta.fps,
            outputPath: opts.outputPath,
            audioPath: opts.audioPath || "",
            // The Go caller passes --audio-offset when it knows the fps;
            // otherwise the slice's first frame over the recipe's fps.
            audioOffsetSec: opts.audioOffsetSec || slice.fromFrame / meta.fps,
            audioDurationSec: slice.count / meta.fps,
          });
        },
        onFrameBuffer: (buf) => enc.writeFrame(buf),
      });
      if (opts.onProgress) {
        opts.onProgress({ stage: "encode", done: pass.hashes.length, total: pass.hashes.length });
      }
      await enc.finish();
    } catch (err) {
      if (enc) enc.kill();
      throw err;
    }

    const result = {
      ok: true,
      operation: "render",
      output: opts.outputPath,
      width: effectiveMeta.width,
      height: effectiveMeta.height,
      fps: effectiveMeta.fps,
      duration: effectiveMeta.duration,
      total_frames: effectiveMeta.totalFrames,
      from_frame: slice.fromFrame,
      to_frame: slice.toFrame,
      rendered_frames: pass.hashes.length,
      frame_hashes: pass.hashes,
    };
    if (determinismResult) {
      result.determinism_check = determinismResult;
    }
    collectPoster(pass.posterStats);
    if (posterCheck) result.poster_check = posterCheck;
    result.renderer = renderer;
    const warnings = posterWarnings();
    if (warnings.length) result.warnings = warnings;
    return result;
  } finally {
    // A lingering Chromium child can hold a keep-alive connection and
    // block server.close() forever on Windows; drop connections and
    // bound the wait (facet#119).
    try { server.closeAllConnections?.(); } catch { /* ignore */ }
    await withStageTimeout(new Promise((r) => server.close(r)), "recipe server close", 5000).catch(() => {});
  }
}

// ---------------------------------------------------------------------------
// CLI entry point
// ---------------------------------------------------------------------------

function parseArgs(argv) {
  const opts = {
    recipeDir: "",
    entry: "recipe.mjs",
    outputPath: "",
    audioPath: "",
    audioOffsetSec: 0,
    browserPath: "",
    ffmpegPath: "ffmpeg",
    determinismCheck: false,
    probeOnly: false,
    scratchDir: "",
    validateOnly: false,
    props: {},
    cues: [],
  };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    const next = () => {
      if (i + 1 >= argv.length) throw new Error(`missing value for ${arg}`);
      return argv[++i];
    };
    switch (arg) {
      case "--recipe-dir": opts.recipeDir = next(); break;
      case "--entry": opts.entry = next(); break;
      case "--output": opts.outputPath = next(); break;
      case "--audio": opts.audioPath = next(); break;
      case "--audio-offset": opts.audioOffsetSec = Number(next()); break;
      case "--browser": opts.browserPath = next(); break;
      case "--ffmpeg": opts.ffmpegPath = next(); break;
      case "--from-frame": opts.fromFrame = Number(next()); break;
      case "--to-frame": opts.toFrame = Number(next()); break;
      case "--width": opts.width = Number(next()); break;
      case "--height": opts.height = Number(next()); break;
      case "--fps": opts.fps = Number(next()); break;
      case "--duration": opts.duration = Number(next()); break;
      case "--seed": opts.seed = next(); break;
      case "--props": opts.props = JSON.parse(next()); break;
      case "--cues": opts.cues = JSON.parse(next()); break;
      case "--determinism-check": opts.determinismCheck = true; break;
      case "--validate-only": opts.validateOnly = true; break;
      case "--probe-only": opts.probeOnly = true; break;
      case "--scratch-dir": opts.scratchDir = next(); break;
      default:
        throw new Error(`unknown flag: ${arg}`);
    }
  }
  return opts;
}

// Write one JSON line to stdout synchronously. Async process.stdout.write
// plus process.exit(0) can exit before the pipe has drained on macOS; the Go
// caller then reads an empty stdout and reports "invalid JSON" (facet#133).
function writeFdSync(fd, text) {
  const buf = Buffer.from(text, "utf8");
  let offset = 0;
  while (offset < buf.length) {
    try {
      offset += fs.writeSync(fd, buf, offset, buf.length - offset);
    } catch (err) {
      if (err && (err.code === "EAGAIN" || err.code === "EINTR")) continue;
      throw err;
    }
  }
}

function writeStderrSync(text) {
  try { writeFdSync(2, text); } catch { /* stderr is best effort */ }
}

// Node resolves symlinks in import.meta.url but not in argv[1]; on macOS
// os.CreateTemp returns /var/folders/... (a symlink to /private/var/...), so
// comparing raw paths made isMain false and the runner exited 0 silently.
function isMainModule() {
  if (!process.argv[1]) return false;
  const entry = path.resolve(process.argv[1]);
  if (pathToFileURL(entry).href === import.meta.url) return true;
  try {
    return fs.realpathSync(entry) === fs.realpathSync(fileURLToPath(import.meta.url));
  } catch {
    return false;
  }
}

if (isMainModule()) {
  let finished = false;
  // If every handle drains while a promise is still pending, Node exits 0
  // with no result. Turn that silent success into a named failure.
  process.on("beforeExit", () => {
    if (finished) return;
    writeStderrSync("canvas runner event loop drained before the run finished (pending operation with no active handle)\n");
    process.exitCode = 1;
  });
  try {
    const opts = parseArgs(process.argv.slice(2));
    if (!opts.browserPath) throw new Error("--browser is required");
    if (opts.probeOnly) {
      const renderer = await probeWebGLRenderer(opts.browserPath, opts.scratchDir || undefined);
      finished = true;
      writeFdSync(1, JSON.stringify({ ok: true, operation: "probe", renderer }) + "\n");
      process.exit(0);
    }
    if (!opts.recipeDir) throw new Error("--recipe-dir is required");
    if (!opts.validateOnly && !opts.outputPath) throw new Error("--output is required");
    opts.onProgress = (progress) => {
      writeStderrSync(formatProgressLine(progress) + "\n");
    };
    const result = await runCanvasComposition(opts);
    finished = true;
    writeFdSync(1, JSON.stringify(result) + "\n");
    // Exit now: lingering Chromium-child pipe/socket handles must not keep
    // the runner (and its Go caller) waiting (facet#119).
    process.exit(0);
  } catch (err) {
    finished = true;
    writeStderrSync((err && err.message ? err.message : String(err)) + "\n");
    process.exit(1);
  }
}
