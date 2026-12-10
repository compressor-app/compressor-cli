#!/usr/bin/env node
"use strict";

// cmpsr is a program written in Go. This file is what npm puts on the PATH: it
// starts the binary for this computer and gets out of the way.

const { spawn } = require("node:child_process");
const { chmodSync, existsSync } = require("node:fs");
const { join } = require("node:path");

const name = `cmpsr-${process.platform}-${process.arch}${process.platform === "win32" ? ".exe" : ""}`;
const binary = process.env.CMPSR_BINARY || join(__dirname, "bin", name);

if (!existsSync(binary)) {
    console.error(`cmpsr has no build for ${process.platform} ${process.arch} in this package.`);
    console.error("Builds for other systems: https://github.com/compressor-app/compressor-cli/releases");
    process.exit(1);
}

function start(retry) {
    const child = spawn(binary, process.argv.slice(2), { stdio: "inherit", windowsHide: true });

    child.on("error", (err) => {
        // A package manager that dropped the executable bit.
        if (err.code === "EACCES" && retry) {
            try {
                chmodSync(binary, 0o755);

                return start(false);
            } catch {
                // Reported below.
            }
        }

        console.error(`cmpsr could not start: ${err.message}`);
        process.exit(1);
    });

    // Ctrl+C reaches the binary by itself; a signal sent to this process only is passed on.
    for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"]) {
        process.on(signal, () => {
            if (signal !== "SIGINT") {
                child.kill(signal);
            }
        });
    }

    child.on("exit", (code, signal) => {
        if (signal) {
            process.removeAllListeners(signal);
            process.kill(process.pid, signal);

            return;
        }

        process.exit(code ?? 1);
    });
}

start(true);
