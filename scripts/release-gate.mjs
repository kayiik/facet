#!/usr/bin/env node
/**
 * The one adapter every caller uses to read a certification result.
 *
 * The invariant this file exists to make mechanical: FAIL and UNPROVEN may
 * never become PASS. A wrapper, an agent, or a CI step may report a result, but
 * it may not improve one. Given a result it forwards it unchanged, and it
 * refuses a claim that disagrees with the result it was given.
 *
 *     node scripts/release-gate.mjs --status FAIL
 *     node scripts/release-gate.mjs --exit 2 --claim PASS
 *
 * Exit codes are the release-harness codes:
 *
 *   0 PASS  the promise held
 *   1 FAIL  the subject broke an accepted promise
 *   2 UNPROVEN  nothing could be established
 *
 * There is no third way to reach 0: a claim of PASS with any other status exits
 * with the status it was given, after printing why the claim was refused.
 */

const CODES = { PASS: 0, FAIL: 1, UNPROVEN: 2 };
const FROM_CODE = { 0: 'PASS', 1: 'FAIL', 2: 'UNPROVEN' };
const ALIASES = { pass: 'PASS', fail: 'FAIL', unproven: 'UNPROVEN', 'not-proven': 'UNPROVEN' };

function parse(argv) {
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

function normaliseStatus(text) {
  const key = String(text).trim();
  if (CODES[key] !== undefined) return key;
  return ALIASES[key.toLowerCase()] ?? null;
}

function main() {
  let flags;
  try {
    flags = parse(process.argv.slice(2));
  } catch (err) {
    console.error(`release-gate: ${err.message}`);
    process.exit(2);
  }

  let status = null;
  if (flags.status && flags.status !== true) status = normaliseStatus(flags.status);
  if (flags.exit !== undefined && flags.exit !== true) {
    const code = Number(flags.exit);
    if (!Number.isInteger(code) || FROM_CODE[code] === undefined) {
      console.error(`release-gate: ${flags.exit} is not a release-harness exit code (0, 1 or 2)`);
      process.exit(2);
    }
    status = FROM_CODE[code];
  }
  if (!status) {
    console.error('release-gate: pass --status PASS|FAIL|UNPROVEN or --exit 0|1|2');
    process.exit(2);
  }

  if (flags.claim && flags.claim !== true) {
    const claim = normaliseStatus(flags.claim);
    if (!claim) {
      console.error(`release-gate: ${flags.claim} is not a status`);
      process.exit(status === 'PASS' ? 0 : CODES[status]);
    }
    if (claim !== status) {
      console.error(
        `release-gate: refused to report ${claim} when the result is ${status}. ` +
          'A FAIL or UNPROVEN result cannot be raised to PASS by this adapter.'
      );
      process.exit(CODES[status]);
    }
  }

  process.stdout.write(`${status}\n`);
  process.exit(CODES[status]);
}

main();
