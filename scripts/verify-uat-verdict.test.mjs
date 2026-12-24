import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('..', import.meta.url));
const script = path.join(root, 'scripts', 'verify-uat-verdict.mjs');

function sha256(buffer) {
  return createHash('sha256').update(buffer).digest('hex');
}

function fixture({ verdict = 'ships-with-caveats' } = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'uat-verdict-'));
  const repo = path.join(dir, 'repo');
  const artifact = path.join(dir, 'artifact');
  const docs = path.join(dir, 'docs');
  fs.mkdirSync(repo);
  fs.mkdirSync(artifact);
  fs.mkdirSync(docs);
  fs.writeFileSync(path.join(repo, 'release.txt'), 'candidate\n');
  execFileSync('git', ['-C', repo, 'init', '-q']);
  execFileSync('git', ['-C', repo, '-c', 'user.name=T', '-c', 'user.email=t@example.invalid', 'add', '.']);
  execFileSync('git', ['-C', repo, '-c', 'user.name=T', '-c', 'user.email=t@example.invalid', 'commit', '-q', '-m', 'candidate']);
  const commit = execFileSync('git', ['-C', repo, 'rev-parse', 'HEAD'], { encoding: 'utf8' }).trim();

  fs.writeFileSync(path.join(artifact, 'facet-core.tar.gz'), 'artifact bytes\n');
  fs.writeFileSync(
    path.join(artifact, 'SHA256SUMS'),
    `${sha256(fs.readFileSync(path.join(artifact, 'facet-core.tar.gz')))}  facet-core.tar.gz\n`
  );
  const artifactSha = sha256(fs.readFileSync(path.join(artifact, 'SHA256SUMS')));

  const block = {
    version: '9.9.9',
    verdict,
    candidate: { commit, artifact_sha256: artifactSha },
    tester: { id: 'Independent Tester', is_author: false },
    date: '2026-12-06',
    fresh_home: true,
    journeys: Array.from({ length: 7 }, (_, i) => ({ id: String(i + 1), name: `Journey ${i + 1}`, result: 'pass' })),
    unbriefed_wrong_turns: [
      { turn: 'click the wrong control', observed: 'recovered with a hint' },
      { turn: 'open a bad path', observed: 'inline error' },
    ],
    real_agent_acceptance: { status: 'pass', prompt: 'Make a ten second film.', sealed_run: 'run-123' },
    sealed_run: { id: 'run-123', manifest_sha256: 'a'.repeat(64) },
    caveats: [],
    limits: ['no Windows host'],
  };
  fs.writeFileSync(path.join(docs, 'v9.9.9-uat.md'), `# Verdict\n\n\`\`\`uat-verdict\n${JSON.stringify(block, null, 2)}\n\`\`\`\n`);

  return {
    dir,
    repo,
    artifact,
    commit,
    block,
    uat: path.join(docs, 'v9.9.9-uat.md'),
    write(patch) {
      const next = { ...block, ...patch };
      fs.writeFileSync(path.join(docs, 'v9.9.9-uat.md'), `# Verdict\n\n\`\`\`uat-verdict\n${JSON.stringify(next, null, 2)}\n\`\`\`\n`);
      return next;
    },
  };
}

function run(args) {
  const result = spawnSync(process.execPath, [script, ...args], { encoding: 'utf8' });
  return { code: result.status, out: result.stdout, err: result.stderr };
}

function argsFor(f) {
  return ['--uat', f.uat, '--artifact', f.artifact, '--repo', f.repo, '--author', 'Change Author'];
}

test('a bound, non-author verdict passes', () => {
  const f = fixture();
  const result = run(argsFor(f));
  assert.equal(result.code, 0, result.out + result.err);
  assert.match(result.out, /"status": "PASS"/);
});

test('a malformed or missing verdict is a FAIL', () => {
  const f = fixture();
  fs.writeFileSync(f.uat, '# no block here\n');
  assert.equal(run(argsFor(f)).code, 1);
  fs.rmSync(f.uat);
  assert.equal(run(argsFor(f)).code, 1);
});

test('a do-not-ship verdict cannot be cited as acceptance', () => {
  const f = fixture();
  f.write({ verdict: 'do-not-ship' });
  assert.equal(run(argsFor(f)).code, 1);
});

test('a tampered artifact digest is a FAIL', () => {
  const f = fixture();
  fs.writeFileSync(path.join(f.artifact, 'facet-core.tar.gz'), 'changed bytes\n');
  const result = run(argsFor(f));
  assert.equal(result.code, 1, result.out);
  assert.match(result.out, /do not match SHA256SUMS/);
});

test('a candidate commit outside HEAD is a FAIL', () => {
  const f = fixture();
  f.write({ candidate: { ...f.block.candidate, commit: 'b'.repeat(40) } });
  assert.equal(run(argsFor(f)).code, 1);
});

test('a verdict naming its author is UNPROVEN', () => {
  const f = fixture();
  f.write({ tester: { id: 'Change Author', is_author: false } });
  const result = run(argsFor(f));
  assert.equal(result.code, 2, result.out);
  assert.match(result.out, /is the author/);
});

test('a self-declared author is UNPROVEN', () => {
  const f = fixture();
  f.write({ tester: { id: 'Independent Tester', is_author: true } });
  assert.equal(run(argsFor(f)).code, 2);
});

test('missing artifact or repository binding is UNPROVEN', () => {
  const f = fixture();
  assert.equal(run(['--uat', f.uat, '--repo', f.repo]).code, 2);
  assert.equal(run(['--uat', f.uat, '--artifact', f.artifact]).code, 2);
});

test('an unfinished real-agent acceptance is UNPROVEN', () => {
  const f = fixture();
  f.write({ real_agent_acceptance: { status: 'not_run', prompt: 'Make a film.', sealed_run: 'none' } });
  assert.equal(run(argsFor(f)).code, 2);
});

test('a verdict without an author identity is UNPROVEN, never PASS', () => {
  const f = fixture();
  const result = run(['--uat', f.uat, '--artifact', f.artifact, '--repo', f.repo]);
  assert.equal(result.code, 2, result.out);
  assert.match(result.out, /--author was not supplied/);
});

test('a committed authors list still catches an author Tester without --author', () => {
  const f = fixture();
  f.write({ authors: ['Independent Tester'], tester: { id: 'Independent Tester', is_author: false } });
  const result = run(['--uat', f.uat, '--artifact', f.artifact, '--repo', f.repo]);
  assert.equal(result.code, 2, result.out);
  assert.match(result.out, /is named as an author/);
});

test('two uat-verdict blocks are a FAIL', () => {
  const f = fixture();
  const first = fs.readFileSync(f.uat, 'utf8');
  fs.writeFileSync(f.uat, `${first}\n${first}`);
  const result = run(argsFor(f));
  assert.equal(result.code, 1, result.out);
  assert.match(result.out, /exactly one is required/);
});
