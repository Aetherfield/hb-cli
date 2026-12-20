#!/usr/bin/env node
// Runs the hb program from the package for this system, which npm installed as
// an optional dependency.
"use strict";
const { spawn } = require("node:child_process");

const name = `@aetherfield/hb-${process.platform}-${process.arch}`;
let exe;
try {
  exe = require.resolve(`${name}/bin/${process.platform === "win32" ? "hb.exe" : "hb"}`);
} catch {
  if (require("../package.json").optionalDependencies[name]) {
    console.error(`hb: 缺少 ${name}。安装时不要用 --omit=optional 或 --no-optional，然后重新安装 @aetherfield/hb。`);
  } else {
    console.error(`hb: 没有 ${process.platform} ${process.arch} 的版本。`);
  }
  process.exit(1);
}

const child = spawn(exe, process.argv.slice(2), { stdio: "inherit" });

// The terminal sends Ctrl-C to hb as well: stay until hb has ended.
process.on("SIGINT", () => {});
for (const s of ["SIGTERM", "SIGHUP"]) process.on(s, () => child.kill(s));

child.on("error", (e) => {
  console.error(`hb: ${e.message}`);
  process.exit(1);
});
child.on("exit", (code, signal) => {
  if (signal) {
    process.removeAllListeners(signal);
    process.kill(process.pid, signal);
  } else {
    process.exit(code);
  }
});
