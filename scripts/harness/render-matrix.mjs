#!/usr/bin/env node
/**
 * Offline render matrix subject.
 *
 * Modes:
 *   --positive         render a deterministic two-second MP4 from a fresh HOME
 *                      and print its SHA-256, duration and frame count
 *   --negative-render  an invalid composition must be refused before rendering
 *   --negative-pin     a component file that does not match its embedded
 *                      SHA-256 must be refused, with nothing installed
 *   --negative-review  output_review must fail a file that is not a video
 *
 * The negative modes exit 0 when the subject failed for the expected reason and
 * 1 when it did not. That inversion is deliberate: the assertion is "the
 * refusal happened", and a wrapper that always exits 0 could not show it.
 *
 * FACET_RENDER=1 is required for the positive mode. Without it the subject
 * exits 3 and prints why, so a machine without the media runtime reports
 * UNPROVEN rather than a fabricated pass.
 */
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { emitReceipt, requireEnv } from './receipt.mjs';

const args = process.argv.slice(2);
const mode = args.find((arg) => arg.startsWith('--'))?.slice(2);
const renderRequest = {
  width: 640,
  height: 360,
  fps: 30,
  cuts: [
    { id: 'title', type: 'hero_title', text: 'Release harness', subtitle: 'Deterministic offline render', in_seconds: 0, out_seconds: 1 },
    { id: 'stat', type: 'stat_card', stat: '2 s', label: 'fresh HOME, no network', backgroundColor: '#1d4ed8', in_seconds: 1, out_seconds: 2 },
  ],
  audio_path: 'narration/tone.wav',
  output: 'renders/final.mp4',
  timeout_seconds: 300,
};

function run(command, argv, options = {}) {
  return spawnSync(command, argv, {
    encoding: 'utf8',
    timeout: 330000,
    maxBuffer: 16 * 1024 * 1024,
    ...options,
  });
}

function freshHome() {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'facet-render-'));
  return home;
}

function report(subject, code, stdout, stderr, extra = {}) {
  emitReceipt({ subject, code, stdout, stderr, artifacts: extra.artifacts ?? [], extra });
}

function positive() {
  if (process.env.FACET_RENDER !== '1') {
    report('render-matrix', 3, 'UNPROVEN render-matrix: FACET_RENDER is not set; the media runtime is not available on this host.', '');
  }
  const facet = requireEnv('FACET_BIN', 'point it at the facet built from the candidate commit');
  const home = freshHome();
  const project = path.join(home, 'project');
  fs.mkdirSync(path.join(project, 'narration'), { recursive: true });
  fs.mkdirSync(path.join(project, 'artifacts'), { recursive: true });
  fs.mkdirSync(path.join(project, 'renders'), { recursive: true });
  const env = { ...process.env, HOME: home, USERPROFILE: home, FACET_HOME: path.join(home, '.facet') };

  const tone = run('ffmpeg', ['-v', 'error', '-y', '-f', 'lavfi', '-i', 'sine=frequency=523:sample_rate=48000:duration=2', '-ac', '2', path.join(project, 'narration', 'tone.wav')]);
  if (tone.status !== 0) {
    report('render-matrix', 3, 'UNPROVEN render-matrix: ffmpeg could not make the narration tone.', tone.stderr);
  }

  const input = path.join(project, 'artifacts', 'props.json');
  fs.writeFileSync(input, JSON.stringify(renderRequest, null, 2));
  const rendered = run(facet, ['tools', 'run', 'video_compose', '--input', 'artifacts/props.json'], { cwd: project, env });
  if (rendered.status !== 0) {
    report('render-matrix', 1, rendered.stdout ?? '', rendered.stderr ?? '');
  }

  const final = path.join(project, 'renders', 'final.mp4');
  if (!fs.existsSync(final)) {
    report('render-matrix', 1, rendered.stdout ?? '', 'video_compose exited 0 but wrote no renders/final.mp4');
  }
  const sha256 = createHash('sha256').update(fs.readFileSync(final)).digest('hex');
  const probe = run('ffprobe', ['-v', 'error', '-print_format', 'json', '-show_format', '-show_streams', final]);
  if (probe.status !== 0) {
    report('render-matrix', 1, rendered.stdout ?? '', probe.stderr ?? 'ffprobe failed');
  }
  const facts = JSON.parse(probe.stdout);
  const video = facts.streams.find((stream) => stream.codec_type === 'video');
  const audio = facts.streams.find((stream) => stream.codec_type === 'audio');
  const lines = [
    'PASS render-matrix',
    `mp4_sha256=${sha256}`,
    `duration=${facts.format.duration}`,
    `frames=${video?.nb_frames ?? 'unknown'}`,
    `width=${video?.width} height=${video?.height} fps=${video?.avg_frame_rate}`,
    `audio=${audio ? 'present' : 'absent'}`,
    'fresh_home=true',
  ];
  report('render-matrix', 0, lines.join('\n'), '', {
    artifacts: [{ path: final, present: true, sha256, bytes: fs.statSync(final).size }],
    facts: { duration: Number(facts.format.duration), width: video?.width, height: video?.height, fps: video?.avg_frame_rate },
  });
}

function negativeRender() {
  if (process.env.FACET_RENDER !== '1') {
    report('render-matrix', 3, 'UNPROVEN negative-render: FACET_RENDER is not set; an invalid composition can only be observed with the media runtime present.', '');
  }
  const facet = requireEnv('FACET_BIN', 'point it at the facet built from the candidate commit');
  const home = freshHome();
  const project = path.join(home, 'project');
  fs.mkdirSync(path.join(project, 'artifacts'), { recursive: true });
  const { audio_path: _audio, cuts: _cuts, ...rest } = renderRequest;
  const input = path.join(project, 'artifacts', 'props.json');
  fs.writeFileSync(input, JSON.stringify({ ...rest, scenes: [] }, null, 2));
  const result = run(facet, ['tools', 'run', 'video_compose', '--input', 'artifacts/props.json'], {
    cwd: project,
    env: { ...process.env, HOME: home, USERPROFILE: home, FACET_HOME: path.join(home, '.facet') },
  });
  const output = `${result.stdout ?? ''}${result.stderr ?? ''}`;
  const refused = result.status !== 0 && /scenes must be a nonempty array|invalid_request/i.test(output);
  report(
    'render-matrix',
    refused ? 0 : 1,
    refused ? `PASS negative-render: refused invalid composition (exit ${result.status})\n${output}` : `FAIL negative-render: exit ${result.status}\n${output}`,
    refused ? '' : 'an empty scene list was not refused'
  );
}

function negativePin() {
  const facet = requireEnv('FACET_BIN', 'point it at the facet built from the candidate commit');
  let version = '24.18.0';
  try {
    const pins = fs.readFileSync(path.resolve('internal/components/pins.go'), 'utf8');
    const match = pins.match(/nodeVersion\s*=\s*"([^"]+)"/);
    if (match) version = match[1];
  } catch {
    // The control still runs; a different version simply means the file is
    // absent and the subject reports a missing download instead of a mismatch,
    // which the test below rejects.
  }
  const platform = {
    'linux-x64': 'linux-x64',
    'linux-arm64': 'linux-arm64',
    'darwin-x64': 'darwin-x64',
    'darwin-arm64': 'darwin-arm64',
    'win32-x64': 'win-x64',
    'win32-arm64': 'win-arm64',
  }[`${process.platform}-${process.arch}`];
  if (!platform) {
    report('render-matrix', 3, `UNPROVEN negative-pin: no Node pin for ${process.platform}/${process.arch}`, '');
  }
  const ext = process.platform === 'win32' ? '.zip' : '.tar.gz';
  const home = freshHome();
  const downloads = path.join(home, 'downloads');
  fs.mkdirSync(downloads, { recursive: true });
  fs.writeFileSync(path.join(downloads, `node-v${version}-${platform}${ext}`), 'not the pinned bytes\n');
  const result = run(facet, ['install', 'node', '--force', '--from', downloads, '--offline'], {
    env: { ...process.env, HOME: home, USERPROFILE: home, FACET_HOME: path.join(home, '.facet') },
  });
  const output = `${result.stdout ?? ''}${result.stderr ?? ''}`;
  const refused = result.status !== 0 && /pinned SHA-256|does not match/i.test(output);
  report(
    'render-matrix',
    refused ? 0 : 1,
    refused ? `PASS negative-pin: refused a mismatched component (exit ${result.status})\n${output}` : `FAIL negative-pin: exit ${result.status}\n${output}`,
    refused ? '' : 'a mismatched component pin was not refused'
  );
}

function negativeReview() {
  const facet = requireEnv('FACET_BIN', 'point it at the facet built from the candidate commit');
  const home = freshHome();
  const project = path.join(home, 'project');
  fs.mkdirSync(path.join(project, 'artifacts'), { recursive: true });
  const fake = path.join(project, 'artifacts', 'not-a-video.mp4');
  fs.writeFileSync(fake, 'this is not a video\n');
  fs.writeFileSync(
    path.join(project, 'artifacts', 'review.json'),
    JSON.stringify({ input: 'artifacts/not-a-video.mp4', profile: { width: 640, height: 360, fps: 30 }, samples: { type: 'uniform', count: 1 }, evidence_dir: 'review/frames' }, null, 2)
  );
  const result = run(facet, ['tools', 'run', 'output_review', '--input', 'artifacts/review.json'], {
    cwd: project,
    env: { ...process.env, HOME: home, USERPROFILE: home, FACET_HOME: path.join(home, '.facet') },
  });
  const output = `${result.stdout ?? ''}${result.stderr ?? ''}`;
  const refused = result.status !== 0 || /"review_status"\s*:\s*"fail"/.test(output);
  report(
    'render-matrix',
    refused ? 0 : 1,
    refused ? `PASS negative-review: refused bytes that are not a video (exit ${result.status})\n${output}` : `FAIL negative-review: exit ${result.status}\n${output}`,
    refused ? '' : 'output_review accepted a file that is not a video'
  );
}

switch (mode) {
  case 'positive':
    positive();
    break;
  case 'negative-render':
    negativeRender();
    break;
  case 'negative-pin':
    negativePin();
    break;
  case 'negative-review':
    negativeReview();
    break;
  default:
    report('render-matrix', 3, 'UNPROVEN render-matrix: pass --positive, --negative-render, --negative-pin or --negative-review', '');
}
