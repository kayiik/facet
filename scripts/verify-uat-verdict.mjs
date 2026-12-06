#!/usr/bin/env node
/**
 * Verify a human-pass UAT verdict before it can be cited as release evidence.
 *
 *     node scripts/verify-uat-verdict.mjs --uat docs/releases/v0.0.3-uat.md \
 *       --artifact DIR --repo DIR --author "Name" [--commit SHA]
 *
 * --author (or a committed `authors` list in the verdict) is required for a
 * PASS. Without an author identity the verifier cannot tell whether the Tester
 * is the person who made the change, so the result is UNPROVEN, never PASS.
 *
 * A verdict is a claim that a person who did not author the change ran the
 * shipped artifact in a fresh HOME and observed it. The document alone cannot
 * establish that, so this verifier binds the three things a reader would
 * otherwise have to trust:
 *
 *   1. the candidate source commit, against the repository HEAD;
 *   2. the artifact digest, against the release's own SHA256SUMS;
 *   3. the Tester identity, against the known author identity.
 *
 * Exit codes follow the release-harness convention, because an adapter that
 * reads them must not be able to improve them:
 *
 *   0  PASS     every binding held and the verdict is a shipping verdict
 *   1  FAIL     the document or the artifact contradicts itself
 *   2  UNPROVEN something needed to establish the claim was absent or unusable
 *
 * This script never edits a verdict, never downloads anything, and never calls
 * a model. It is deliberately offline: given files, it answers.
 */
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';

const EXIT = { PASS: 0, FAIL: 1, UNPROVEN: 2 };
const VERDICTS = new Set(['ship', 'ships-with-caveats', 'do-not-ship']);
const HEX40 = /^[0-9a-f]{40}$/;
const HEX64 = /^[0-9a-f]{64}$/;

function parseArgs(argv) {
  const flags = {};
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (!arg.startsWith('--')) throw new Error(`unexpected argument ${arg}`);
    const key = arg.slice(2);
    const value = argv[i + 1];
    if (value === undefined || value.startsWith('--')) {
      flags[key] = true;
    } else {
      flags[key] = value;
      i += 1;
    }
  }
  return flags;
}

function sha256(buffer) {
  return createHash('sha256').update(buffer).digest('hex');
}

/**
 * Pull the single ```uat-verdict fenced block out of a Markdown document.
 *
 * Exactly one block is required. A second block would let a reader and a tool
 * read different verdicts from the same file, so two is a FAIL, not "use the
 * first".
 */
function readBlock(markdown) {
  const matches = [...markdown.matchAll(/```uat-verdict[^\n]*\n([\s\S]*?)\n```/g)];
  if (matches.length === 0) throw new Error('no ```uat-verdict``` block found');
  if (matches.length > 1) throw new Error(`found ${matches.length} \`\`\`uat-verdict\`\`\` blocks; exactly one is required`);
  try {
    return JSON.parse(matches[0][1]);
  } catch (err) {
    throw new Error(`the uat-verdict block is not valid JSON: ${err.message}`);
  }
}

function isDate(value) {
  return typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value) && !Number.isNaN(Date.parse(value));
}

/**
 * Read SHA256SUMS and verify every listed file that is present.
 *
 * The verdict names one digest for the artifact. Which bytes that covers has to
 * be defined once, so it is the SHA256SUMS file itself: one short file that
 * names every archive. Hashing the folder would make the value depend on
 * directory order, and hashing one archive would ignore the others.
 */
function verifyArtifact(directory) {
  const sumsFile = path.join(directory, 'SHA256SUMS');
  if (!fs.existsSync(sumsFile)) throw new Error(`${sumsFile} does not exist`);
  const bytes = fs.readFileSync(sumsFile);
  const entries = bytes
    .toString('utf8')
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line) => {
      const [digest, name] = line.split(/\s+/, 2);
      return { digest, name };
    });
  if (entries.length === 0) throw new Error('SHA256SUMS is empty');
  const missing = [];
  const mismatched = [];
  for (const entry of entries) {
    if (!HEX64.test(entry.digest)) throw new Error(`SHA256SUMS has a malformed digest for ${entry.name}`);
    const file = path.join(directory, entry.name);
    if (!fs.existsSync(file)) {
      missing.push(entry.name);
      continue;
    }
    if (sha256(fs.readFileSync(file)) !== entry.digest) mismatched.push(entry.name);
  }
  return { artifact_sha256: sha256(bytes), entries: entries.length, missing, mismatched };
}

function git(repo, args) {
  return execFileSync('git', ['-C', repo, ...args], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim();
}

function verifyCommit(repo, commit) {
  try {
    git(repo, ['rev-parse', '--verify', `${commit}^{commit}`]);
  } catch {
    return { ok: false, reason: `candidate commit ${commit} is not in ${repo}` };
  }
  if (git(repo, ['rev-parse', 'HEAD']) === commit) return { ok: true, head: commit, relation: 'head' };
  try {
    git(repo, ['merge-base', '--is-ancestor', commit, 'HEAD']);
    return { ok: true, head: git(repo, ['rev-parse', 'HEAD']), relation: 'ancestor' };
  } catch {
    return { ok: false, reason: `candidate commit ${commit} is not an ancestor of HEAD` };
  }
}

function checkShape(block, version) {
  const problems = [];
  const unproven = [];

  if (block.version !== version) problems.push(`version is ${JSON.stringify(block.version)}, filename says ${version}`);
  if (!VERDICTS.has(block.verdict)) problems.push(`verdict ${JSON.stringify(block.verdict)} is not one of ${[...VERDICTS].join(', ')}`);
  if (!block.candidate || !HEX40.test(block.candidate.commit ?? '')) problems.push('candidate.commit is not a 40-character sha1');
  if (!block.candidate || !HEX64.test(block.candidate.artifact_sha256 ?? '')) problems.push('candidate.artifact_sha256 is not a 64-character sha256');

  if (!block.tester || typeof block.tester.id !== 'string' || !block.tester.id.trim()) {
    unproven.push('tester.id is absent, so authorship cannot be checked');
  } else if (block.tester.is_author !== false) {
    unproven.push('tester.is_author must be false; an author cannot be the non-author Tester');
  }

  if (!isDate(block.date)) problems.push('date must be YYYY-MM-DD');
  if (block.fresh_home !== true) problems.push('fresh_home must be true; the journey must start from an empty HOME');

  if (!Array.isArray(block.journeys) || block.journeys.length < 7 || block.journeys.length > 9) {
    problems.push('journeys must list 7 to 9 briefed app journeys');
  } else {
    for (const [i, journey] of block.journeys.entries()) {
      if (!journey || typeof journey.id !== 'string' || typeof journey.name !== 'string') problems.push(`journeys[${i}] needs id and name`);
      if (!['pass', 'fail'].includes(journey.result)) problems.push(`journeys[${i}].result must be pass or fail`);
    }
  }

  if (!Array.isArray(block.unbriefed_wrong_turns) || block.unbriefed_wrong_turns.length < 2) {
    problems.push('unbriefed_wrong_turns must record at least 2 unbriefed wrong turns');
  }

  const acceptance = block.real_agent_acceptance;
  if (!acceptance || typeof acceptance !== 'object') {
    unproven.push('real_agent_acceptance is absent');
  } else {
    if (typeof acceptance.prompt !== 'string' || !acceptance.prompt.trim()) problems.push('real_agent_acceptance.prompt is empty');
    if (typeof acceptance.sealed_run !== 'string' || !acceptance.sealed_run.trim()) problems.push('real_agent_acceptance.sealed_run is empty');
    if (acceptance.status === 'not_run') unproven.push('real_agent_acceptance.status is not_run');
    else if (!['pass', 'fail'].includes(acceptance.status)) problems.push('real_agent_acceptance.status must be pass, fail or not_run');
  }

  if (!block.sealed_run || typeof block.sealed_run.id !== 'string' || !block.sealed_run.id.trim()) {
    problems.push('sealed_run.id is missing');
  } else if (!HEX64.test(block.sealed_run.manifest_sha256 ?? '')) {
    problems.push('sealed_run.manifest_sha256 is not a 64-character sha256');
  }

  if (!Array.isArray(block.caveats)) problems.push('caveats must be an array (it may be empty)');
  if (!Array.isArray(block.limits)) problems.push('limits must be an array (it may be empty)');

  return { problems, unproven };
}

function main() {
  let flags;
  try {
    flags = parseArgs(process.argv.slice(2));
  } catch (err) {
    console.log(JSON.stringify({ status: 'UNPROVEN', reasons: [err.message] }));
    process.exit(EXIT.UNPROVEN);
  }

  const uatPath = flags.uat ? path.resolve(String(flags.uat)) : null;
  if (!uatPath) {
    console.log(JSON.stringify({ status: 'UNPROVEN', reasons: ['--uat is required'] }));
    process.exit(EXIT.UNPROVEN);
  }

  const version = path.basename(uatPath).replace(/-uat\.md$/, '').replace(/^v/, '');
  let block;
  try {
    block = readBlock(fs.readFileSync(uatPath, 'utf8'));
  } catch (err) {
    console.log(JSON.stringify({ status: 'FAIL', reasons: [err.message], uat: uatPath }));
    process.exit(EXIT.FAIL);
  }

  const { problems, unproven } = checkShape(block, version);

  if (block.verdict === 'do-not-ship') problems.push('the verdict is do-not-ship; it cannot be cited as release acceptance');
  for (const journey of block.journeys ?? []) {
    if (journey?.result === 'fail') problems.push(`journey ${journey.id} failed; the verdict must carry the caveat or refuse to ship`);
  }

  if (!flags.author) {
    unproven.push(
      '--author was not supplied and the verdict commits no authors list, so the Tester could not be compared with the author'
    );
  } else if (block.tester?.id) {
    const author = String(flags.author).trim().toLowerCase();
    const tester = String(block.tester.id).trim().toLowerCase();
    if (author && tester === author) unproven.push(`the Tester (${block.tester.id}) is the author (${flags.author})`);
  }
  if (block.tester?.id && Array.isArray(block.authors)) {
    const tester = String(block.tester.id).trim().toLowerCase();
    if (block.authors.some((name) => String(name).trim().toLowerCase() === tester)) {
      unproven.push(`the Tester (${block.tester.id}) is named as an author`);
    }
  }

  if (!flags.artifact) {
    unproven.push('--artifact was not supplied, so the artifact digest could not be checked');
  } else {
    try {
      const artifact = verifyArtifact(path.resolve(String(flags.artifact)));
      if (artifact.artifact_sha256 !== block.candidate.artifact_sha256) {
        problems.push(`artifact SHA-256 is ${artifact.artifact_sha256}, verdict says ${block.candidate.artifact_sha256}`);
      }
      if (artifact.missing.length) problems.push(`SHA256SUMS names missing files: ${artifact.missing.join(', ')}`);
      if (artifact.mismatched.length) problems.push(`files do not match SHA256SUMS: ${artifact.mismatched.join(', ')}`);
    } catch (err) {
      problems.push(`the artifact could not be read: ${err.message}`);
    }
  }

  if (!flags.repo) {
    unproven.push('--repo was not supplied, so the candidate commit could not be bound to HEAD');
  } else {
    const repo = path.resolve(String(flags.repo));
    const expected = flags.commit ? String(flags.commit) : block.candidate?.commit;
    if (flags.commit && flags.commit !== block.candidate?.commit) {
      problems.push(`--commit ${flags.commit} disagrees with candidate.commit ${block.candidate?.commit}`);
    }
    const commit = verifyCommit(repo, expected);
    if (!commit.ok) problems.push(commit.reason);
  }

  if (problems.length) {
    console.log(JSON.stringify({ status: 'FAIL', reasons: problems, uat: uatPath }, null, 2));
    process.exit(EXIT.FAIL);
  }
  if (unproven.length) {
    console.log(JSON.stringify({ status: 'UNPROVEN', reasons: unproven, uat: uatPath }, null, 2));
    process.exit(EXIT.UNPROVEN);
  }
  console.log(JSON.stringify({ status: 'PASS', uat: uatPath, candidate: block.candidate, tester: block.tester.id }, null, 2));
  process.exit(EXIT.PASS);
}

main();
