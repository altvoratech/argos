#!/usr/bin/env node
"use strict";
// Runs the native binary that npm installed for this system.
const { spawn } = require("node:child_process");

const target = `${process.platform}-${process.arch}`;
const windows = process.platform === "win32";
let binary;
try {
  binary = require.resolve(`@altvoratech/argos-${target}/bin/argos${windows ? ".exe" : ""}`);
} catch {
  console.error(
    `argos: no binary installed for ${target}.\n` +
      "Reinstall without --omit=optional. If the system is not supported, build it with Go: https://github.com/altvoratech/argos#build-from-source",
  );
  process.exit(3);
}

// A supervisor may signal only this process. Let watch release its lock first.
// Windows already delivers Ctrl+C to the child, and child.kill would end it
// abruptly there: only stay alive until it exits.
const child = spawn(binary, process.argv.slice(2), { stdio: "inherit" });
const signals = ["SIGINT", "SIGTERM", "SIGHUP", ...(windows ? ["SIGBREAK"] : [])];
const forward = windows ? () => {} : (signal) => child.kill(signal);
for (const signal of signals) process.on(signal, forward);
child.on("error", (error) => {
  console.error(`argos: cannot run the ${target} binary (${error.code})`);
  process.exitCode = 3;
});
child.on("exit", (code, signal) => {
  for (const name of signals) process.off(name, forward);
  if (signal) process.kill(process.pid, signal);
  else process.exitCode = code;
});
