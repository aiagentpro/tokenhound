#!/usr/bin/env node
// Build the seven npm package directories from a release's archives (AD-17).
//
//   node dist/npm/build.mjs --dist <dir> --version X.Y.Z --out <dir>
//
// <dir> from --dist holds the GoReleaser archives tokenhound_<version>_<os>_<arch>
// (.tar.gz, .zip on Windows) and checksums.txt. Every archive's sha256 is checked
// against checksums.txt before anything is written; the binary inside the verified
// archive is copied unchanged into @tokenhound/<os>-<cpu>/bin/. The main package
// tokenhound gets the launcher and exact-pinned optionalDependencies on all six.
// Verifying the cosign bundle over checksums.txt is the caller's job (release.yml).
//
// Exit codes: 0 built, 1 verification or extraction failed (nothing written),
// 2 usage error.
import { execFileSync } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { MAIN, TARGETS, UsageError, archiveName, here, isMain, parseArgs, parseVersion, tarCommand } from './lib.mjs';

const templates = path.join(here, 'templates');

export class BuildError extends Error {}

// parseChecksums reads GoReleaser's checksums.txt ("<sha256>  <name>" lines).
export function parseChecksums(text) {
  const sums = new Map();
  for (const line of text.split(/\r?\n/)) {
    const m = /^([0-9a-f]{64}) [ *]?(.+)$/.exec(line.trim());
    if (m) {
      sums.set(m[2], m[1]);
    }
  }
  return sums;
}

function sha256(file) {
  return crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex');
}

// verifyArchives checks that all six archives exist and match checksums.txt and
// returns them as [{target, archive (absolute path)}]. It writes nothing.
export function verifyArchives(dist, version) {
  const sumsFile = path.join(dist, 'checksums.txt');
  if (!fs.existsSync(sumsFile)) {
    throw new BuildError(`checksums.txt not found in ${dist}`);
  }
  const sums = parseChecksums(fs.readFileSync(sumsFile, 'utf8'));
  const missing = [];
  const verified = [];
  for (const t of TARGETS) {
    const name = archiveName(version, t);
    const file = path.join(dist, name);
    if (!fs.existsSync(file)) {
      missing.push(name);
      continue;
    }
    const want = sums.get(name);
    if (!want) {
      throw new BuildError(`${name} is not listed in checksums.txt`);
    }
    const got = sha256(file);
    if (got !== want) {
      throw new BuildError(`checksum mismatch for ${name}: sha256 ${got}, checksums.txt says ${want}`);
    }
    verified.push({ target: t, archive: file });
  }
  if (missing.length > 0) {
    throw new BuildError(`missing archive(s) in ${dist}: ${missing.join(', ')}`);
  }
  return verified;
}

// extract unpacks one archive into dir with the system tar (unzip for .zip). It runs
// from the archive's directory with a bare file name, so no drive-letter colon reaches
// tar's -f (GNU tar would read it as host:path).
function extract(archive, dir) {
  const opts = { cwd: path.dirname(archive), stdio: ['ignore', 'ignore', 'pipe'] };
  const base = path.basename(archive);
  if (!base.endsWith('.zip')) {
    run(tarCommand(), ['-xzf', base, '-C', dir], opts, base);
    return;
  }
  try {
    execFileSync('unzip', ['-q', '-o', base, '-d', dir], opts);
  } catch {
    // No unzip (stock Windows): bsdtar, the system tar on Windows and macOS, reads zip.
    run(tarCommand(), ['-xf', base, '-C', dir], opts, base);
  }
}

function run(cmd, args, opts, base) {
  try {
    execFileSync(cmd, args, opts);
  } catch {
    throw new BuildError(`cannot extract ${base} with ${path.basename(cmd)}`);
  }
}

function render(template, vars) {
  return fs
    .readFileSync(path.join(templates, template), 'utf8')
    .replace(/\{\{(\w+)\}\}/g, (m, k) => (k in vars ? vars[k] : m));
}

function readTemplate(name) {
  return JSON.parse(fs.readFileSync(path.join(templates, name), 'utf8'));
}

function writeJSON(file, obj) {
  fs.writeFileSync(file, JSON.stringify(obj, null, 2) + '\n');
}

// platformPackage returns package.json for one platform package.
export function platformPackage(t, version) {
  const pkg = readTemplate('platform-package.json');
  pkg.name = t.name;
  pkg.version = version;
  pkg.description = `The TokenHound binary for ${t.os} ${t.cpu}. Install tokenhound instead.`;
  pkg.os = [t.os];
  pkg.cpu = [t.cpu];
  return pkg;
}

// mainPackage returns package.json for the main tokenhound package.
export function mainPackage(version) {
  const pkg = readTemplate('main-package.json');
  pkg.version = version;
  pkg.optionalDependencies = Object.fromEntries(TARGETS.map((t) => [t.name, version]));
  return pkg;
}

// build verifies the archives in dist and writes the seven package directories to out.
// It returns the absolute package directories, platform packages first.
export function build({ dist, version, out, log = () => {} }) {
  if (!parseVersion(version)) {
    throw new UsageError(`--version ${version} is not a semantic version (no leading v)`);
  }
  const verified = verifyArchives(dist, version);
  log(`verified ${verified.length} archives against checksums.txt`);

  const work = fs.mkdtempSync(path.join(os.tmpdir(), 'tokenhound-npm-'));
  try {
    const staged = [];
    for (const { target: t, archive } of verified) {
      const dir = path.join(work, t.name);
      fs.mkdirSync(dir, { recursive: true });
      extract(archive, dir);
      for (const f of [t.exe, 'LICENSE', 'NOTICE']) {
        if (!fs.statSync(path.join(dir, f), { throwIfNoEntry: false })?.isFile()) {
          throw new BuildError(`${path.basename(archive)} has no ${f}`);
        }
      }
      staged.push({ t, dir, archive: path.basename(archive) });
    }

    fs.mkdirSync(out, { recursive: true });
    const dirs = [];
    for (const { t, dir, archive } of staged) {
      const pkgDir = path.resolve(out, t.name);
      fs.rmSync(pkgDir, { recursive: true, force: true });
      fs.mkdirSync(path.join(pkgDir, 'bin'), { recursive: true });
      const binary = path.join(pkgDir, 'bin', t.exe);
      fs.copyFileSync(path.join(dir, t.exe), binary);
      fs.chmodSync(binary, 0o755);
      fs.copyFileSync(path.join(dir, 'LICENSE'), path.join(pkgDir, 'LICENSE'));
      fs.copyFileSync(path.join(dir, 'NOTICE'), path.join(pkgDir, 'NOTICE'));
      writeJSON(path.join(pkgDir, 'package.json'), platformPackage(t, version));
      fs.writeFileSync(
        path.join(pkgDir, 'README.md'),
        render('platform-README.md', { name: t.name, os: t.os, cpu: t.cpu, version, archive }),
      );
      dirs.push(pkgDir);
      log(`wrote ${t.name}`);
    }

    const mainDir = path.resolve(out, MAIN);
    fs.rmSync(mainDir, { recursive: true, force: true });
    fs.mkdirSync(path.join(mainDir, 'bin'), { recursive: true });
    const launcher = path.join(mainDir, 'bin', 'tokenhound.js');
    fs.copyFileSync(path.join(here, 'tokenhound', 'bin', 'tokenhound.js'), launcher);
    fs.chmodSync(launcher, 0o755);
    fs.copyFileSync(path.join(here, 'tokenhound', 'README.md'), path.join(mainDir, 'README.md'));
    // LICENSE and NOTICE come from a verified archive, like the binaries.
    fs.copyFileSync(path.join(staged[0].dir, 'LICENSE'), path.join(mainDir, 'LICENSE'));
    fs.copyFileSync(path.join(staged[0].dir, 'NOTICE'), path.join(mainDir, 'NOTICE'));
    writeJSON(path.join(mainDir, 'package.json'), mainPackage(version));
    dirs.push(mainDir);
    log(`wrote ${MAIN}`);
    return dirs;
  } finally {
    fs.rmSync(work, { recursive: true, force: true });
  }
}

const USAGE = 'usage: node build.mjs --dist <dir> --version X.Y.Z --out <dir>';

export function main(argv, { stdout = process.stdout, stderr = process.stderr } = {}) {
  let args;
  try {
    args = parseArgs(argv);
    if (!args.dist || !args.version || !args.out || args._.length > 0) {
      throw new UsageError(USAGE);
    }
    build({ dist: args.dist, version: args.version, out: args.out, log: (m) => stdout.write(`build: ${m}\n`) });
    return 0;
  } catch (err) {
    stderr.write(`build: ${err.message}\n`);
    if (err instanceof UsageError) {
      return 2;
    }
    if (!(err instanceof BuildError)) {
      stderr.write(`${err.stack}\n`);
    }
    return 1;
  }
}

if (isMain(import.meta.url)) {
  process.exitCode = main(process.argv.slice(2));
}
