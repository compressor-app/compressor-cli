// What npm puts on the PATH: a small script that starts the Go binary.

import { execFile } from "node:child_process";
import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

const LAUNCHER = resolve(__dirname, "../npm/cmpsr.js");
const BINARY = process.env.CMPSR_BIN ?? resolve(__dirname, "../bin/cmpsr" + (process.platform === "win32" ? ".exe" : ""));

function launch(args: string[], env: Record<string, string> = {}): Promise<{ code: number; stdout: string; stderr: string }> {
    return new Promise((done) => {
        execFile(process.execPath, [LAUNCHER, ...args], { encoding: "utf8", env: { ...process.env, NO_COLOR: "1", ...env } }, (err, stdout, stderr) =>
            done({ code: err ? ((err as { code?: number }).code ?? 1) : 0, stdout, stderr })
        );
    });
}

describe("npm launcher", () => {
    it("starts the binary and passes arguments and output through", async () => {
        expect(existsSync(BINARY)).toBe(true);

        const result = await launch(["--version"], { CMPSR_BINARY: BINARY });

        expect(result.code).toBe(0);
        expect(result.stdout).toMatch(/^cmpsr \d+\.\d+\.\d+/);
    });

    it("passes the exit code through", async () => {
        const result = await launch(["--no-such-flag"], { CMPSR_BINARY: BINARY });

        expect(result.code).toBe(2);
        expect(result.stderr).toContain("--no-such-flag");
    });

    it("finds the binary of this system in the package", async () => {
        // scripts/build.sh puts it there.
        const result = await launch(["--version"], { CMPSR_BINARY: "" });

        expect(result.code).toBe(0);
        expect(result.stdout).toContain("cmpsr");
    });
});
