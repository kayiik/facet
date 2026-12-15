import { execFileSync } from "node:child_process";
import { writeFileSync } from "node:fs";

function ff(binary, args) {
  return execFileSync(binary, args, {
    stdio: ["ignore", "pipe", "pipe"],
    maxBuffer: 64 * 1024 * 1024,
  });
}

export function beatGrid(pcm, sampleRate = 8000) {
  const step = sampleRate / 50,
    energies = [],
    onsets = [];
  for (let i = 0; i + step <= pcm.length / 2; i += step) {
    let power = 0;
    for (let j = i; j < i + step; j++)
      power += (pcm.readInt16LE(2 * j) / 32768) ** 2;
    const energy = Math.sqrt(power / step);
    const recent = energies.slice(-10);
    const baseline =
      recent.reduce((a, b) => a + b, 0) / Math.max(1, recent.length);
    if (
      energy > 0.012 &&
      energy > 1.65 * baseline &&
      energy > 1.2 * (energies.at(-1) ?? 0) &&
      i / sampleRate - (onsets.at(-1) ?? -1) > 0.12
    )
      onsets.push(i / sampleRate);
    energies.push(energy);
  }
  const intervals = onsets
    .slice(1)
    .map((t, i) => t - onsets[i])
    .filter((d) => d >= 0.24 && d <= 1.5)
    .sort((a, b) => a - b);
  if (intervals.length < 2) return { onsets, bpm: null, beats: [] };
  const period = intervals[Math.floor(intervals.length / 2)],
    beats = [];
  for (let t = onsets[0]; t < pcm.length / 2 / sampleRate; t += period)
    beats.push(Number(t.toFixed(3)));
  return { onsets, bpm: Number((60 / period).toFixed(2)), beats };
}

// Compare sampled colors across at least two full cycles. Ignore still clips
// and require repeated frames to agree much better than adjacent frames do.
function loopPeriod(frames, stride, fps, motion) {
  if (motion.length < 4) return null;
  const change =
    motion.reduce((sum, frame) => sum + frame.intensity, 0) /
    (motion.length - 1);
  if (change < 0.01) return null;
  for (let lag = 2; lag <= motion.length / 2; lag++) {
    let error = 0,
      samples = 0;
    for (let n = lag; n < motion.length; n++) {
      for (let pixel = 0; pixel < stride; pixel += 131) {
        error += Math.abs(
          frames[n * stride + pixel] - frames[(n - lag) * stride + pixel],
        );
        samples++;
      }
    }
    if (error / (255 * samples) < Math.min(0.025, change * 0.2))
      return Number((lag / fps).toFixed(3));
  }
  return null;
}

export function visualSummary(frames, fps) {
  const width = 48,
    height = 32,
    stride = width * height * 3;
  const bins = new Uint32Array(512),
    edges = new Float64Array(height),
    motion = [];
  const count = Math.floor(frames.length / stride);
  if (!count) throw Error("no video frames");
  for (let n = 0; n < count; n++) {
    let delta = 0;
    for (let y = 0; y < height; y++)
      for (let x = 0; x < width; x++) {
        const i = n * stride + (y * width + x) * 3;
        bins[
          (frames[i] >> 5) * 64 +
            (frames[i + 1] >> 5) * 8 +
            (frames[i + 2] >> 5)
        ]++;
        for (let c = 0; c < 3; c++) {
          if (x) edges[y] += Math.abs(frames[i + c] - frames[i + c - 3]);
          if (n) delta += Math.abs(frames[i + c] - frames[i + c - stride]);
        }
      }
    motion.push({
      seconds: Number((n / fps).toFixed(3)),
      intensity: Number((delta / (stride * 255)).toFixed(4)),
    });
  }
  const palette = Array.from(bins, (count, index) => ({ count, index }))
    .filter((b) => b.count)
    .sort((a, b) => b.count - a.count)
    .slice(0, 5)
    .map(
      ({ index }) =>
        "#" +
        [index >> 6, (index >> 3) & 7, index & 7]
          .map((v) => (v * 32 + 16).toString(16).padStart(2, "0"))
          .join(""),
    );
  // Select a low-detail band in the lower half as a placement estimate.
  const band = 6;
  let top = height - band - 2,
    best = Infinity;
  for (let y = height - band - 2; y >= height / 2; y--) {
    const activity = edges.slice(y, y + band).reduce((a, b) => a + b, 0);
    if (activity < best) {
      best = activity;
      top = y;
    }
  }
  return {
    motion_intensity: motion,
    loop_period_seconds: loopPeriod(frames, stride, fps, motion),
    dominant_palette: palette,
    caption_safe_band: {
      top: top / height,
      bottom: (top + band) / height,
      method: "least horizontal edge activity in lower half",
    },
  };
}

export function run(r) {
  const probe = JSON.parse(
    ff(r.ffprobe, [
      "-v",
      "error",
      "-protocol_whitelist",
      "file,pipe",
      "-f",
      "mov",
      "-show_streams",
      "-show_format",
      "-of",
      "json",
      r.input,
    ]),
  );
  const video = probe.streams.find((s) => s.codec_type === "video");
  const duration = Number(probe.format.duration);
  if (!video || !Number.isFinite(duration) || duration <= 0 || duration > 600)
    throw Error("expected a reference clip of at most ten minutes");
  const base = [
    "-nostdin",
    "-v",
    "error",
    "-protocol_whitelist",
    "file,pipe",
    "-f",
    "mov",
    "-i",
    r.input,
  ];
  const fps = Math.min(6, 1200 / duration);
  const frames = ff(r.ffmpeg, [
    ...base,
    "-an",
    "-vf",
    `fps=${fps}:round=up,scale=48:32`,
    "-pix_fmt",
    "rgb24",
    "-f",
    "rawvideo",
    "pipe:1",
  ]);
  // Scene cuts are computed by the shared Go core behind scene_detect
  // and passed in; the local pass remains only as a fallback for direct
  // module use without them.
  let cuts;
  if (Array.isArray(r.scene_cuts)) {
    cuts = r.scene_cuts.filter((t) => t > 0 && t < duration);
  } else {
    const scene = ff(r.ffmpeg, [
      ...base,
      "-an",
      "-vf",
      "scale=160:-2,select='gt(scene,0.3)',metadata=mode=print:file=-",
      "-f",
      "null",
      "-",
    ]).toString();
    cuts = Array.from(scene.matchAll(/pts_time:([\d.e+-]+)/g), (m) =>
      Number(m[1]),
    ).filter((t) => t > 0 && t < duration);
  }
  const pcm = probe.streams.some((s) => s.codec_type === "audio")
    ? ff(r.ffmpeg, [
        ...base,
        "-vn",
        "-ac",
        "1",
        "-ar",
        "8000",
        "-f",
        "s16le",
        "pipe:1",
      ])
    : Buffer.alloc(0);
  ff(r.ffmpeg, [
    ...base,
    "-vf",
    `fps=${12 / duration}:round=up,scale=200:120:force_original_aspect_ratio=decrease,pad=200:120:(ow-iw)/2:(oh-ih)/2,tile=4x3`,
    "-frames:v",
    "1",
    "-y",
    r.sheet,
  ]);
  const brief = {
    duration_seconds: duration,
    aspect_ratio:
      video.display_aspect_ratio && video.display_aspect_ratio !== "0:1"
        ? video.display_aspect_ratio
        : `${video.width}:${video.height}`,
    width: video.width,
    height: video.height,
    scene_cuts: cuts,
    scenes: Array.isArray(r.scenes) ? r.scenes : [],
    scene_mode: r.scene_mode ?? "threshold",
    average_shot_seconds: duration / (cuts.length + 1),
    beat_grid: beatGrid(pcm),
    ...visualSummary(frames, fps),
  };
  writeFileSync(r.output, JSON.stringify(brief, null, 2) + "\n");
}
