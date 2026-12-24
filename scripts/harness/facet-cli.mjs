#!/usr/bin/env node
/**
 * A sealed `facet` CLI subject for release-harness.
 *
 * The binding names this file; assertion `expect.args` are appended and passed
 * to the built facet executable unchanged. The subject forwards the exit code,
 * so an assertion may deliberately expect a failure (a missing dependency, a
 * tampered pin) rather than only a happy path.
 *
 * FACET_BIN must point at the artifact built from the candidate commit. It is
 * never resolved from PATH: a developer's installed facet is a different
 * subject.
 */
import { capture, artifactsFromEnv, emitReceipt } from './receipt.mjs';

const bin = process.env.FACET_BIN;
if (!bin) {
  emitReceipt({
    subject: 'facet-cli',
    code: 3,
    stderr: 'FACET_BIN is not set; point it at the facet built from the candidate commit.',
  });
}

const args = process.argv.slice(2);
const result = capture(bin, args, { timeout: 600000 });
emitReceipt({
  subject: 'facet-cli',
  code: result.code,
  stdout: result.stdout,
  stderr: result.stderr,
  artifacts: artifactsFromEnv(),
  extra: { command: ['facet', ...args] },
});
