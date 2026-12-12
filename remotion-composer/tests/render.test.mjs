import assert from "node:assert/strict";
import {mkdtemp, mkdir, rm, writeFile} from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import {spawnSync} from "node:child_process";
import test from "node:test";
import {fileURLToPath} from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const cli = path.join(root, "node_modules", "@remotion", "cli", "remotion-cli.js");
const entry = path.join(root, "src", "index.tsx");

const run = (command, args, options = {}) => {
  const result = spawnSync(command, args, {
    cwd: root,
    encoding: options.encoding ?? "utf8",
    maxBuffer: 20 * 1024 * 1024,
  });
  assert.equal(
    result.status,
    0,
    `${command} ${args.join(" ")}\n${result.stdout ?? ""}\n${result.stderr ?? ""}`,
  );
  return result.stdout;
};

const render = async (t, props, {muted = false, publicDir} = {}) => {
  const directory = await mkdtemp(path.join(os.tmpdir(), "facet-composer-test-"));
  t.after(() => rm(directory, {recursive: true, force: true}));
  const propsPath = path.join(directory, "props.json");
  const output = path.join(directory, "output.mp4");
  await writeFile(propsPath, JSON.stringify(props));
  const args = [
    cli,
    "render",
    entry,
    "Explainer",
    output,
    `--props=${propsPath}`,
    "--codec=h264",
    "--log=error",
  ];
  if (publicDir) args.push(`--public-dir=${publicDir}`);
  if (muted) args.push("--muted");
  run(process.execPath, args);
  return output;
};

const duration = (file) =>
  Number(
    run("ffprobe", [
      "-v",
      "error",
      "-select_streams",
      "v:0",
      "-show_entries",
      "stream=duration",
      "-of",
      "default=nw=1:nk=1",
      file,
    ]).trim(),
  );

const grayPixel = (file, seconds) => {
  const result = spawnSync(
    "ffmpeg",
    [
      "-v",
      "error",
      "-ss",
      String(seconds),
      "-i",
      file,
      "-frames:v",
      "1",
      "-vf",
      "scale=1:1,format=gray",
      "-f",
      "rawvideo",
      "pipe:1",
    ],
    {encoding: null},
  );
  assert.equal(result.status, 0, result.stderr?.toString());
  return result.stdout[0];
};

test("renders direct cuts with visible changing content and exact duration", async (t) => {
  const output = await render(
    t,
    {
      width: 320,
      height: 180,
      fps: 10,
      duration_seconds: 1,
      cuts: [
        {
          id: "first",
          type: "text_card",
          text: "First",
          backgroundColor: "#7f1d1d",
          in_seconds: 0,
          out_seconds: 0.5,
        },
        {
          id: "second",
          type: "text_card",
          text: "Second",
          backgroundColor: "#1d4ed8",
          in_seconds: 0.5,
          out_seconds: 1,
        },
      ],
    },
    {muted: true},
  );
  assert.ok(Math.abs(duration(output) - 1) < 0.01);
  const first = grayPixel(output, 0.25);
  const second = grayPixel(output, 0.75);
  assert.ok(first > 8, `first frame is blank: ${first}`);
  assert.ok(second > 8, `second frame is blank: ${second}`);
  assert.notEqual(first, second, "direct cut boundary did not change the frame");
});

test("shifting a cue timestamp shifts the visual transition frame", async (t) => {
  const props = (cueStart) => ({
    width: 320,
    height: 180,
    fps: 10,
    duration_seconds: 1,
    cues: { second: { start_sec: cueStart, end_sec: 1, anchor_word: "Second", confidence: 1 } },
    cuts: [
      {
        id: "first",
        type: "text_card",
        text: "First",
        backgroundColor: "#7f1d1d",
        in_seconds: 0,
        out_seconds: 0.5,
      },
      {
        id: "second",
        type: "text_card",
        text: "Second",
        backgroundColor: "#1d4ed8",
        cue: "second",
        in_seconds: 0.5,
        out_seconds: 1,
      },
    ],
  });
  const early = await render(t, props(0.5), { muted: true });
  const late = await render(t, props(0.7), { muted: true });
  // At 0.6 s the early render has cut to the second card; the late one,
  // whose cue lands at 0.7 s, still shows the first.
  assert.notEqual(
    grayPixel(early, 0.6),
    grayPixel(late, 0.6),
    "moving the cue did not move the transition",
  );
  assert.ok(Math.abs(duration(early) - 1) < 0.01);
  assert.ok(Math.abs(duration(late) - 1) < 0.01);
});

test("silent graphics have no audio stream", async (t) => {
  const output = await render(
    t,
    {
      width: 320,
      height: 180,
      fps: 10,
      duration_seconds: 0.5,
      cuts: [
        {
          type: "hero_title",
          text: "Silent",
          in_seconds: 0,
          out_seconds: 0.5,
        },
      ],
    },
    {muted: true},
  );
  const streams = run("ffprobe", [
    "-v",
    "error",
    "-select_streams",
    "a",
    "-show_entries",
    "stream=index",
    "-of",
    "csv=p=0",
    output,
  ]).trim();
  assert.equal(streams, "");
});

test("local staged narration and music produce audio without extending video", async (t) => {
  const directory = await mkdtemp(path.join(os.tmpdir(), "facet-composer-audio-"));
  t.after(() => rm(directory, {recursive: true, force: true}));
  const publicDir = path.join(directory, "public");
  await mkdir(publicDir);
  const tone = path.join(publicDir, "tone.wav");
  run("ffmpeg", [
    "-v",
    "error",
    "-y",
    "-f",
    "lavfi",
    "-i",
    "sine=frequency=440:duration=1",
    "-c:a",
    "pcm_s16le",
    tone,
  ]);
  const music = path.join(publicDir, "music.wav");
  run("ffmpeg", [
    "-v",
    "error",
    "-y",
    "-f",
    "lavfi",
    "-i",
    "sine=frequency=220:duration=0.2",
    "-c:a",
    "pcm_s16le",
    music,
  ]);
  const output = await render(
    t,
    {
      width: 320,
      height: 180,
      fps: 10,
      duration_seconds: 0.5,
      cuts: [
        {
          type: "stat_card",
          stat: "1",
          label: "audio track",
          in_seconds: 0,
          out_seconds: 0.5,
        },
      ],
      audio: {
        narration: {src: "tone.wav", volume: 0.5},
        music: {src: "music.wav", volume: 0.1, loop: true},
      },
    },
    {publicDir},
  );
  const codec = run("ffprobe", [
    "-v",
    "error",
    "-select_streams",
    "a:0",
    "-show_entries",
    "stream=codec_name",
    "-of",
    "default=nw=1:nk=1",
    output,
  ]).trim();
  assert.equal(codec, "aac");
  assert.ok(Math.abs(duration(output) - 0.5) < 0.01);
});

// Frame 0 is the platform poster frame: it must carry the opening card, not
// a single flat colour. This mirrors output_review's dead_air_and_poster gate
// (internal/toolbox/visual_qa_objective.go checkPosterAndFreezes), which
// fails when one 4-bit colour covers more than 95% of frame 0.
const dominantShare = (file, seconds) => {
  const result = spawnSync(
    "ffmpeg",
    [
      "-v",
      "error",
      "-ss",
      String(seconds),
      "-i",
      file,
      "-frames:v",
      "1",
      "-pix_fmt",
      "rgb24",
      "-f",
      "rawvideo",
      "pipe:1",
    ],
    {encoding: null},
  );
  assert.equal(result.status, 0, result.stderr?.toString());
  const buf = result.stdout;
  const pixels = buf.length / 3;
  const colors = new Map();
  for (let i = 0; i + 2 < buf.length; i += 3) {
    const c = ((buf[i] >> 4) << 8) | ((buf[i + 1] >> 4) << 4) | (buf[i + 2] >> 4);
    colors.set(c, (colors.get(c) ?? 0) + 1);
  }
  let top = 0;
  for (const n of colors.values()) if (n > top) top = n;
  return top / pixels;
};

const frameBytes = (file, seconds) => {
  const result = spawnSync(
    "ffmpeg",
    [
      "-v",
      "error",
      "-ss",
      String(seconds),
      "-i",
      file,
      "-frames:v",
      "1",
      "-pix_fmt",
      "rgb24",
      "-f",
      "rawvideo",
      "pipe:1",
    ],
    {encoding: null},
  );
  assert.equal(result.status, 0, result.stderr?.toString());
  return result.stdout;
};

test("first frame carries the opening card when the first cut fades", async (t) => {
  const props = (transition) => ({
    width: 320,
    height: 180,
    fps: 30,
    duration_seconds: 4,
    theme: "clean-professional",
    cuts: [
      {
        id: "open",
        type: "text_card",
        text: "Opening Card",
        in_seconds: 0,
        out_seconds: 2,
        transition,
      },
      {
        id: "second",
        type: "text_card",
        text: "Second Card",
        in_seconds: 2,
        out_seconds: 4,
      },
    ],
  });
  const fade = await render(t, props("fade"), {muted: true});
  assert.ok(
    dominantShare(fade, 0) < 0.95,
    `frame 0 is a flat colour: ${dominantShare(fade, 0)}`,
  );
  // The opening card stays visible through its cut, not just in frame 0.
  assert.ok(
    dominantShare(fade, 1) < 0.95,
    `frame at 1s is a flat colour: ${dominantShare(fade, 1)}`,
  );
  // The fade still runs over its authored 0.4 s: the frame halfway through
  // the transition is a blend, distinct from both the boundary frame and
  // the frame after the transition completes.
  assert.notDeepEqual(
    frameBytes(fade, 2.2),
    frameBytes(fade, 2),
    "fade did not animate between 2.0s and 2.2s",
  );
  assert.notDeepEqual(
    frameBytes(fade, 2.2),
    frameBytes(fade, 2.4),
    "fade did not animate between 2.2s and 2.4s",
  );
  // The opening card is settled from frame 0 whatever the first cut's
  // transition is.
  const cut = await render(t, props("cut"), {muted: true});
  assert.ok(
    dominantShare(cut, 0) < 0.95,
    `frame 0 is a flat colour with a hard cut: ${dominantShare(cut, 0)}`,
  );
});

// #91: a single cut runs to the end of the film, so the old lead cap
// (duration - fadeOutMargin - cutFrames) left a lead of 0 and frame 0 was
// a flat colour. The single cut now gets a real lead with its local clock
// warped to the film's end: frame 0 carries the settled card (the
// dead_air_and_poster poster check), and the chart — which fades out in
// the composition's last 15 frames — is still visible at 3.5s instead of
// having faded out a lead early.
test("single-cut fade film opens on a settled card, not a flat frame 0", async (t) => {
  const output = await render(
    t,
    {
      width: 320,
      height: 180,
      fps: 30,
      duration_seconds: 4,
      theme: "clean-professional",
      cuts: [
        {
          id: "only",
          type: "bar_chart",
          title: "Only Card",
          chartData: [
            {label: "Alpha", value: 40},
            {label: "Beta", value: 75},
            {label: "Gamma", value: 55},
          ],
          in_seconds: 0,
          out_seconds: 4,
          transition: "fade",
        },
      ],
    },
    {muted: true},
  );
  assert.ok(
    dominantShare(output, 0) < 0.95,
    `single-cut frame 0 is a flat colour: ${dominantShare(output, 0)}`,
  );
  assert.ok(
    dominantShare(output, 3.5) < 0.95,
    `single-cut card faded out early: ${dominantShare(output, 3.5)}`,
  );
});
