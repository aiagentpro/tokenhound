// Launcher tests: every row of the Story 4.5 I/O matrix, run against a fake binary
// installed the way npm lays out node_modules.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import path from 'node:path';
import { test } from 'node:test';
import { launcherSrc, makeInstall, overridePlatform, runLauncher, tmpdir } from './helpers.mjs';

const require = createRequire(import.meta.url);
const { SCOPE, SUPPORTED, binaryPath, missingMessage } = require(launcherSrc);

const host = `${process.platform}-${process.arch}`;
const hostSupported = SUPPORTED.includes(host);
const noSignals = process.platform === 'win32' ? 'POSIX signals do not exist on Windows' : false;

function install(t, keys = [host]) {
  const root = tmpdir(t);
  return { root, launcher: makeInstall(root, keys) };
}

test('normal run: exit codes 0, 1 and 2 pass through', { skip: !hostSupported && `no binary for ${host}` }, async (t) => {
  const { launcher } = install(t);
  for (const code of [0, 1, 2]) {
    const r = await runLauncher(launcher, ['exit', String(code)]);
    assert.equal(r.code, code, `exit ${code}: ${r.stderr}`);
    assert.equal(r.stderr, '');
  }
});

test('normal run: stdin reaches the binary, stdout and stderr unchanged', { skip: !hostSupported }, async (t) => {
  const { launcher } = install(t);
  const input = 'line one\nsk-not-a-key caf\u00e9\n';
  const r = await runLauncher(launcher, ['scan', '-'], { input });
  assert.equal(r.stdout, `stdin:${input}`);
  assert.equal(r.stderr, 'fake stderr\n');
  assert.equal(r.code, 1);
});

test('arguments with spaces and Unicode reach the binary unchanged', { skip: !hostSupported }, async (t) => {
  const { launcher } = install(t);
  const args = ['scan', 'my dir/caf\u00e9', '--format', 'json', '', 'a"quote', "it's", 'tab\there', '\u65e5\u672c\u8a9e', '-'];
  const r = await runLauncher(launcher, ['args', ...args]);
  assert.equal(r.code, 0, r.stderr);
  assert.deepEqual(JSON.parse(r.stdout), args);
});

for (const sig of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
  test(`${sig} is forwarded and the binary's exit code returned`, { skip: noSignals || !hostSupported }, async (t) => {
    const { launcher } = install(t);
    let sent = false;
    const r = await runLauncher(launcher, ['wait', 'trap'], {
      onStdout: (out, child) => {
        if (!sent && out.includes('ready\n')) {
          sent = true;
          child.kill(sig); // the launcher only, not its process group
        }
      },
    });
    assert.ok(sent, 'binary never became ready');
    assert.match(r.stdout, new RegExp(`caught ${sig}`));
    assert.equal(r.code, 3);
  });
}

test('a binary killed by a signal makes the launcher die by the same signal', { skip: noSignals || !hostSupported }, async (t) => {
  const { launcher } = install(t);
  let sent = false;
  const r = await runLauncher(launcher, ['wait'], {
    onStdout: (out, child) => {
      if (!sent && out.includes('ready\n')) {
        sent = true;
        child.kill('SIGTERM');
      }
    },
  });
  assert.equal(r.signal, 'SIGTERM', `code ${r.code}, stderr ${r.stderr}`);
});

test('a binary that cannot start: message on stderr, exit 2', { skip: noSignals && 'exec bits do not exist on Windows' || !hostSupported }, async (t) => {
  const { root, launcher } = install(t);
  const fs = require('node:fs');
  fs.chmodSync(path.join(root, 'node_modules', '@tokenhound', host, 'bin', 'tokenhound'), 0o644);
  const r = await runLauncher(launcher, ['version']);
  assert.equal(r.code, 2);
  assert.equal(r.stdout, '');
  assert.match(r.stderr, /^TokenHound could not start .*tokenhound: EACCES\n$/);
});

test('Windows resolves tokenhound.exe in @tokenhound/win32-x64', async (t) => {
  const { root, launcher } = install(t, ['win32-x64']);
  const preload = overridePlatform(root, 'win32', 'x64');
  const r = await runLauncher(launcher, ['version'], { preload });
  assert.equal(r.stdout, 'tokenhound fake\n', r.stderr);
  assert.equal(r.code, 0);

  const resolved = binaryPath('win32', 'x64', (id) => id);
  assert.equal(resolved, '@tokenhound/win32-x64/bin/tokenhound.exe');
  assert.equal(binaryPath('win32', 'arm64', (id) => id), '@tokenhound/win32-arm64/bin/tokenhound.exe');
  assert.equal(binaryPath('linux', 'x64', (id) => id), '@tokenhound/linux-x64/bin/tokenhound');
});

test('the launcher resolves the same scoped names build.mjs publishes', async () => {
  const { TARGETS } = await import('../lib.mjs');
  assert.equal(SCOPE, '@tokenhound');
  assert.deepEqual(
    TARGETS.map((tg) => binaryPath(tg.os, tg.cpu, (id) => id)),
    TARGETS.map((tg) => `${tg.name}/bin/${tg.exe}`),
  );
});

test('old unscoped tokenhound-<os>-<arch> packages are never used', async (t) => {
  const root = tmpdir(t);
  const launcher = makeInstall(root, [host, 'win32-x64'], { legacy: true });
  const r = await runLauncher(launcher, ['version']);
  assert.equal(r.code, 2);
  assert.equal(r.stdout, '');
  assert.equal(r.stderr, MSG(host));
  const preload = overridePlatform(root, 'win32', 'x64');
  const w = await runLauncher(launcher, ['version'], { preload });
  assert.equal(w.code, 2);
  assert.equal(w.stderr, MSG('win32-x64'));
});

const MSG = (key) => `TokenHound has no binary for ${key} in this install. See https://github.com/aiagentpro/tokenhound#install\n`;

test('unsupported platform: message on stderr, exit 2', async (t) => {
  const { root, launcher } = install(t, []);
  const preload = overridePlatform(root, 'freebsd', 'x64');
  const r = await runLauncher(launcher, ['version'], { preload });
  assert.equal(r.code, 2);
  assert.equal(r.stdout, '');
  assert.equal(r.stderr, MSG('freebsd-x64'));
  assert.equal(missingMessage('freebsd', 'x64'), MSG('freebsd-x64'));
  for (const [p, a] of [['freebsd', 'x64'], ['linux', 'ia32'], ['aix', 'ppc64'], ['darwin', 'riscv64']]) {
    assert.equal(binaryPath(p, a, () => '/never'), null, `${p}-${a}`);
  }
});

test('optional dependencies omitted: message on stderr, exit 2', async (t) => {
  const { launcher } = install(t, []);
  const r = await runLauncher(launcher, ['version']);
  assert.equal(r.code, 2);
  assert.equal(r.stdout, '');
  assert.equal(r.stderr, MSG(host));
});

test('the launcher has no lifecycle hooks and only built-in requires', () => {
  const fs = require('node:fs');
  const src = fs.readFileSync(launcherSrc, 'utf8');
  const requires = [...src.matchAll(/require\('([^']+)'\)/g)].map((m) => m[1]);
  assert.deepEqual(requires.sort(), ['child_process', 'os']);
  assert.ok(src.startsWith('#!/usr/bin/env node\n'));
  assert.equal(path.basename(launcherSrc), 'tokenhound.js');
});
