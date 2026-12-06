#!/usr/bin/env node
/**
 * Sealed wrappers around the repository's existing test suites.
 *
 * The release-harness cannot start a browser, build a Go binary or run Docker;
 * its `cli` subject is one process. These wrappers are that process: they run
 * the suite that already exists and forward stdout, stderr and exit code.
 *
 *   --suite cli        tests/cli (the bundled CLI contract)
 *   --suite app-smoke  tests/app/smoke.spec.mjs against FACET_APP_BINARY
 *   --suite uat        scripts/uat.py against FACET_RELEASE_DIR (Docker)
 *
 * Exit 3 means UNPROVEN: the host cannot run the suite at all (no Docker, no
 * Playwright, no built binary). That is deliberately not exit 1: a missing
 * harness is not a broken product, and it must never be reported as a pass.
 */
import { spawnSync } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { capture, emitReceipt } from './receipt.mjs';

const args = process.argv.slice(2);
const suite = args[args.indexOf('--suite') + 1];
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

function emit(code, stdout, stderr, extra = {}) {
  emitReceipt({ subject: `suite:${suite || 'unknown'}`, code, stdout, stderr, extra });
}

function available(command, argv = ['--version']) {
  const result = spawnSync(command, argv, { encoding: 'utf8', timeout: 30_000 });
  return result.status === 0;
}

function env(name) {
  return process.env[name] ?? '';
}

switch (suite) {
  case 'cli': {
    const result = capture(process.platform === 'win32' ? 'npm.cmd' : 'npm', ['run', 'test:cli'], {
      cwd: root,
      timeout: 600000,
    });
    emit(result.code, result.stdout, result.stderr, { suite, command: 'npm run test:cli' });
    break;
  }
  case 'app-smoke': {
    const binary = env('FACET_APP_BINARY');
    if (!binary) {
      emit(3, 'UNPROVEN suite:app-smoke: FACET_APP_BINARY is not set; point it at the facet-app built from the candidate commit', '');
      break;
    }
    const result = capture(
      process.platform === 'win32' ? 'npx.cmd' : 'npx',
      ['playwright', 'test', 'tests/app/smoke.spec.mjs'],
      {
        cwd: root,
        env: { ...process.env, FACET_APP_BINARY: binary },
        timeout: 900000,
      }
    );
    emit(result.code, result.stdout, result.stderr, {
      suite,
      command: 'npx playwright test tests/app/smoke.spec.mjs',
    });
    break;
  }
  case 'uat': {
    const release = env('FACET_RELEASE_DIR');
    if (!release) {
      emit(3, 'UNPROVEN suite:uat: FACET_RELEASE_DIR is not set; point it at the release folder built from the candidate commit', '');
      break;
    }
    if (!available('docker', ['version', '--format', '{{.Server.Version}}'])) {
      emit(3, 'UNPROVEN suite:uat: Docker is not available on this host; the offline container journey cannot run', '');
      break;
    }
    const result = capture(process.platform === 'win32' ? 'python' : 'python3', ['scripts/uat.py', '--release', release], {
      cwd: root,
      timeout: 1800000,
    });
    emit(result.code, result.stdout, result.stderr, { suite, command: 'python3 scripts/uat.py', release });
    break;
  }
  default:
    emit(3, 'UNPROVEN suite: pass --suite cli, --suite app-smoke or --suite uat', '');
}
