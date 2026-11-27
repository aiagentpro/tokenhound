// publish.mjs tests: order, skip on re-run, backport tag, consistency checks and the
// bootstrap refusal, with an injected `npm view` stub and no real npm calls.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { mainPackage, platformPackage } from '../build.mjs';
import { PACKAGES, TARGETS, compareVersions } from '../lib.mjs';
import { PublishError, decide, main, normalizeView, npmView } from '../publish.mjs';
import { tmpdir } from './helpers.mjs';

// writeOut writes the seven package.json files build.mjs would write.
function writeOut(t, version = '1.4.0', edit = () => {}) {
  const out = tmpdir(t, 'th-npm-out-');
  for (const tg of TARGETS) {
    const pkg = platformPackage(tg, version);
    edit(pkg);
    fs.mkdirSync(path.join(out, tg.name, 'bin'), { recursive: true });
    fs.writeFileSync(path.join(out, tg.name, 'bin', tg.exe), 'binary');
    fs.writeFileSync(path.join(out, tg.name, 'package.json'), JSON.stringify(pkg));
  }
  const pkg = mainPackage(version);
  edit(pkg);
  fs.mkdirSync(path.join(out, 'tokenhound'));
  fs.writeFileSync(path.join(out, 'tokenhound', 'package.json'), JSON.stringify(pkg));
  return out;
}

// stub returns a view function over a {name: {versions, latest}} registry and an exec
// recorder.
// rel is a published directory relative to out, with forward slashes.
function rel(out, dir) {
  return path.relative(out, dir).split(path.sep).join('/');
}

function stub(registry = {}) {
  const calls = [];
  return {
    calls,
    view: (name) => registry[name] || null,
    exec: (args) => calls.push(args),
  };
}

function runPublish(argv, s) {
  let stdout = '';
  let stderr = '';
  const code = main(argv, {
    stdout: { write: (x) => (stdout += x) },
    stderr: { write: (x) => (stderr += x) },
    view: s.view,
    exec: s.exec,
  });
  return { code, stdout, stderr };
}

test('publishes the six platform packages first and the main package last', (t) => {
  const out = writeOut(t);
  const s = stub();
  const r = runPublish(['--out', out], s);
  assert.equal(r.code, 0, r.stderr);
  assert.deepEqual(
    s.calls.map((a) => rel(out, a[1])),
    PACKAGES,
  );
  assert.equal(PACKAGES[PACKAGES.length - 1], 'tokenhound');
  for (const args of s.calls) {
    assert.deepEqual(args.slice(2), ['--provenance', '--access', 'public']);
  }
});

test('re-run skips versions already on npm and publishes the rest', (t) => {
  const out = writeOut(t);
  const s = stub({
    '@tokenhound/darwin-arm64': { versions: ['1.3.0', '1.4.0'], latest: '1.4.0' },
    '@tokenhound/linux-x64': { versions: ['1.3.0', '1.4.0'], latest: '1.4.0' },
    '@tokenhound/win32-x64': { versions: ['1.3.0'], latest: '1.3.0' },
    tokenhound: { versions: ['1.3.0'], latest: '1.3.0' },
  });
  const r = runPublish(['--out', out], s);
  assert.equal(r.code, 0, r.stderr);
  const published = s.calls.map((a) => rel(out, a[1]));
  assert.deepEqual(published, PACKAGES.filter((n) => n !== '@tokenhound/darwin-arm64' && n !== '@tokenhound/linux-x64'));
  assert.match(r.stdout, /@tokenhound\/darwin-arm64@1\.4\.0 is already on npm; skipped/);
  for (const args of s.calls) {
    assert.ok(!args.includes('--tag'), `latest release must not use a dist-tag: ${args.join(' ')}`);
  }
});

test('a backport below latest publishes with --tag release-X.Y', (t) => {
  const out = writeOut(t, '1.2.5');
  const reg = Object.fromEntries(PACKAGES.map((n) => [n, { versions: ['1.2.4', '1.3.0'], latest: '1.3.0' }]));
  const s = stub(reg);
  const r = runPublish(['--out', out], s);
  assert.equal(r.code, 0, r.stderr);
  assert.equal(s.calls.length, 7);
  for (const args of s.calls) {
    assert.deepEqual(args.slice(-2), ['--tag', 'release-1.2']);
    assert.ok(args.includes('--provenance'));
  }
});

test('--dry-run prints the commands and publishes nothing', (t) => {
  const out = writeOut(t);
  const s = stub();
  const r = runPublish(['--out', out, '--dry-run'], s);
  assert.equal(r.code, 0, r.stderr);
  assert.equal(s.calls.length, 0);
  assert.equal((r.stdout.match(/dry run: npm publish .* --provenance --access public/g) || []).length, 7);
});

test('decide covers skip, latest and backport', () => {
  assert.deepEqual(decide('1.0.0', null), { action: 'publish', tag: null });
  assert.deepEqual(decide('1.0.0', { versions: ['0.0.0'], latest: '0.0.0' }), { action: 'publish', tag: null });
  assert.deepEqual(decide('1.0.0', { versions: ['1.0.0'], latest: '1.0.0' }), { action: 'skip', tag: null });
  assert.deepEqual(decide('0.9.3', { versions: ['1.0.0'], latest: '1.0.0' }), { action: 'publish', tag: 'release-0.9' });
  assert.deepEqual(decide('1.0.1', { versions: ['1.0.0'], latest: '1.0.0' }), { action: 'publish', tag: null });
  assert.deepEqual(decide('2.0.0', { versions: [], latest: null }), { action: 'publish', tag: null });
});

test('a prerelease publishes under next, even above latest', () => {
  assert.deepEqual(decide('2.0.0-rc.1', { versions: ['1.0.0'], latest: '1.0.0' }), { action: 'publish', tag: 'next' });
  assert.deepEqual(decide('2.0.0-rc.1', null), { action: 'publish', tag: 'next' });
  assert.deepEqual(decide('2.0.0-rc.1', { versions: ['2.0.0-rc.1'], latest: '1.0.0' }), { action: 'skip', tag: null });
});

test('npmView runs npm view: E404 is null, other errors fail, JSON is normalized', { skip: process.platform === 'win32' && 'fake npm is a shell script' }, (t) => {
  const bin = tmpdir(t);
  fs.writeFileSync(
    path.join(bin, 'npm'),
    `#!/bin/sh
case "$2" in
  missing) echo 'npm error code E404' >&2; echo '{"error":{"code":"E404"}}'; exit 1 ;;
  missing-stdout) echo '{"error":{"code":"E404"}}'; exit 1 ;;
  broken) echo 'npm error code E500' >&2; exit 1 ;;
  *) echo '{"versions":["1.0.0","1.1.0"],"dist-tags":{"latest":"1.1.0"}}' ;;
esac
`,
    { mode: 0o755 },
  );
  const saved = process.env.PATH;
  process.env.PATH = `${bin}${path.delimiter}${saved}`;
  t.after(() => {
    process.env.PATH = saved;
  });
  assert.equal(npmView('missing'), null);
  assert.equal(npmView('missing-stdout'), null);
  assert.throws(() => npmView('broken'), (err) => err instanceof PublishError && /npm view broken failed/.test(err.message));
  assert.deepEqual(npmView('tokenhound'), { versions: ['1.0.0', '1.1.0'], latest: '1.1.0' });
});

test('compareVersions follows SemVer precedence', () => {
  const ordered = ['0.0.0', '0.9.9', '1.0.0-alpha', '1.0.0-alpha.1', '1.0.0-alpha.beta', '1.0.0-beta.2', '1.0.0-beta.11', '1.0.0-rc.1', '1.0.0', '1.0.1', '1.10.0', '2.0.0'];
  for (let i = 0; i < ordered.length - 1; i++) {
    assert.equal(compareVersions(ordered[i], ordered[i + 1]), -1, `${ordered[i]} < ${ordered[i + 1]}`);
    assert.equal(compareVersions(ordered[i + 1], ordered[i]), 1);
  }
  assert.equal(compareVersions('1.0.0+a', '1.0.0+b'), 0);
  assert.throws(() => compareVersions('v1.0.0', '1.0.0'), /not a semantic version/);
});

test('normalizeView accepts single-version and empty output', () => {
  assert.deepEqual(normalizeView('{"versions":"0.0.0","dist-tags":{"latest":"0.0.0"}}'), { versions: ['0.0.0'], latest: '0.0.0' });
  assert.deepEqual(normalizeView('{"versions":["1.0.0","1.1.0"],"dist-tags":{"latest":"1.1.0","release-1.0":"1.0.0"}}'), { versions: ['1.0.0', '1.1.0'], latest: '1.1.0' });
  assert.deepEqual(normalizeView(''), { versions: [], latest: null });
});

test('refuses inconsistent or unsafe packages before publishing anything', (t) => {
  const cases = [
    ['build metadata', writeOut(t, '0.0.1-snapshot+4c37c48'), /build metadata/],
    ['lifecycle script', writeOut(t, '1.4.0', (p) => { p.scripts = { postinstall: 'node x.js' }; }), /has a postinstall script/],
  ];
  const mixed = writeOut(t);
  const f = path.join(mixed, '@tokenhound', 'linux-arm64', 'package.json');
  fs.writeFileSync(f, JSON.stringify({ ...JSON.parse(fs.readFileSync(f, 'utf8')), version: '1.3.9' }));
  cases.push(['version mismatch', mixed, /@tokenhound\/linux-arm64: version 1\.3\.9, want 1\.4\.0/]);
  const loose = writeOut(t);
  const m = path.join(loose, 'tokenhound', 'package.json');
  const pkg = JSON.parse(fs.readFileSync(m, 'utf8'));
  pkg.optionalDependencies['@tokenhound/darwin-x64'] = '^1.4.0';
  fs.writeFileSync(m, JSON.stringify(pkg));
  cases.push(['loose pin', loose, /optionalDependencies\.@tokenhound\/darwin-x64 is \^1\.4\.0, want exactly 1\.4\.0/]);
  const nobin = writeOut(t);
  fs.rmSync(path.join(nobin, '@tokenhound', 'win32-x64', 'bin', 'tokenhound.exe'));
  cases.push(['missing binary', nobin, /@tokenhound\/win32-x64: bin\/tokenhound\.exe not found/]);
  const wrongcpu = writeOut(t);
  const wc = path.join(wrongcpu, '@tokenhound', 'linux-x64', 'package.json');
  fs.writeFileSync(wc, JSON.stringify({ ...JSON.parse(fs.readFileSync(wc, 'utf8')), cpu: ['arm64'] }));
  cases.push(['wrong cpu', wrongcpu, /@tokenhound\/linux-x64: os \["linux"\] cpu \["arm64"\], want \["linux"\] \["x64"\]/]);
  const partial = writeOut(t);
  fs.rmSync(path.join(partial, 'tokenhound'), { recursive: true });
  cases.push(['missing package', partial, /tokenhound: .* not found; run build\.mjs first/]);

  for (const [name, out, re] of cases) {
    const s = stub();
    const r = runPublish(['--out', out], s);
    assert.equal(r.code, 1, name);
    assert.match(r.stderr, re, name);
    assert.equal(s.calls.length, 0, `${name}: published something`);
  }
});

test('usage errors exit 2', () => {
  const s = stub();
  assert.equal(runPublish([], s).code, 2);
  assert.equal(runPublish(['bootstrap', '--out', 'x'], s).code, 2);
  assert.equal(runPublish(['bootstrap', '--work='], s).code, 2);
  assert.equal(runPublish(['--out'], s).code, 2);
});

test('bootstrap publishes a 0.0.0 placeholder of each missing package only', (t) => {
  const work = tmpdir(t);
  const s = stub({ tokenhound: { versions: ['0.0.0'], latest: '0.0.0' } });
  const r = runPublish(['bootstrap', '--work', work], s);
  assert.equal(r.code, 0, r.stderr);
  const names = s.calls.map((a) => rel(work, a[1]));
  assert.deepEqual(names, PACKAGES.filter((n) => n !== 'tokenhound'));
  for (const args of s.calls) {
    assert.deepEqual(args.slice(2), ['--access', 'public']);
    const dir = args[1];
    assert.deepEqual(fs.readdirSync(dir).sort(), ['README.md', 'package.json']);
    const pkg = JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8'));
    assert.equal(pkg.version, '0.0.0');
    assert.equal(pkg.name, rel(work, dir));
    for (const field of ['scripts', 'bin', 'dependencies', 'optionalDependencies']) {
      assert.equal(pkg[field], undefined, field);
    }
    const readme = fs.readFileSync(path.join(dir, 'README.md'), 'utf8');
    assert.ok(readme.includes('https://github.com/aiagentpro/tokenhound'));
    assert.ok(readme.startsWith(`# ${pkg.name}\n`));
  }
});

test('bootstrap refuses when every package already exists', (t) => {
  const s = stub(Object.fromEntries(PACKAGES.map((n) => [n, { versions: ['0.0.0'], latest: '0.0.0' }])));
  const r = runPublish(['bootstrap', '--work', tmpdir(t)], s);
  assert.equal(r.code, 1);
  assert.match(r.stderr, /every package already exists on npm/);
  assert.equal(s.calls.length, 0);
});

test('bootstrap --dry-run lists the six scoped names and tokenhound, publishes nothing', (t) => {
  const s = stub();
  const work = tmpdir(t);
  const r = runPublish(['bootstrap', '--work', work, '--dry-run'], s);
  assert.equal(r.code, 0, r.stderr);
  assert.equal(s.calls.length, 0);
  const lines = r.stdout.split('\n').filter((l) => l.startsWith('publish: dry run: npm publish '));
  assert.equal(lines.length, 7);
  const want = [
    '@tokenhound/darwin-arm64',
    '@tokenhound/darwin-x64',
    '@tokenhound/linux-arm64',
    '@tokenhound/linux-x64',
    '@tokenhound/win32-arm64',
    '@tokenhound/win32-x64',
    'tokenhound',
  ];
  assert.deepEqual(PACKAGES, want);
  lines.forEach((line, i) => {
    assert.equal(line, `publish: dry run: npm publish ${path.resolve(work, want[i])} --access public`);
  });
});

test('bootstrap --work defaults to bin/npm-bootstrap', (t) => {
  const cwd = tmpdir(t);
  const saved = process.cwd();
  // Leave the directory before tmpdir's cleanup removes it: Windows cannot remove
  // the current working directory (EBUSY), and t.after hooks run in the order added.
  let r;
  let want;
  process.chdir(cwd);
  try {
    r = runPublish(['bootstrap', '--dry-run'], stub());
    want = `npm publish ${path.resolve('bin', 'npm-bootstrap', '@tokenhound', 'darwin-arm64')} --access public`;
  } finally {
    process.chdir(saved);
  }
  assert.equal(r.code, 0, r.stderr);
  assert.ok(r.stdout.includes(want), r.stdout);
});

test('bootstrap stops at the first failed publish and never retries a name', (t) => {
  const tried = [];
  const s = {
    view: () => null,
    exec: (args) => {
      tried.push(args[1]);
      if (tried.length === 5) {
        throw new PublishError(`npm publish ${args[1]} failed`);
      }
    },
  };
  const work = tmpdir(t);
  const r = runPublish(['bootstrap', '--work', work], s);
  assert.equal(r.code, 1);
  assert.match(r.stderr, /npm publish .*win32-arm64 failed/);
  assert.deepEqual(tried.map((d) => rel(work, d)), PACKAGES.slice(0, 5));
  assert.equal(new Set(tried).size, tried.length);
});

test('a bootstrap re-run publishes only the names still missing', (t) => {
  const done = Object.fromEntries(PACKAGES.slice(0, 4).map((n) => [n, { versions: ['0.0.0'], latest: '0.0.0' }]));
  const s = stub(done);
  const work = tmpdir(t);
  const r = runPublish(['bootstrap', '--work', work], s);
  assert.equal(r.code, 0, r.stderr);
  assert.deepEqual(s.calls.map((a) => rel(work, a[1])), PACKAGES.slice(4));
});

test('old unscoped platform names are not part of any publish', () => {
  for (const name of PACKAGES) {
    assert.ok(name === 'tokenhound' || name.startsWith('@tokenhound/'), name);
  }
});
