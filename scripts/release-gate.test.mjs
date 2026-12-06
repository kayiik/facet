import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('..', import.meta.url));
const script = path.join(root, 'scripts', 'release-gate.mjs');

function run(args) {
  const result = spawnSync(process.execPath, [script, ...args], { encoding: 'utf8' });
  return { code: result.status, out: result.stdout.trim(), err: result.stderr.trim() };
}

test('PASS forwards as exit 0', () => {
  const result = run(['--status', 'PASS']);
  assert.equal(result.code, 0);
  assert.equal(result.out, 'PASS');
});

test('FAIL forwards as exit 1', () => {
  const result = run(['--exit', '1']);
  assert.equal(result.code, 1);
  assert.equal(result.out, 'FAIL');
});

test('UNPROVEN forwards as exit 2', () => {
  const result = run(['--status', 'unproven']);
  assert.equal(result.code, 2);
  assert.equal(result.out, 'UNPROVEN');
});

test('FAIL cannot be claimed as PASS', () => {
  const result = run(['--status', 'FAIL', '--claim', 'PASS']);
  assert.equal(result.code, 1);
  assert.match(result.err, /cannot be raised to PASS/);
});

test('UNPROVEN cannot be claimed as PASS', () => {
  const result = run(['--exit', '2', '--claim', 'PASS']);
  assert.equal(result.code, 2);
  assert.match(result.err, /cannot be raised to PASS/);
});

test('an unknown claim is refused rather than guessed', () => {
  const result = run(['--status', 'FAIL', '--claim', 'probably-fine']);
  assert.equal(result.code, 1);
  assert.match(result.err, /is not a status/);
});
