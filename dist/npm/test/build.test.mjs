// build.mjs tests: package layout and fields, checksum verification, missing archives.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { main } from '../build.mjs';
import { TARGETS, archiveName } from '../lib.mjs';
import { sha256, tmpdir, writeTarGz, writeZip } from './helpers.mjs';

const VERSION = '1.2.3';

// makeDist writes six archives (each binary's content names its target) and a
// checksums.txt like GoReleaser's into a temp dir.
function makeDist(t, version = VERSION) {
  const dist = tmpdir(t, 'th-npm-dist-');
  const lines = [];
  for (const tg of TARGETS) {
    const name = archiveName(version, tg);
    const entries = {
      [tg.exe]: `binary for ${tg.goos}/${tg.goarch}\n`,
      LICENSE: 'Apache License 2.0 (test)\n',
      NOTICE: 'TokenHound NOTICE (test)\n',
      'README.md': 'readme\n',
      'registry/LICENSE': 'CC0\n',
    };
    if (tg.ext === 'zip') {
      writeZip(path.join(dist, name), entries);
    } else {
      writeTarGz(path.join(dist, name), entries);
    }
    lines.push(`${sha256(path.join(dist, name))}  ${name}`);
  }
  lines.push(`${'0'.repeat(64)}  tokenhound_${version}_linux_amd64.tar.gz.spdx.json`);
  fs.writeFileSync(path.join(dist, 'checksums.txt'), lines.join('\n') + '\n');
  return dist;
}

function runBuild(args) {
  let stdout = '';
  let stderr = '';
  const code = main(args, { stdout: { write: (s) => (stdout += s) }, stderr: { write: (s) => (stderr += s) } });
  return { code, stdout, stderr };
}

function readJSON(file) {
  return JSON.parse(fs.readFileSync(file, 'utf8'));
}

test('builds seven packages with the release version and the verified binaries', (t) => {
  const dist = makeDist(t);
  const out = path.join(tmpdir(t), 'npm');
  const r = runBuild(['--dist', dist, '--version', VERSION, '--out', out]);
  assert.equal(r.code, 0, r.stderr);
  assert.deepEqual(fs.readdirSync(out).sort(), ['@tokenhound', 'tokenhound']);
  assert.deepEqual(fs.readdirSync(path.join(out, '@tokenhound')).sort(), TARGETS.map((tg) => `${tg.os}-${tg.cpu}`).sort());

  for (const tg of TARGETS) {
    const dir = path.join(out, tg.name);
    const pkg = readJSON(path.join(dir, 'package.json'));
    assert.equal(pkg.name, tg.name);
    assert.equal(pkg.name, `@tokenhound/${tg.os}-${tg.cpu}`);
    assert.equal(pkg.version, VERSION);
    assert.deepEqual(pkg.os, [tg.os]);
    assert.deepEqual(pkg.cpu, [tg.cpu]);
    assert.equal(pkg.license, 'Apache-2.0');
    assert.deepEqual(pkg.engines, { node: '>=18' });
    assert.equal(pkg.repository.url, 'git+https://github.com/aiagentpro/tokenhound.git');
    assert.equal(pkg.repository.directory, 'dist/npm');
    assert.equal(pkg.scripts, undefined);
    assert.equal(pkg.bin, undefined);
    const binary = path.join(dir, 'bin', tg.exe);
    assert.equal(fs.readFileSync(binary, 'utf8'), `binary for ${tg.goos}/${tg.goarch}\n`);
    if (process.platform !== 'win32') {
      assert.equal(fs.statSync(binary).mode & 0o777, 0o755);
    }
    assert.equal(fs.readFileSync(path.join(dir, 'LICENSE'), 'utf8'), 'Apache License 2.0 (test)\n');
    assert.ok(fs.existsSync(path.join(dir, 'NOTICE')));
    const readme = fs.readFileSync(path.join(dir, 'README.md'), 'utf8');
    assert.match(readme, new RegExp(`^# ${tg.name}\n`));
    assert.ok(readme.includes(archiveName(VERSION, tg)));
    assert.ok(!readme.includes('{{'), 'unrendered template field');
  }

  const main = readJSON(path.join(out, 'tokenhound', 'package.json'));
  assert.equal(main.name, 'tokenhound');
  assert.equal(main.version, VERSION);
  assert.deepEqual(main.bin, { tokenhound: 'bin/tokenhound.js' });
  assert.deepEqual(main.engines, { node: '>=18' });
  assert.equal(main.license, 'Apache-2.0');
  assert.equal(main.repository.directory, 'dist/npm/tokenhound');
  // MCP registry ownership marker (Story 4.7): server.json names this package.
  assert.equal(main.mcpName, 'io.github.aiagentpro/tokenhound');
  assert.deepEqual(main.optionalDependencies, Object.fromEntries(TARGETS.map((tg) => [tg.name, VERSION])));
  for (const field of ['scripts', 'dependencies', 'os', 'cpu']) {
    assert.equal(main[field], undefined, `main package has ${field}`);
  }
  for (const f of ['bin/tokenhound.js', 'README.md', 'LICENSE', 'NOTICE']) {
    assert.ok(fs.existsSync(path.join(out, 'tokenhound', f)), f);
  }
});

test('a rebuild replaces earlier package directories', (t) => {
  const dist = makeDist(t);
  const out = path.join(tmpdir(t), 'npm');
  assert.equal(runBuild(['--dist', dist, '--version', VERSION, '--out', out]).code, 0);
  const stale = path.join(out, '@tokenhound', 'linux-x64', 'stale.txt');
  fs.writeFileSync(stale, 'old');
  assert.equal(runBuild(['--dist', dist, '--version', VERSION, '--out', out]).code, 0);
  assert.ok(!fs.existsSync(stale));
});

test('checksum mismatch fails naming the archive and writes nothing', (t) => {
  const dist = makeDist(t);
  const bad = archiveName(VERSION, TARGETS.find((tg) => tg.os === 'linux' && tg.cpu === 'x64'));
  fs.appendFileSync(path.join(dist, bad), 'tampered');
  const out = path.join(tmpdir(t), 'npm');
  const r = runBuild(['--dist', dist, '--version', VERSION, '--out', out]);
  assert.equal(r.code, 1);
  assert.match(r.stderr, new RegExp(`checksum mismatch for ${bad.replace(/[.+]/g, '\\$&')}`));
  assert.ok(!fs.existsSync(out), 'output written despite a mismatch');
});

test('an archive missing from checksums.txt fails', (t) => {
  const dist = makeDist(t);
  const name = archiveName(VERSION, TARGETS[0]);
  const sums = fs.readFileSync(path.join(dist, 'checksums.txt'), 'utf8');
  fs.writeFileSync(path.join(dist, 'checksums.txt'), sums.split('\n').filter((l) => !l.endsWith(name)).join('\n'));
  const r = runBuild(['--dist', dist, '--version', VERSION, '--out', path.join(tmpdir(t), 'npm')]);
  assert.equal(r.code, 1);
  assert.match(r.stderr, /is not listed in checksums\.txt/);
});

test('a missing archive fails naming it and writes nothing', (t) => {
  const dist = makeDist(t);
  const gone = archiveName(VERSION, TARGETS.find((tg) => tg.os === 'win32' && tg.cpu === 'arm64'));
  fs.rmSync(path.join(dist, gone));
  const out = path.join(tmpdir(t), 'npm');
  const r = runBuild(['--dist', dist, '--version', VERSION, '--out', out]);
  assert.equal(r.code, 1);
  assert.ok(r.stderr.includes(`missing archive(s) in ${dist}: ${gone}`), r.stderr);
  assert.ok(!fs.existsSync(out));
});

test('an archive without the binary fails', (t) => {
  const dist = makeDist(t);
  const tg = TARGETS.find((x) => x.os === 'darwin' && x.cpu === 'arm64');
  const name = archiveName(VERSION, tg);
  writeTarGz(path.join(dist, name), { LICENSE: 'l\n', NOTICE: 'n\n' });
  const sums = fs
    .readFileSync(path.join(dist, 'checksums.txt'), 'utf8')
    .replace(new RegExp(`^[0-9a-f]{64}  ${name.replace(/[.+]/g, '\\$&')}$`, 'm'), `${sha256(path.join(dist, name))}  ${name}`);
  fs.writeFileSync(path.join(dist, 'checksums.txt'), sums);
  const out = path.join(tmpdir(t), 'npm');
  const r = runBuild(['--dist', dist, '--version', VERSION, '--out', out]);
  assert.equal(r.code, 1);
  assert.match(r.stderr, /has no tokenhound$/m);
  assert.ok(!fs.existsSync(out));
});

test('no checksums.txt fails', (t) => {
  const dist = makeDist(t);
  fs.rmSync(path.join(dist, 'checksums.txt'));
  const r = runBuild(['--dist', dist, '--version', VERSION, '--out', path.join(tmpdir(t), 'npm')]);
  assert.equal(r.code, 1);
  assert.match(r.stderr, /checksums\.txt not found/);
});

test('usage errors exit 2', (t) => {
  const dist = makeDist(t);
  assert.equal(runBuild([]).code, 2);
  assert.equal(runBuild(['--dist', dist, '--version', VERSION]).code, 2);
  const r = runBuild(['--dist', dist, '--version', `v${VERSION}`, '--out', path.join(tmpdir(t), 'npm')]);
  assert.equal(r.code, 2);
  assert.match(r.stderr, /not a semantic version/);
});

test('snapshot versions with build metadata build', (t) => {
  const v = '0.0.1-snapshot+4c37c48';
  const dist = makeDist(t, v);
  const out = path.join(tmpdir(t), 'npm');
  assert.equal(runBuild(['--dist', dist, '--version', v, '--out', out]).code, 0);
  assert.equal(readJSON(path.join(out, 'tokenhound', 'package.json')).optionalDependencies['@tokenhound/linux-x64'], v);
});
