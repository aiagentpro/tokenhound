'use strict';
// A stand-in for the native tokenhound binary, used by launcher.test.mjs.
//
// On macOS and Linux the fake binary is a small `#!/usr/bin/env node` script that
// requires this file. On Windows it is a copy of node.exe named tokenhound.exe, and
// this file is preloaded through NODE_OPTIONS=--require: there node reads the first
// argument as a script path, so the fake takes its basename back as the first
// argument and stops node from running it.
//
// Commands (the first argument):
//   exit N        exit with code N
//   args ...      print the remaining arguments as JSON
//   scan -        copy stdin to stdout as "stdin:<data>", write "fake stderr" to
//                 stderr, exit 1
//   wait [trap]   print "ready", then wait; with trap, SIGINT, SIGTERM or SIGHUP prints
//                 "caught <signal>" and exits 3
//   version       print "tokenhound fake"
const path = require('path');

function fake(args) {
  const cmd = args[0];
  const rest = args.slice(1);
  switch (cmd) {
    case 'exit':
      process.exit(Number(rest[0]));
      break;
    case 'args':
      process.stdout.write(JSON.stringify(rest) + '\n');
      break;
    case 'scan': {
      const chunks = [];
      process.stdin.on('data', (c) => chunks.push(c));
      process.stdin.on('end', () => {
        process.stdout.write('stdin:' + Buffer.concat(chunks).toString('utf8'));
        process.stderr.write('fake stderr\n');
        process.exitCode = 1;
      });
      break;
    }
    case 'wait':
      if (rest[0] === 'trap') {
        for (const sig of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
          process.on(sig, () => {
            process.stdout.write('caught ' + sig + '\n');
            process.exit(3);
          });
        }
      }
      setInterval(() => {}, 1000);
      process.stdout.write('ready\n');
      break;
    case 'version':
      process.stdout.write('tokenhound fake\n');
      break;
    default:
      process.stderr.write('fake: unknown command ' + cmd + '\n');
      process.exit(99);
  }
}

module.exports = { fake };

// Preloaded into a node.exe copy named tokenhound.exe (Windows).
if (require.main !== module && /^tokenhound(\.exe)?$/i.test(path.basename(process.execPath)) && process.argv[1]) {
  require('module').runMain = function () {};
  fake([path.basename(process.argv[1]), ...process.argv.slice(2)]);
}
