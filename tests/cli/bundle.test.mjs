import assert from 'node:assert/strict';
import { execFileSync, spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import test, { before, after } from 'node:test';
import { withMcpTools } from '../../scripts/uat-wiring.mjs';
import { renderRequest } from '../../scripts/uat-journey.mjs';

// Use the OS canonical path so Windows short temp paths match os.Executable().
const root = fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(), 'facet-cli-')));
const bin = path.join(root, 'runtime', 'bin');
const exe = path.join(bin, process.platform === 'win32' ? 'facet.exe' : 'facet');
const claudeBin = path.join(root, 'claude-bin');
const repo = fileURLToPath(new URL('../../', import.meta.url));

before(() => {
  fs.mkdirSync(bin, { recursive: true });
  fs.mkdirSync(claudeBin);
  const claude = path.join(claudeBin, process.platform === 'win32' ? 'claude.exe' : 'claude');
  execFileSync('go', ['build', '-buildvcs=false', '-o', claude, './tests/cli/testdata/claude.go'], { cwd: repo, stdio: 'inherit' });
  execFileSync('go', ['build', '-buildvcs=false', '-o', exe, './cmd/facet'], { cwd: repo, stdio: 'inherit' });
});
after(() => fs.rmSync(root, { recursive: true, force: true }));

function fixture() {
  const home = fs.mkdtempSync(path.join(root, 'home-'));
  const cwd = path.join(home, 'project');
  fs.mkdirSync(cwd);
  const env = {
    HOME: home, USERPROFILE: home, PATH: bin, TMPDIR: home, TMP: home, TEMP: home,
    XDG_CONFIG_HOME: path.join(home, '.config'), APPDATA: path.join(home, 'Roaming'),
    LOCALAPPDATA: path.join(home, 'Local'),
  };
  for (const name of ['SystemRoot', 'ComSpec', 'PATHEXT']) {
    if (process.env[name]) env[name] = process.env[name];
  }
  function run(args, expected = 0, input) {
    const { error, stdout, stderr, status } = spawnSync(exe, args, { cwd, env, input, encoding: 'utf8', timeout: 15000 });
    if (error) throw error;
    assert.equal(status, expected, [args.join(' '), stderr, stdout].join('\n'));
    return { stdout, stderr };
  }
  function result(args, operation) {
    const { stdout, stderr } = run(args);
    assert.equal(stderr, '');
    const json = JSON.parse(stdout);
    assert.equal(json.ok, true);
    assert.equal(json.operation, operation);
    return json.result;
  }
  return { home, cwd, env, run, result };
}

test('discovery and dependency diagnostics from a clean installation', () => {
  const { run, result } = fixture();
  assert.match(run(['--help']).stdout, /Usage:[\s\S]*facet <command>/);
  assert.match(run(['version']).stdout.trim(), /^facet v?\d+\.\d+\.\d+/);
  const voice = result(['capabilities'], 'capabilities').capabilities.find(row => row.capability === 'voice');
  const piper = voice.tools.find(row => row.tool === 'piper_tts');
  assert.equal(piper.configured, false);
  assert.equal(piper.install, 'facet install piper');
  assert.ok(result(['pipelines', 'list'], 'pipelines_list').pipelines.some(p => p.name === 'animated-explainer'));
  assert.ok(result(['guidance'], 'guidance').files.includes('skills/facet/SKILL.md'));
  const components = run(['components']).stdout;
  assert.match(components, /^remotion\s+missing/m);
  const report = result(['components', '--json'], 'components');
  const missing = report.components.filter(component => component.state === 'missing').map(component => component.id);
  assert.ok(missing.includes('remotion') && missing.includes('piper'));
  assert.ok(components.split(/\r?\n/).includes('Install what is missing with: facet install ' + missing.join(' ')));
  const doctor = run(['doctor']).stdout;
  assert.match(doctor, /Remotion Composer\s+: Not found/);
  assert.match(doctor, /No wirings recorded.*facet wire/);
  assert.match(doctor, /Edge-TTS.*service reachability not tested/);
});

test('invalid commands, flags, inputs and composer pins explain the failure', () => {
  const { run, cwd, env } = fixture();
  assert.match(run(['invalid-command'], 1).stderr, /Unknown command.*invalid-command.*facet help/);
  assert.match(run(['doctor', '--invalid-flag'], 2).stderr, /flag provided but not defined.*invalid-flag/);
  const missing = JSON.parse(run(['tools', 'run', 'media_probe', '--input', 'missing.json'], 1).stdout);
  assert.equal(missing.error.code, 'input_not_found');
  assert.match(missing.error.details.path, /missing\.json$/);
  env.FACET_REMOTION_COMPOSER = path.join(cwd, 'nonexistent');
  fs.writeFileSync(path.join(cwd, 'props.json'), JSON.stringify({ ...renderRequest, audio_path: undefined, output: 'out.mp4' }));
  const failed = JSON.parse(run(['tools', 'run', 'video_compose', '--input', 'props.json'], 1).stdout);
  assert.equal(failed.ok, false);
  assert.equal(failed.error.code, 'dependency_missing');
  assert.match(JSON.stringify(failed.error), /FACET_REMOTION_COMPOSER|nonexistent/);
  assert.equal(fs.existsSync(path.join(cwd, 'out.mp4')), false);
});

test('MCP advertises the CLI tool registry and handles real calls', async () => {
  const { cwd, env, result } = fixture();
  const expected = result(['tools', 'list'], 'list').tools.map(t => t.name);
  expected.push('tools_list', 'describe', 'estimate', 'capabilities', 'pipelines_list', 'pipeline_describe', 'guidance');
  await withMcpTools(exe, ['mcp'], { cwd, env }, async ({ initialized, tools, request }) => {
    assert.equal(initialized.protocolVersion, '2025-06-18');
    assert.equal(initialized.serverInfo.name, 'facet');
    assert.deepEqual(tools.map(t => t.name).sort(), expected.sort());
    for (const { name, inputSchema } of tools) {
      assert.equal(inputSchema.type, 'object', name);
      for (const key of inputSchema.required ?? []) assert.ok(Object.hasOwn(inputSchema.properties, key), name);
    }
    const response = await request('tools/call', { name: 'guidance', arguments: {} });
    assert.ok(!response.isError);
    assert.ok(JSON.parse(response.content[0].text).result.files.includes('skills/facet/SKILL.md'));
    const missing = await request('tools/call', { name: 'describe', arguments: {} });
    assert.equal(missing.isError, true);
    assert.match(missing.content[0].text, /tool|required|invalid/i);
  });
});

const read = file => fs.readFileSync(file, 'utf8');
const json = file => JSON.parse(read(file));

// A loopback recipe registry in its own process (see
// testdata/mock-registry.mjs): the committed pack fixture plus an index.json
// built around it, so the recipes tests never reach a network.
function mockRecipeRegistry() {
  return new Promise((resolve, reject) => {
    const child = spawn(process.execPath, [
      path.join(repo, 'tests/cli/testdata/mock-registry.mjs'),
      path.join(repo, 'tests/cli/testdata/launch-kinetic-0.2.0.zip'),
    ], { stdio: ['ignore', 'pipe', 'inherit'] });
    let out = '';
    child.stdout.on('data', chunk => {
      out += chunk;
      const match = out.match(/READY (\d+)/);
      if (match) {
        resolve({
          url: `http://127.0.0.1:${match[1]}/index.json`,
          close: () => { child.kill('SIGTERM'); },
        });
      }
    });
    child.on('error', reject);
  });
}

test('recipes search, info, install, verify and remove against a local registry', async () => {
  const { home, run } = fixture();
  const registry = await mockRecipeRegistry();
  try {
    const flag = ['--registry', registry.url];
    assert.match(run(['recipes', 'list']).stdout, /No recipe packs installed/);
    const search = run(['recipes', 'search', ...flag, '--json', 'kinetic']);
    assert.equal(search.stderr, '');
    const found = JSON.parse(search.stdout);
    assert.equal(found.ok, true);
    assert.equal(found.operation, 'recipes_search');
    assert.equal(found.result.count, 1);
    assert.equal(found.result.recipes[0].id, 'kinetic-title');
    assert.match(run(['recipes', 'search', ...flag, 'kinetic']).stdout, /kinetic-title/);
    const info = run(['recipes', 'info', ...flag, '--json', 'kinetic-title']);
    assert.equal(info.stderr, '');
    assert.equal(JSON.parse(info.stdout).result.recipe.id, 'kinetic-title');
    const installed = run(['recipes', 'install', ...flag, 'launch-kinetic']);
    assert.equal(installed.stderr, '');
    assert.match(installed.stdout, /Installed launch-kinetic 0\.2\.0/);
    assert.ok(fs.existsSync(path.join(home, '.facet', 'recipes', 'launch-kinetic@0.2.0', 'kinetic-title', 'recipe.json')));
    assert.match(run(['recipes', 'verify', 'launch-kinetic']).stdout, /verifies/);
    assert.match(run(['recipes', 'list']).stdout, /launch-kinetic/);
    assert.match(run(['recipes', 'remove', 'launch-kinetic']).stdout, /Removed/);
    assert.equal(fs.existsSync(path.join(home, '.facet', 'recipes', 'launch-kinetic@0.2.0')), false);
  } finally {
    await registry.close();
  }
});

test('MCP recipe_search and recipe_describe call the registry', async () => {
  const { cwd, env } = fixture();
  const registry = await mockRecipeRegistry();
  env.FACET_RECIPES_REGISTRY_URL = registry.url;
  try {
    await withMcpTools(exe, ['mcp'], { cwd, env }, async ({ tools, request }) => {
      for (const name of ['recipe_search', 'recipe_describe', 'recipe_install']) {
        assert.ok(tools.some(t => t.name === name), `${name} is not advertised`);
      }
      const search = tools.find(t => t.name === 'recipe_search');
      assert.equal(search.annotations.openWorldHint, true);
      assert.equal(search._meta.facet.may_charge, false);
      const found = await request('tools/call', { name: 'recipe_search', arguments: { query: 'kinetic' } });
      assert.ok(!found.isError);
      const searchResult = JSON.parse(found.content[0].text).result;
      assert.equal(searchResult.count, 1);
      assert.equal(searchResult.recipes[0].id, 'kinetic-title');
      const described = await request('tools/call', { name: 'recipe_describe', arguments: { id: 'kinetic-title' } });
      assert.ok(!described.isError);
      const describeResult = JSON.parse(described.content[0].text).result;
      assert.equal(describeResult.kind, 'recipe');
      assert.equal(describeResult.contract, 'hyperframes');
      const missing = await request('tools/call', { name: 'recipe_describe', arguments: { id: 'no-such-recipe' } });
      assert.equal(missing.isError, true);
    });
  } finally {
    await registry.close();
  }
});

for (const scope of ['user', 'project']) {
  test(`wire at ${scope} scope installs skills, agents, MCP registrations and approval rules`, () => {
    const { home, cwd, env, run, result } = fixture();
    const user = scope === 'user';
    const base = user ? home : cwd;
    env.PATH += path.delimiter + claudeBin;
    const paid = result(['tools', 'list'], 'list').tools.filter(t => t.may_charge).map(t => t.name);
    assert.ok(paid.includes('sora_video'));
    const compa = path.join(home, '.compa');
    const workspace = path.join(compa, 'workspace');
    fs.mkdirSync(workspace, { recursive: true });
    fs.writeFileSync(path.join(compa, 'config.json'), JSON.stringify({
      agents: { defaults: { workspace } }, build_info: { version: '0.0.1' },
      tools: { approval: { default: 'allow', rules: [] }, mcp: { enabled: false } },
    }, null, 2));

    const targets = ['claude', 'codex', 'copilot', 'opencode'];
    if (user) targets.push('compa');
    else assert.match(run(['wire', 'compa', '--scope', scope], 2).stderr, /user scope only/);
    const openRoot = path.join(base, user ? '.config/opencode' : '.opencode');
    const copilotRoot = path.join(base, user ? '.copilot' : '.github');
    const skills = [path.join(base, '.claude'), path.join(base, user ? '.codex' : '.agents'), copilotRoot, openRoot];
    if (user) skills.push(workspace);
    const claudeConfig = path.join(base, user ? '.claude.json' : '.mcp.json');
    const codexConfig = path.join(base, '.codex/config.toml');
    const copilotConfig = path.join(copilotRoot, user ? 'mcp-config.json' : 'mcp.json');
    const openConfig = path.join(user ? openRoot : cwd, 'opencode.json');
    const claudeSettings = path.join(base, '.claude/settings.json');
    const files = [claudeConfig, claudeSettings, codexConfig, copilotConfig, openConfig,
      ...skills.map(dir => path.join(dir, 'skills/facet/SKILL.md')),
      path.join(openRoot, 'agents/facet.md'), path.join(copilotRoot, 'agents/facet.agent.md'),
      path.join(base, '.claude/agents/facet-critic.md')];
    if (user) files.push(path.join(compa, 'config.json'));

    const wire = () => {
      for (const target of targets) run(['wire', target, '--scope', scope]);
    };
    wire();
    const first = files.map(read);
    assert.ok(first.every(content => content.trim().length > 0));
    for (const file of [claudeConfig, copilotConfig]) {
      assert.equal(json(file).mcpServers.facet.command, exe);
      assert.deepEqual(json(file).mcpServers.facet.args, ['mcp']);
    }
    const toml = read(codexConfig);
    assert.ok(toml.includes('command = ' + JSON.stringify(exe)));
    assert.match(toml, /args = \["mcp"\]/);
    const oc = json(openConfig);
    assert.deepEqual(oc.mcp.servers.facet.command, [exe, 'mcp']);
    const ask = json(claudeSettings).permissions.ask;
    for (const name of paid) {
      assert.ok(ask.includes('mcp__facet__' + name));
      assert.ok(ask.includes('Bash(facet tools run ' + name + ' *)'));
      assert.ok(oc.permissions.some(rule => rule.action === 'facet_' + name && rule.resource === '*' && rule.effect === 'ask'));
      assert.ok(toml.includes('[mcp_servers.facet.tools.' + name + ']\napproval_mode = "prompt"'));
    }
    if (user) {
      const { tools } = json(path.join(compa, 'config.json'));
      assert.equal(tools.mcp.servers.facet.command, exe);
      assert.deepEqual(tools.mcp.servers.facet.args, ['mcp']);
      for (const name of paid) assert.ok(tools.approval.rules.some(r =>
        r.tool === 'mcp_facet_' + name && r.source === 'mcp:facet' && r.action === 'ask'));
    }
    const event = { hook_event_name: 'PreToolUse', tool_name: 'mcp__facet__sora_video', tool_input: {} };
    const decision = JSON.parse(run(['hook', 'claude'], 0, JSON.stringify(event)).stdout);
    assert.equal(decision.hookSpecificOutput.permissionDecision, 'ask');
    wire();
    assert.deepEqual(files.map(read), first);
  });
}

test('procedural foley produces a playable PCM WAV from a clean CLI install', () => {
  const {env, cwd, result} = fixture();
  env.PATH = path.dirname(process.execPath);
  const output = path.join(cwd, 'click.wav');
  const r = result(['tools', 'run', 'sfx_generate', '--input', JSON.stringify({kind:'click', duration_seconds:0.2, output_path:output})], 'run');
  assert.equal(r.output, output);
  const wav = fs.readFileSync(output);
  assert.equal(wav.toString('ascii',0,4),'RIFF');
  assert.equal(wav.toString('ascii',8,12),'WAVE');
  assert.equal(wav.readUInt32LE(24),44100);
  assert.equal(wav.readUInt32LE(40),44100*2*0.2);
  assert.equal(wav.length, 44+wav.readUInt32LE(40));
});

test('reference analysis emits a JSON brief and PNG contact sheet', t => {
  if (['ffmpeg','ffprobe'].some(tool=>spawnSync(tool,['-version']).status!==0)) return t.skip('FFmpeg and ffprobe required');
  const {env, cwd, result} = fixture();
  env.PATH = process.env.PATH;
  const input=path.join(cwd,'reference.mp4');
  execFileSync('ffmpeg',['-nostdin','-v','error','-f','lavfi','-i','color=black:s=80x48:r=10:d=1','-f','lavfi','-i','color=white:s=80x48:r=10:d=1','-filter_complex','[0:v][1:v]concat=n=2:v=1:a=0','-c:v','mpeg4',input]);
  const r=result(['tools','run','reference_analyze','--input',JSON.stringify({input,output_dir:cwd})],'run');
  const brief=JSON.parse(fs.readFileSync(r.output));
  assert.equal(brief.width,80);
  assert.equal(brief.height,48);
  assert.ok(brief.scene_cuts.some(t=>Math.abs(t-1)<0.11));
  assert.ok(Math.abs(brief.average_shot_seconds-1)<0.11);
  assert.deepEqual(brief.beat_grid.onsets,[]);
  assert.ok(brief.motion_intensity.some(frame=>frame.intensity>0));
  assert.ok(brief.dominant_palette.length>=2);
  assert.ok(brief.caption_safe_band.top < brief.caption_safe_band.bottom);
  assert.equal(fs.readFileSync(path.join(cwd,'contact-sheet.png')).subarray(0,8).toString('hex'),'89504e470d0a1a0a');
});

test('output_review returns structured pass and fail for objective delivery checks', { timeout: 30000 }, t => {
  for (const binary of ['ffmpeg', 'ffprobe']) {
    if (spawnSync(binary, ['-version']).status !== 0) {
      t.skip(binary + ' is required');
      return;
    }
  }
  const { cwd, env, run } = fixture();
  env.PATH += path.delimiter + process.env.PATH;
  const input = path.join(cwd, 'review.mp4');
  execFileSync('ffmpeg', [
    '-v', 'error', '-f', 'lavfi', '-i', 'testsrc2=s=144x256:r=20:d=3',
    '-f', 'lavfi', '-i', 'sine=d=3', '-c:v', 'libx264', '-threads', '1',
    '-pix_fmt', 'yuv420p', '-c:a', 'aac', input,
  ]);
  const request = path.join(cwd, 'review.json');
  const block = { text: 'read this title', start_sec: 0, end_sec: 1, x: 16, y: 48, width: 80, height: 20, font_size_px: 12 };
  // A file measured against itself cannot earn an unconditional pass.
  const expected = {
    profile: { width: 144, height: 256, fps: 20 },
    checks: { duration: { expected: 3, tolerance: 0.1 }, video_codec: 'h264', pixel_format: 'yuv420p' },
  };
  for (const [status, expectations, end] of [
    ['pass_with_assumptions', {}, 1],
    ['pass', expected, 1],
    ['fail', expected, 0.3],
  ]) {
    fs.writeFileSync(request, JSON.stringify({
      input, ...expectations, objective: { delivered_file: input, text_blocks: [{ ...block, end_sec: end }] },
    }));
    const { stdout } = run(['tools', 'run', 'output_review', '--input', request]);
    const envelope = JSON.parse(stdout);
    assert.equal(envelope.ok, true);
    assert.equal(envelope.result.review_status, status, stdout);
    const gates = envelope.result.gates;
    assert.equal(gates.find(g => g.name === 'reading_time').status, status === 'fail' ? 'fail' : 'pass');
    for (const name of ['profile', 'duration', 'video_codec', 'pixel_format']) {
      assert.equal(gates.find(g => g.name === name).status, expectations.profile ? 'pass' : 'assumed');
    }
  }
});
