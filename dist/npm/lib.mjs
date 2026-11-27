// Shared helpers for build.mjs and publish.mjs. No runtime npm dependencies.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

// The npm organization scope of the six platform packages (@tokenhound/<os>-<cpu>,
// the esbuild layout). The main package `tokenhound` stays unscoped.
export const SCOPE = '@tokenhound';

// The six release targets: GoReleaser os/arch and the npm os/cpu they map to.
export const TARGETS = [
  { goos: 'darwin', goarch: 'arm64', os: 'darwin', cpu: 'arm64', ext: 'tar.gz' },
  { goos: 'darwin', goarch: 'amd64', os: 'darwin', cpu: 'x64', ext: 'tar.gz' },
  { goos: 'linux', goarch: 'arm64', os: 'linux', cpu: 'arm64', ext: 'tar.gz' },
  { goos: 'linux', goarch: 'amd64', os: 'linux', cpu: 'x64', ext: 'tar.gz' },
  { goos: 'windows', goarch: 'arm64', os: 'win32', cpu: 'arm64', ext: 'zip' },
  { goos: 'windows', goarch: 'amd64', os: 'win32', cpu: 'x64', ext: 'zip' },
].map((t) => ({
  ...t,
  name: `${SCOPE}/${t.os}-${t.cpu}`,
  exe: t.os === 'win32' ? 'tokenhound.exe' : 'tokenhound',
}));

export const MAIN = 'tokenhound';

// Publish order: every platform package first, the main package last. A package's
// directory under an --out dir is its name, so platform packages sit in
// <out>/@tokenhound/<os>-<cpu>/ as in node_modules.
export const PACKAGES = [...TARGETS.map((t) => t.name), MAIN];

export function archiveName(version, t) {
  return `tokenhound_${version}_${t.goos}_${t.goarch}.${t.ext}`;
}

const SEMVER =
  /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*))*))?(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$/;

// parseVersion returns {major, minor, patch, pre, build} or null when v is not SemVer 2.
export function parseVersion(v) {
  const m = SEMVER.exec(String(v));
  if (!m) {
    return null;
  }
  return {
    major: Number(m[1]),
    minor: Number(m[2]),
    patch: Number(m[3]),
    pre: m[4] ? m[4].split('.') : [],
    build: m[5] || '',
  };
}

// compareVersions orders two SemVer strings by precedence (build metadata ignored).
export function compareVersions(a, b) {
  const x = parseVersion(a);
  const y = parseVersion(b);
  if (!x || !y) {
    throw new Error(`not a semantic version: ${!x ? a : b}`);
  }
  for (const k of ['major', 'minor', 'patch']) {
    if (x[k] !== y[k]) {
      return x[k] < y[k] ? -1 : 1;
    }
  }
  if (x.pre.length === 0 || y.pre.length === 0) {
    return x.pre.length === y.pre.length ? 0 : x.pre.length === 0 ? 1 : -1;
  }
  for (let i = 0; i < Math.max(x.pre.length, y.pre.length); i++) {
    if (i >= x.pre.length) return -1;
    if (i >= y.pre.length) return 1;
    const p = x.pre[i];
    const q = y.pre[i];
    if (p === q) continue;
    const pn = /^\d+$/.test(p);
    const qn = /^\d+$/.test(q);
    if (pn && qn) return Number(p) < Number(q) ? -1 : 1;
    if (pn) return -1;
    if (qn) return 1;
    return p < q ? -1 : 1;
  }
  return 0;
}

// parseArgs reads --name value pairs and bare --flags into an object; positionals go in _.
export function parseArgs(argv, flags = []) {
  const out = { _: [] };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (!a.startsWith('--')) {
      out._.push(a);
      continue;
    }
    const eq = a.indexOf('=');
    const key = (eq === -1 ? a.slice(2) : a.slice(2, eq)).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
    if (flags.includes(key)) {
      out[key] = true;
    } else if (eq !== -1) {
      out[key] = a.slice(eq + 1);
    } else if (i + 1 < argv.length) {
      out[key] = argv[++i];
    } else {
      throw new UsageError(`${a} needs a value`);
    }
  }
  return out;
}

export class UsageError extends Error {}

// tarCommand is the system tar. On Windows that is bsdtar in System32 (it also reads
// zip), not a GNU tar a POSIX shell may put first on PATH.
export function tarCommand() {
  if (process.platform === 'win32' && process.env.SystemRoot) {
    const bsdtar = path.join(process.env.SystemRoot, 'System32', 'tar.exe');
    if (fs.existsSync(bsdtar)) {
      return bsdtar;
    }
  }
  return 'tar';
}

export const here = path.dirname(fileURLToPath(import.meta.url));

// isMain reports whether the module at url is the script node was started with.
export function isMain(url) {
  if (!process.argv[1]) {
    return false;
  }
  try {
    return pathToFileURL(fs.realpathSync(process.argv[1])).href === pathToFileURL(fs.realpathSync(fileURLToPath(url))).href;
  } catch {
    return false;
  }
}
