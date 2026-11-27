#!/usr/bin/env node
// TokenHound npm launcher (AD-17). It carries no logic beyond finding the native
// binary in the platform package npm installed (@tokenhound/<os>-<arch>) and running
// it with the same arguments, stdin, stdout and stderr. SIGINT, SIGTERM and SIGHUP are
// forwarded to the binary (on Windows the console delivers Ctrl+C to it directly), and its exit code (0, 1 or 2) becomes this process's
// exit code. A binary killed by a signal re-raises that signal here.
'use strict';

const { spawn } = require('child_process');
const os = require('os');

// The six platforms TokenHound ships, as Node's process.platform-process.arch.
const SUPPORTED = [
  'darwin-arm64',
  'darwin-x64',
  'linux-arm64',
  'linux-x64',
  'win32-arm64',
  'win32-x64',
];

// POSIX signals forwarded to the binary. On Windows the console already delivers
// CTRL_C_EVENT to the binary, and child.kill() would TerminateProcess it, so the
// launcher only ignores SIGINT and SIGTERM there and waits for the binary to exit.
const FORWARDED = process.platform === 'win32' ? [] : ['SIGINT', 'SIGTERM', 'SIGHUP'];
const IGNORED = process.platform === 'win32' ? ['SIGINT', 'SIGTERM'] : [];

// The npm scope of the platform packages. Only @tokenhound/<os>-<arch> is resolved;
// the old unscoped tokenhound-<os>-<arch> placeholders are never used.
const SCOPE = '@tokenhound';

// binaryPath returns the absolute path of the native binary for platform and arch,
// or null when the platform is unsupported or its package is not installed.
function binaryPath(platform, arch, resolve) {
  const key = platform + '-' + arch;
  if (SUPPORTED.indexOf(key) === -1) {
    return null;
  }
  const exe = platform === 'win32' ? 'tokenhound.exe' : 'tokenhound';
  try {
    return resolve(SCOPE + '/' + key + '/bin/' + exe);
  } catch (err) {
    return null;
  }
}

function missingMessage(platform, arch) {
  return (
    'TokenHound has no binary for ' + platform + '-' + arch +
    ' in this install. See https://github.com/aiagentpro/tokenhound#install\n'
  );
}

function main() {
  const bin = binaryPath(process.platform, process.arch, require.resolve);
  if (bin === null) {
    process.stderr.write(missingMessage(process.platform, process.arch));
    process.exit(2);
  }

  const child = spawn(bin, process.argv.slice(2), { stdio: 'inherit' });

  const handlers = {};
  FORWARDED.forEach(function (sig) {
    handlers[sig] = function () {
      if (child.exitCode === null && child.signalCode === null) {
        child.kill(sig);
      }
    };
    process.on(sig, handlers[sig]);
  });
  IGNORED.forEach(function (sig) {
    process.on(sig, function () {});
  });

  child.on('error', function (err) {
    process.stderr.write('TokenHound could not start ' + bin + ': ' + (err.code || 'error') + '\n');
    process.exit(2);
  });

  child.on('exit', function (code, signal) {
    if (signal) {
      // Die the same way the binary did: drop our handler and re-raise the signal.
      FORWARDED.forEach(function (sig) {
        process.removeListener(sig, handlers[sig]);
      });
      const num = os.constants.signals[signal] || 0;
      try {
        process.kill(process.pid, signal);
      } catch (err) {
        process.exit(128 + num);
      }
      // Fallback if the signal does not end this process.
      setTimeout(function () {
        process.exit(128 + num);
      }, 1000);
      return;
    }
    process.exit(code === null ? 2 : code);
  });
}

if (require.main === module) {
  main();
}

module.exports = { SCOPE, SUPPORTED, binaryPath, missingMessage };
