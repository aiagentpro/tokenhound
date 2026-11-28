// Test helpers: a fake install tree for the launcher and archives for build.mjs.
import { execFileSync, spawn } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import zlib from 'node:zlib';
import { fileURLToPath } from 'node:url';
import { tarCommand } from '../lib.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
export const npmDir = path.resolve(here, '..');
export const launcherSrc = path.join(npmDir, 'tokenhound', 'bin', 'tokenhound.js');
const fakeSrc = path.join(here, 'fake-tokenhound.cjs');

// Windows cannot exec a script, so there the fake binary is a node.exe copy with the
// fake preloaded. TOKENHOUND_FAKE_MODE=node-copy exercises that path elsewhere.
export const fakeMode =
  process.env.TOKENHOUND_FAKE_MODE || (process.platform === 'win32' ? 'node-copy' : 'script');

export function tmpdir(t, prefix = 'th-npm-test-') {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

// makeInstall writes root/node_modules/tokenhound (the launcher) and, for each key
// ("<platform>-<arch>"), root/node_modules/@tokenhound/<key> holding a fake binary.
// With legacy, the packages go to the old unscoped root/node_modules/tokenhound-<key>.
export function makeInstall(root, keys, { legacy = false } = {}) {
  const nm = path.join(root, 'node_modules');
  fs.mkdirSync(path.join(nm, 'tokenhound', 'bin'), { recursive: true });
  fs.copyFileSync(launcherSrc, path.join(nm, 'tokenhound', 'bin', 'tokenhound.js'));
  fs.writeFileSync(path.join(nm, 'tokenhound', 'package.json'), JSON.stringify({ name: 'tokenhound', version: '0.0.0' }));
  for (const key of keys) {
    const name = legacy ? `tokenhound-${key}` : `@tokenhound/${key}`;
    const pkg = path.join(nm, ...name.split('/'));
    fs.mkdirSync(path.join(pkg, 'bin'), { recursive: true });
    fs.writeFileSync(path.join(pkg, 'package.json'), JSON.stringify({ name, version: '0.0.0' }));
    const exe = path.join(pkg, 'bin', key.startsWith('win32-') ? 'tokenhound.exe' : 'tokenhound');
    if (fakeMode === 'node-copy') {
      fs.copyFileSync(process.execPath, exe);
    } else {
      fs.writeFileSync(exe, `#!/usr/bin/env node\nrequire(${JSON.stringify(fakeSrc)}).fake(process.argv.slice(2));\n`);
    }
    fs.chmodSync(exe, 0o755);
  }
  return path.join(nm, 'tokenhound', 'bin', 'tokenhound.js');
}

// overridePlatform writes a --require preload that makes the launcher see platform/arch.
export function overridePlatform(dir, platform, arch) {
  const file = path.join(dir, `override-${platform}-${arch}.cjs`);
  fs.writeFileSync(
    file,
    `Object.defineProperty(process, 'platform', { value: ${JSON.stringify(platform)} });\n` +
      `Object.defineProperty(process, 'arch', { value: ${JSON.stringify(arch)} });\n`,
  );
  return file;
}

function fakeEnv() {
  const env = { ...process.env };
  delete env.NODE_OPTIONS;
  if (fakeMode === 'node-copy') {
    // NODE_OPTIONS treats backslash as an escape inside quotes; Windows takes "/".
    env.NODE_OPTIONS = `--require "${fakeSrc.split(path.sep).join('/')}"`;
  }
  return env;
}

// runLauncher runs the launcher with args and resolves {code, signal, stdout, stderr}.
// onStdout(text, child) sees stdout as it arrives (to send signals once ready).
export function runLauncher(launcher, args, { input, preload, onStdout } = {}) {
  return new Promise((resolve, reject) => {
    const nodeArgs = preload ? ['--require', preload, launcher, ...args] : [launcher, ...args];
    const child = spawn(process.execPath, nodeArgs, { env: fakeEnv(), stdio: ['pipe', 'pipe', 'pipe'] });
    let stdout = '';
    let stderr = '';
    child.stdout.setEncoding('utf8');
    child.stderr.setEncoding('utf8');
    child.stdout.on('data', (d) => {
      stdout += d;
      if (onStdout) onStdout(stdout, child);
    });
    child.stderr.on('data', (d) => (stderr += d));
    child.on('error', reject);
    child.on('close', (code, signal) => resolve({ code, signal, stdout, stderr }));
    if (input !== undefined) {
      child.stdin.end(input);
    } else {
      child.stdin.end();
    }
  });
}

export function sha256(file) {
  return crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex');
}

// --- archives for build.mjs ---

const CRC_TABLE = (() => {
  const t = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    t[n] = c >>> 0;
  }
  return t;
})();

function crc32(buf) {
  let c = 0xffffffff;
  for (const b of buf) c = CRC_TABLE[(c ^ b) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}

// writeZip writes a deflated zip of {name: Buffer|string} entries (no zip tool needed).
export function writeZip(file, entries) {
  const locals = [];
  const centrals = [];
  let offset = 0;
  for (const [name, content] of Object.entries(entries)) {
    const data = Buffer.from(content);
    const comp = zlib.deflateRawSync(data);
    const nameBuf = Buffer.from(name);
    const crc = crc32(data);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt16LE(0, 6);
    local.writeUInt16LE(8, 8);
    local.writeUInt32LE(0, 10);
    local.writeUInt32LE(crc, 14);
    local.writeUInt32LE(comp.length, 18);
    local.writeUInt32LE(data.length, 22);
    local.writeUInt16LE(nameBuf.length, 26);
    local.writeUInt16LE(0, 28);
    const central = Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50, 0);
    central.writeUInt16LE(20, 4);
    central.writeUInt16LE(20, 6);
    central.writeUInt16LE(0, 8);
    central.writeUInt16LE(8, 10);
    central.writeUInt32LE(0, 12);
    central.writeUInt32LE(crc, 16);
    central.writeUInt32LE(comp.length, 20);
    central.writeUInt32LE(data.length, 24);
    central.writeUInt16LE(nameBuf.length, 28);
    central.writeUInt32LE(offset, 42);
    locals.push(local, nameBuf, comp);
    centrals.push(central, nameBuf);
    offset += local.length + nameBuf.length + comp.length;
  }
  const cd = Buffer.concat(centrals);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(Object.keys(entries).length, 8);
  end.writeUInt16LE(Object.keys(entries).length, 10);
  end.writeUInt32LE(cd.length, 12);
  end.writeUInt32LE(offset, 16);
  fs.writeFileSync(file, Buffer.concat([...locals, cd, end]));
}

// writeTarGz writes a tar.gz of {name: content} entries with the system tar.
export function writeTarGz(file, entries) {
  const src = fs.mkdtempSync(path.join(os.tmpdir(), 'th-npm-src-'));
  try {
    for (const [name, content] of Object.entries(entries)) {
      fs.mkdirSync(path.dirname(path.join(src, name)), { recursive: true });
      fs.writeFileSync(path.join(src, name), content, { mode: 0o755 });
    }
    const out = path.basename(file);
    execFileSync(tarCommand(), ['-czf', out, ...Object.keys(entries)], { cwd: src });
    fs.copyFileSync(path.join(src, out), file);
  } catch (err) {
    fs.rmSync(src, { recursive: true, force: true });
    throw err;
  }
  fs.rmSync(src, { recursive: true, force: true });
}
