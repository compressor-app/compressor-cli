"use strict";

// Stops `npm publish` when a binary is missing: the package holds one per system.

const { existsSync } = require("node:fs");
const { join } = require("node:path");

const wanted = ["cmpsr-darwin-arm64", "cmpsr-darwin-x64", "cmpsr-linux-x64", "cmpsr-linux-arm64", "cmpsr-win32-x64.exe"];
const missing = wanted.filter((name) => !existsSync(join(__dirname, "bin", name)));

if (missing.length > 0) {
    console.error(`Missing in npm/bin: ${missing.join(", ")}. Run scripts/build.sh all first.`);
    process.exit(1);
}
