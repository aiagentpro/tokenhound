#!/usr/bin/env node
// Publish the packages written by build.mjs, or bootstrap the package names.
//
//   node dist/npm/publish.mjs --out <dir> [--dry-run]
//   node dist/npm/publish.mjs bootstrap [--work <dir>] [--dry-run]
//
// Publish: the six platform packages first, the main package last, each with
// `npm publish --provenance --access public`. A version already on npm is skipped, so
// a re-run finishes the job. A version lower than the package's current `latest` (a
// backport) is published with `--tag release-X.Y`, so `latest` never moves backward.
// Authentication is OIDC trusted publishing (npm 11.5.1 or later); no token is read.
//
// Bootstrap (npm-bootstrap.yml only): publish a 0.0.0 placeholder of each package
// that does not exist yet, so trusted publishing can be configured for it. It refuses
// when every package already exists. Each missing name is published once, in order;
// the first failure stops the run (a re-run picks up the names still missing).
// --work defaults to bin/npm-bootstrap.
//
// --dry-run prints the npm publish commands instead of running them; `npm view`
// still runs. Exit codes: 0 done, 1 a check or npm command failed, 2 usage error.
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { MAIN, PACKAGES, TARGETS, UsageError, compareVersions, here, isMain, parseArgs, parseVersion } from './lib.mjs';

export class PublishError extends Error {}

const LIFECYCLE = ['preinstall', 'install', 'postinstall', 'prepublish', 'preprepare', 'prepare', 'postprepare', 'prepack', 'postpack', 'prepublishOnly', 'publish', 'postpublish'];

// npmView returns {versions: [...], latest} for a package, or null when npm says E404.
export function npmView(name) {
  let out;
  try {
    out = execFileSync('npm', ['view', name, 'versions', 'dist-tags', '--json'], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    });
  } catch (err) {
    const text = `${err.stdout || ''}${err.stderr || ''}`;
    if (/E404/.test(text)) {
      return null;
    }
    throw new PublishError(`npm view ${name} failed`);
  }
  return normalizeView(out);
}

// normalizeView turns `npm view <name> versions dist-tags --json` output into
// {versions, latest}.
export function normalizeView(out) {
  const data = out.trim() === '' ? {} : JSON.parse(out);
  let versions = data.versions || [];
  if (!Array.isArray(versions)) {
    versions = [versions];
  }
  const tags = data['dist-tags'] || {};
  return { versions, latest: tags.latest || null };
}

// decide returns what to do with one package: {action: 'skip'} when the version is
// already on npm, else {action: 'publish', tag} where tag is null for latest, next for
// a prerelease, or release-X.Y for a backport below the current latest.
export function decide(version, info) {
  if (info && info.versions.includes(version)) {
    return { action: 'skip', tag: null };
  }
  if (parseVersion(version).pre.length > 0) {
    return { action: 'publish', tag: 'next' };
  }
  if (info && info.latest && compareVersions(version, info.latest) < 0) {
    const v = parseVersion(version);
    return { action: 'publish', tag: `release-${v.major}.${v.minor}` };
  }
  return { action: 'publish', tag: null };
}

// readPackages loads the seven package.json files from out and checks they are
// consistent: one version, no build metadata, exact pins, no lifecycle scripts.
export function readPackages(out) {
  const pkgs = [];
  for (const name of PACKAGES) {
    const dir = path.resolve(out, name);
    const file = path.join(dir, 'package.json');
    if (!fs.existsSync(file)) {
      throw new PublishError(`${name}: ${file} not found; run build.mjs first`);
    }
    const pkg = JSON.parse(fs.readFileSync(file, 'utf8'));
    if (pkg.name !== name) {
      throw new PublishError(`${file}: name is ${pkg.name}, want ${name}`);
    }
    for (const s of LIFECYCLE) {
      if (pkg.scripts && s in pkg.scripts) {
        throw new PublishError(`${name}: has a ${s} script; packages carry no scripts`);
      }
    }
    const t = TARGETS.find((x) => x.name === name);
    if (t) {
      if (!fs.statSync(path.join(dir, 'bin', t.exe), { throwIfNoEntry: false })?.isFile()) {
        throw new PublishError(`${name}: bin/${t.exe} not found`);
      }
      if (JSON.stringify(pkg.os) !== JSON.stringify([t.os]) || JSON.stringify(pkg.cpu) !== JSON.stringify([t.cpu])) {
        throw new PublishError(`${name}: os ${JSON.stringify(pkg.os)} cpu ${JSON.stringify(pkg.cpu)}, want ["${t.os}"] ["${t.cpu}"]`);
      }
    }
    pkgs.push({ name, dir, version: pkg.version, pkg });
  }
  const version = pkgs[0].version;
  const v = parseVersion(version);
  if (!v) {
    throw new PublishError(`${pkgs[0].name}: version ${version} is not a semantic version`);
  }
  if (v.build) {
    throw new PublishError(`version ${version} has build metadata, which npm drops; publish only release versions`);
  }
  for (const p of pkgs) {
    if (p.version !== version) {
      throw new PublishError(`${p.name}: version ${p.version}, want ${version} like the other packages`);
    }
  }
  const main = pkgs[pkgs.length - 1].pkg;
  for (const t of TARGETS) {
    const pin = main.optionalDependencies && main.optionalDependencies[t.name];
    if (pin !== version) {
      throw new PublishError(`${MAIN}: optionalDependencies.${t.name} is ${pin}, want exactly ${version}`);
    }
  }
  return pkgs;
}

// publishArgs returns the npm arguments that publish dir.
export function publishArgs(dir, tag) {
  const args = ['publish', dir, '--provenance', '--access', 'public'];
  if (tag) {
    args.push('--tag', tag);
  }
  return args;
}

function npmExec(args) {
  try {
    execFileSync('npm', args, { stdio: 'inherit' });
  } catch {
    throw new PublishError(`npm ${args[0]} ${args[1]} failed`);
  }
}

// publishAll publishes the packages in out in order and returns one result per package.
export function publishAll({ out, dryRun = false, view = npmView, exec = npmExec, log = () => {} }) {
  const pkgs = readPackages(out);
  const results = [];
  for (const p of pkgs) {
    const d = decide(p.version, view(p.name));
    if (d.action === 'skip') {
      log(`${p.name}@${p.version} is already on npm; skipped`);
      results.push({ name: p.name, ...d });
      continue;
    }
    const args = publishArgs(p.dir, d.tag);
    if (dryRun) {
      log(`dry run: npm ${args.join(' ')}`);
    } else {
      log(`publishing ${p.name}@${p.version}${d.tag ? ` with tag ${d.tag}` : ''}`);
      exec(args);
    }
    results.push({ name: p.name, ...d, args });
  }
  return results;
}

// placeholderPackage returns the 0.0.0 package.json that reserves name.
export function placeholderPackage(name) {
  return {
    name,
    version: '0.0.0',
    description: 'Placeholder that reserves this name for TokenHound. Install tokenhound.',
    homepage: 'https://github.com/aiagentpro/tokenhound#readme',
    repository: {
      type: 'git',
      url: 'git+https://github.com/aiagentpro/tokenhound.git',
      directory: 'dist/npm',
    },
    license: 'Apache-2.0',
    files: ['README.md'],
  };
}

// bootstrap publishes a 0.0.0 placeholder of every package missing from npm.
export function bootstrap({ work, dryRun = false, view = npmView, exec = npmExec, log = () => {} }) {
  const missing = PACKAGES.filter((name) => view(name) === null);
  if (missing.length === 0) {
    throw new PublishError(`every package already exists on npm (${PACKAGES.join(', ')}); nothing to bootstrap`);
  }
  const readme = fs.readFileSync(path.join(here, 'templates', 'placeholder-README.md'), 'utf8');
  const results = [];
  for (const name of missing) {
    const dir = path.resolve(work, name);
    fs.rmSync(dir, { recursive: true, force: true });
    fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(path.join(dir, 'package.json'), JSON.stringify(placeholderPackage(name), null, 2) + '\n');
    fs.writeFileSync(path.join(dir, 'README.md'), readme.replace(/\{\{name\}\}/g, name));
    const args = ['publish', dir, '--access', 'public'];
    if (dryRun) {
      log(`dry run: npm ${args.join(' ')}`);
    } else {
      log(`publishing placeholder ${name}@0.0.0`);
      exec(args);
    }
    results.push({ name, args });
  }
  return results;
}

export const BOOTSTRAP_WORK = path.join('bin', 'npm-bootstrap');

const USAGE =
  'usage: node publish.mjs --out <dir> [--dry-run]\n       node publish.mjs bootstrap [--work <dir>] [--dry-run]';

export function main(argv, { stdout = process.stdout, stderr = process.stderr, view, exec } = {}) {
  const log = (m) => stdout.write(`publish: ${m}\n`);
  try {
    const args = parseArgs(argv, ['dryRun']);
    const deps = { dryRun: Boolean(args.dryRun), log };
    if (view) deps.view = view;
    if (exec) deps.exec = exec;
    if (args._.length === 1 && args._[0] === 'bootstrap') {
      if (args.out || args.work === '') {
        throw new UsageError(USAGE);
      }
      bootstrap({ work: args.work || BOOTSTRAP_WORK, ...deps });
      return 0;
    }
    if (args._.length > 0 || !args.out || args.work) {
      throw new UsageError(USAGE);
    }
    publishAll({ out: args.out, ...deps });
    return 0;
  } catch (err) {
    stderr.write(`publish: ${err.message}\n`);
    if (err instanceof UsageError) {
      return 2;
    }
    if (!(err instanceof PublishError)) {
      stderr.write(`${err.stack}\n`);
    }
    return 1;
  }
}

if (isMain(import.meta.url)) {
  process.exitCode = main(process.argv.slice(2));
}
