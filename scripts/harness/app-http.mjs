#!/usr/bin/env node
/**
 * A sealed HTTP-surface subject for the Facet App.
 *
 * The App listens on an ephemeral loopback port, so a release-harness `http`
 * assertion has no stable URL to bind before the run. This subject owns the
 * whole lifecycle instead: it starts the built `facet-app` in a fresh HOME,
 * performs the exact status probes the proposition names, records each one,
 * and then stops the process tree. The sealed evidence is one subject's
 * stdout, stderr, exit code and probe table.
 *
 * Probes (all against 127.0.0.1, with the App's own token):
 *   /api/state without a token                        401
 *   /api/state with the token in the query string     401
 *   /api/state with a wrong token                     401
 *   /api/events without a token                       401
 *   /api/state with the token                         200
 *   POST /api/model with a synthetic key              200
 *   /api/state after the key was stored               200 and no key in the body
 *   /api/state with a foreign Host                    421
 *   POST /api/projects with a foreign Origin          403
 *   POST /api/projects without a token                401
 *   POST /api/answer with an unknown id               404
 *   POST /api/send with "/approve all"                400
 */
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { emitReceipt, requireEnv } from './receipt.mjs';

const MODEL_KEY = 'facet-release-harness-model-key';
const TIMEOUT_MS = 90_000;
const KEEP_HOME = process.env.FACET_HARNESS_KEEP_HOME === '1';

function isolatedEnv(home) {
  const env = {};
  for (const [key, value] of Object.entries(process.env)) {
    if (/^(path|systemroot|windir|comspec|pathext|lang|lc_all)$/i.test(key)) env[key] = value;
  }
  return {
    ...env,
    HOME: home,
    USERPROFILE: home,
    APPDATA: path.join(home, 'roaming'),
    LOCALAPPDATA: path.join(home, 'local'),
    XDG_CONFIG_HOME: path.join(home, 'config'),
    XDG_DATA_HOME: path.join(home, 'data'),
    XDG_CACHE_HOME: path.join(home, 'cache'),
    XDG_STATE_HOME: path.join(home, 'state'),
    TEMP: path.join(home, 'tmp'),
    TMP: path.join(home, 'tmp'),
    ...(process.env.FACET_APP_KERNEL ? { FACET_APP_KERNEL: process.env.FACET_APP_KERNEL } : {}),
    ...(process.env.FACET_APP_FACET ? { FACET_APP_FACET: process.env.FACET_APP_FACET } : {}),
  };
}

function request(base, { method = 'GET', path: route = '/', token, headers = {}, body }) {
  const url = new URL(base);
  return new Promise((resolve, reject) => {
    const req = http.request(
      {
        hostname: url.hostname,
        port: url.port,
        method,
        path: route,
        headers: {
          ...(body ? { 'Content-Type': 'application/json' } : {}),
          ...(token ? { 'X-Facet-Token': token } : {}),
          ...headers,
        },
        timeout: 20_000,
      },
      (res) => {
        let text = '';
        res.setEncoding('utf8');
        res.on('data', (chunk) => {
          text += chunk;
        });
        res.on('end', () => resolve({ status: res.statusCode, body: text }));
      }
    );
    req.on('timeout', () => req.destroy(new Error('request timed out')));
    req.on('error', reject);
    if (body) req.write(JSON.stringify(body));
    req.end();
  });
}

function listen(server) {
  return new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => resolve(server.address().port));
  });
}

function stop(child) {
  if (!child || child.exitCode !== null) return Promise.resolve();
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, 5000);
    child.once('exit', () => {
      clearTimeout(timer);
      resolve();
    });
    if (process.platform === 'win32') child.kill('SIGKILL');
    else {
      try {
        process.kill(-child.pid, 'SIGTERM');
      } catch {
        child.kill('SIGTERM');
      }
    }
  });
}

function waitForUrl(child) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(
      () => reject(new Error('the App did not print its window address within 90 seconds')),
      TIMEOUT_MS
    );
    let output = '';
    const onData = (chunk) => {
      output = (output + chunk).slice(-20_000);
      const match = output.match(/http:\/\/127\.0\.0\.1:(\d+)\/#t=([^\s]+)/);
      if (match) {
        clearTimeout(timer);
        resolve({ base: `http://127.0.0.1:${match[1]}`, token: match[2], log: () => output });
      }
    };
    child.stdout.on('data', onData);
    child.stderr.on('data', onData);
    child.once('error', (err) => {
      clearTimeout(timer);
      reject(err);
    });
    child.once('exit', (code) => {
      clearTimeout(timer);
      reject(new Error(`the App exited (${code}) before becoming available:\n${output.slice(-4000)}`));
    });
  });
}

function kernelLog(data) {
  try {
    return fs.readFileSync(path.join(data, 'logs', 'kernel.log'), 'utf8').slice(-8000);
  } catch {
    return '';
  }
}

async function main() {
  const app = requireEnv('FACET_APP_BINARY', 'point it at the facet-app built from the candidate commit');
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'facet-harness-app-'));
  const data = path.join(home, 'data');
  fs.mkdirSync(data, { recursive: true });
  const env = isolatedEnv(home);
  const child = spawn(app, ['--no-browser', '--data', data], {
    env,
    detached: process.platform !== 'win32',
    stdio: ['ignore', 'pipe', 'pipe'],
  });

  let mock = null;
  let appLog = () => '';
  let outcome = { code: 2, stdout: '', stderr: 'the App did not start', extra: {} };
  const probes = [];

  try {
    const started = await waitForUrl(child);
    appLog = started.log;

    mock = http.createServer((req, res) => {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ data: [{ id: 'scripted' }], choices: [] }));
    });
    const mockPort = await listen(mock);

    const check = async (name, spec, expected) => {
      const result = await request(started.base, spec);
      const bodySecretFree = !spec.forbid || !String(result.body).includes(spec.forbid);
      const passed = result.status === expected && bodySecretFree;
      probes.push({
        name,
        expected,
        observed: result.status,
        body_secret_free: bodySecretFree,
        passed,
        ...(passed ? {} : { detail: String(result.body).slice(0, 2000) }),
      });
      return { ...result, passed };
    };

    const waitForReady = async () => {
      const deadline = Date.now() + 60_000;
      while (Date.now() < deadline) {
        const state = await request(started.base, { path: '/api/state', token: started.token });
        try {
          if (JSON.parse(state.body).status === 'ready') return true;
        } catch {
          // Not JSON yet; keep waiting.
        }
        await new Promise((resolve) => setTimeout(resolve, 500));
      }
      return false;
    };

    await waitForReady();
    await check('state-without-token', { path: '/api/state' }, 401);
    await check('state-query-token', { path: `/api/state?t=${encodeURIComponent(started.token)}` }, 401);
    await check('state-wrong-token', { path: '/api/state', token: 'not-the-token' }, 401);
    await check('events-without-token', { path: '/api/events' }, 401);
    await check('state-with-token', { path: '/api/state', token: started.token }, 200);
    await check(
      'store-model',
      {
        method: 'POST',
        path: '/api/model',
        token: started.token,
        body: { endpoint: `http://127.0.0.1:${mockPort}/v1`, model: 'scripted', api_key: MODEL_KEY },
      },
      200
    );
    await check('state-hides-model-key', { path: '/api/state', token: started.token, forbid: MODEL_KEY }, 200);
    await check(
      'state-foreign-host',
      { path: '/api/state', token: started.token, headers: { Host: 'not-facet.invalid' } },
      421
    );
    await check(
      'project-foreign-origin',
      {
        method: 'POST',
        path: '/api/projects',
        token: started.token,
        headers: { Origin: 'https://not-facet.invalid' },
        body: { name: 'Unwanted' },
      },
      403
    );
    await check('project-without-token', { method: 'POST', path: '/api/projects', body: { name: 'Unwanted' } }, 401);
    await check(
      'answer-unknown-id',
      { method: 'POST', path: '/api/answer', token: started.token, body: { id: 'no-such-approval', approve: true } },
      404
    );
    await check(
      'send-bulk-approve',
      { method: 'POST', path: '/api/send', token: started.token, body: { text: '/approve all' } },
      400
    );

    const failed = probes.filter((probe) => !probe.passed);
    outcome = {
      code: failed.length === 0 ? 0 : 1,
      stdout: probes
        .map((probe) => `${probe.passed ? 'PASS' : 'FAIL'} ${probe.name}: ${probe.observed} (expected ${probe.expected})`)
        .join('\n'),
      stderr: failed.map((probe) => `${probe.name} observed ${probe.observed}`).join('\n'),
      extra: { probes },
    };
  } catch (err) {
    outcome = {
      code: 2,
      stdout: probes
        .map((probe) => `${probe.passed ? 'PASS' : 'FAIL'} ${probe.name}: ${probe.observed} (expected ${probe.expected})`)
        .join('\n'),
      stderr: err.message,
      extra: { probes },
    };
  }

  await stop(child);
  if (mock) await new Promise((resolve) => mock.close(resolve));
  const logs = { app_log: appLog().slice(-8000), kernel_log: kernelLog(data) };
  if (KEEP_HOME) process.stderr.write(`kept ${home}\n`);
  else fs.rmSync(home, { recursive: true, force: true });

  emitReceipt({
    subject: 'facet-app-http-security',
    code: outcome.code,
    stdout: outcome.stdout,
    stderr: outcome.stderr,
    extra: { ...outcome.extra, ...logs },
  });
}

main();
