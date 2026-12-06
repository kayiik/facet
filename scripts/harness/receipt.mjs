/**
 * Shared receipt writer for the release-harness CLI subjects.
 *
 * The harness assertion kind `cli` reads exit code, stdout and stderr. Those
 * three are necessary but not sufficient for a render: a process can exit 0
 * without producing the file the promise is about. Each subject therefore
 * prints one machine-readable receipt that also names every artifact it was
 * asked to hash, so the sealed evidence carries the MP4 SHA-256 rather than a
 * claim that one existed.
 */
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';

export const MAX_CAPTURE = 64 * 1024;

export function sha256File(file) {
  return createHash('sha256').update(fs.readFileSync(file)).digest('hex');
}

export function artifactsFromEnv(value = process.env.FACET_ARTIFACTS) {
  if (!value) return [];
  return value
    .split(path.delimiter)
    .map((entry) => entry.trim())
    .filter(Boolean)
    .map((file) => {
      const resolved = path.resolve(file);
      if (!fs.existsSync(resolved)) return { path: resolved, present: false, sha256: null };
      return { path: resolved, present: true, sha256: sha256File(resolved), bytes: fs.statSync(resolved).size };
    });
}

export function emitReceipt({ subject, code, stdout = '', stderr = '', artifacts = [], extra = {} }) {
  const receipt = {
    receipt: 'facet-release-harness-subject',
    subject,
    exit_code: code,
    stdout_sha256: createHash('sha256').update(String(stdout)).digest('hex'),
    stderr_sha256: createHash('sha256').update(String(stderr)).digest('hex'),
    artifacts,
    ...extra,
    stdout: String(stdout).slice(-MAX_CAPTURE),
    stderr: String(stderr).slice(-MAX_CAPTURE),
  };
  process.stdout.write(`${JSON.stringify(receipt)}\n`);
  if (stderr) process.stderr.write(String(stderr).endsWith('\n') ? String(stderr) : `${stderr}\n`);
  process.exit(code);
}

/** Run a child without a shell, capturing both streams. */
export function capture(command, args, { env = process.env, cwd = process.cwd(), timeout = 600000 } = {}) {
  const result = spawnSync(command, args, {
    env,
    cwd,
    encoding: 'utf8',
    timeout,
    maxBuffer: 16 * 1024 * 1024,
  });
  if (result.error) {
    return { code: 127, stdout: '', stderr: `could not start ${command}: ${result.error.message}` };
  }
  return { code: result.status ?? 1, stdout: result.stdout ?? '', stderr: result.stderr ?? '' };
}

/** Resolve a required executable from the environment with a readable failure. */
export function requireEnv(name, hint) {
  const value = process.env[name];
  if (!value) {
    const error = new Error(`${name} is not set${hint ? `; ${hint}` : ''}`);
    error.code = 'SUBJECT_BINDING';
    throw error;
  }
  return value;
}
