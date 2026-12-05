// Linux/Chromium Playwright smoke for the Facet App: start the built
// facet-app, load its window in Chromium and check the app shell renders.
//
// Run with `npm run test:app`. The App needs its parts: FACET_APP_KERNEL
// must name a compa-kernel binary (CI fetches Compa's release for this);
// FACET_APP_FACET may name a facet binary, otherwise one is built from
// this checkout; FACET_APP_BIN may name a facet-app binary, otherwise one
// is built from this checkout. No model is configured, so the window shows
// the model setup screen; the agent kernel is not needed for the smoke.
import assert from 'node:assert/strict';
import { spawn, execFileSync } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';

const root = fileURLToPath(new URL('../../', import.meta.url));

function build(product, out) {
  execFileSync('go', ['build', '-o', out, `./cmd/${product}`], {
    cwd: root, stdio: 'pipe', timeout: 300000,
  });
  return out;
}

function waitForWindow(child, stderr, timeoutMs = 60000) {
  let stdout = '';
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      reject(new Error(`facet-app printed no window address within ${timeoutMs}ms; stderr: ${stderr()}`));
    }, timeoutMs);
    child.stdout.on('data', (chunk) => {
      stdout += chunk;
      const match = stdout.match(/Its window: (http:\/\/\S+)/);
      if (match) {
        clearTimeout(timer);
        resolve(match[1]);
      }
    });
    child.on('exit', (code) => {
      clearTimeout(timer);
      reject(new Error(`facet-app exited with ${code} before printing its window address; output: ${stdout}; stderr: ${stderr()}`));
    });
    child.on('error', (err) => {
      clearTimeout(timer);
      reject(err);
    });
  });
}

test('the App window renders its shell in Chromium', { timeout: 180000 }, async (t) => {
  const kernel = process.env.FACET_APP_KERNEL;
  assert.ok(kernel, 'FACET_APP_KERNEL must name a compa-kernel binary (CI fetches Compa\'s release)');
  const scratch = await mkdtemp(join(tmpdir(), 'facet-app-smoke-'));
  t.after(async () => { await rm(scratch, { recursive: true, force: true }); });
  const dataDir = join(scratch, 'data');
  const facet = process.env.FACET_APP_FACET || build('facet', join(scratch, 'facet'));
  const appBin = process.env.FACET_APP_BIN || build('facet-app', join(scratch, 'facet-app'));

  let stderr = '';
  const child = spawn(appBin, ['--no-browser', '--data', dataDir], {
    env: { ...process.env, FACET_APP_FACET: facet, FACET_APP_KERNEL: kernel },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  child.stderr.on('data', (chunk) => { stderr += chunk; });
  t.after(() => {
    if (!child.killed) child.kill('SIGTERM');
  });
  const url = await waitForWindow(child, () => stderr);
  const token = new URL(url).hash.slice('#t='.length);
  assert.ok(token, 'the window address carries the run token');

  const browser = await chromium.launch();
  t.after(async () => { await browser.close(); });
  const page = await browser.newPage();
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err));

  await page.goto(url, { waitUntil: 'domcontentloaded' });
  assert.equal(await page.title(), 'Facet');
  assert.match(await page.locator('.brand').textContent(), /facet/);
  for (const view of ['conversation', 'projects', 'readiness']) {
    await assert.doesNotReject(page.locator(`nav a[data-view="${view}"]`).waitFor({ state: 'visible' }));
  }
  // No model is configured in the fresh data folder, so the setup screen shows.
  await page.locator('h1 >> text=Choose a model').waitFor({ state: 'visible' });

  const state = await page.request.get(new URL('/api/state', url).toString(), {
    headers: { 'X-Facet-Token': token },
  });
  assert.equal(state.status(), 200);
  const body = await state.json();
  assert.equal(body.model, '');
  assert.equal(typeof body.status, 'string');

  assert.deepEqual(pageErrors, [], 'the window page raised no script errors');
});
