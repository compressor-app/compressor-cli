// End to end: the built program against a small server that plays the API,
// the dashboard and the storage the results are downloaded from.

import { execFile } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import http from "node:http";
import type { AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StdioClientTransport } from "@modelcontextprotocol/sdk/client/stdio.js";
import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";

// The Go binary under test: `go build -o bin/cmpsr ./cmd/cmpsr`, or CMPSR_BIN.
const CLI = process.env.CMPSR_BIN ?? resolve(__dirname, "../bin/cmpsr" + (process.platform === "win32" ? ".exe" : ""));
const KEY = "k".repeat(40);

interface Seen {
    method: string;
    url: string;
    headers: http.IncomingHttpHeaders;
    body: Buffer;
}

let server: http.Server;
let base: string;
let work: string;
let seen: Seen[];
let polls: number;
let flaky: number;
let approved: boolean;
let revoked: string[];

const json = (res: http.ServerResponse, status: number, body: unknown, headers: Record<string, string> = {}): void => {
    res.writeHead(status, { "content-type": "application/json", ...headers });
    res.end(JSON.stringify(body));
};

function job(id: string, name: string, size: number, format = "png"): Record<string, unknown> {
    return {
        id,
        url: `${base}/d/${id}`,
        input: { name, type: "image", format: "png", mime: "image/png", size, sha1: "a".repeat(40) },
        output: { name, type: "image", format, mime: "image/png", size: name.startsWith("opt") ? size : 4, sha1: "b".repeat(40) }
    };
}

beforeAll(async () => {
    if (!existsSync(CLI)) {
        throw new Error(`${CLI} is missing: run \`go build -o bin/cmpsr ./cmd/cmpsr\` before the tests`);
    }

    server = http.createServer((req, res) => {
        const chunks: Buffer[] = [];

        req.on("data", (chunk: Buffer) => chunks.push(chunk));
        req.on("end", () => {
            const body = Buffer.concat(chunks);
            const url = req.url ?? "";

            seen.push({ method: req.method ?? "", url, headers: req.headers, body });

            if (url.startsWith("/d/")) {
                res.writeHead(200, { "content-length": 4 });
                return res.end("tiny");
            }

            if (url === "/cli/login") {
                return json(res, 200, { success: true, device_code: "device-secret", user_code: "BCDF-GHJK", verification_uri: `${base}/cli`, expires_in: 600, interval: 1 });
            }

            if (url === "/cli/token" && req.method === "POST") {
                if (!approved) {
                    approved = true;
                    return json(res, 400, { success: false, code: "authorization_pending", message: "Waiting." });
                }

                return json(res, 200, { success: true, api_key: KEY, key: { name: "cmpsr (test)", prefix: "kkkkkkkk" }, account: { id: "acc1" }, user: { email: "dev@example.com" } });
            }

            if (url === "/cli/token" && req.method === "DELETE") {
                revoked.push(String(req.headers.authorization));
                return json(res, 200, { success: true });
            }

            if (url === "/v1/status") {
                return json(res, 200, { success: true });
            }

            if (req.headers.authorization !== `Bearer ${KEY}`) {
                return json(res, 401, { success: false, status: 401, code: "unauthorized", id: "req_401", message: "Invalid API key." });
            }

            if (url === "/v1/account") {
                return json(res, 200, { id: "req_1", account: { id: "acc1", max_file_size: 1000 }, key: { name: "test", prefix: "kkkkkkkk" }, quota: { limit: 1000, used: 250, remaining: 750, resets_at: 1900000000 } });
            }

            if (url === "/v1/upload") {
                const text = body.toString("latin1");
                const name = /name="file"; filename="([^"]*)"/.exec(text)?.[1] ?? "";
                const size = text.split("\r\n\r\n").pop()?.split("\r\n--")[0]?.length ?? 0;
                const data = /name="data"\r\nContent-Type: application\/json\r\n\r\n(.*)\r\n/.exec(text)?.[1];
                const options = data ? (JSON.parse(data) as { image?: { output?: { format?: string } }; async?: boolean }) : {};

                if (name.startsWith("flaky") && flaky-- > 0) {
                    return json(res, 503, { success: false, status: 503, code: "unavailable", id: "req_503", message: "Try again." });
                }

                if (name.startsWith("bad")) {
                    return json(res, 422, { success: false, status: 422, code: "validation_failed", id: "req_422", message: "Validation failed", errors: [{ field: "image.resize.width", message: "Too big" }] });
                }

                if (name.startsWith("long")) {
                    return json(res, 504, { success: false, status: 504, code: "job_timeout", id: "job_long", message: "Still processing." });
                }

                if (options.async) {
                    return json(res, 202, { id: "job_async", status: "enqueued" });
                }

                return json(res, 200, { success: true, ...job(`job_${name}`, name, size, options.image?.output?.format) });
            }

            if (url === "/v1/fetch") {
                return json(res, 200, { success: true, ...job("job_url", "hero.png", 100) });
            }

            if (url === "/v1/jobs/job_long") {
                return polls++ < 1
                    ? json(res, 200, { id: "job_long", status: "processing" })
                    : json(res, 200, { status: "completed", ...job("job_long", "long.png", 9) });
            }

            return json(res, 404, { success: false, status: 404, code: "job_not_found", id: "req_404", message: "Job not found." });
        });
    });

    await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
    base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
    work = mkdtempSync(join(tmpdir(), "cmpsr-cli-"));
});

afterAll(() => {
    server.close();
    server.closeAllConnections();
    rmSync(work, { recursive: true, force: true });
});

beforeEach(() => {
    seen = [];
    polls = 0;
    flaky = 1;
    approved = false;
    revoked = [];
});

interface Run {
    code: number;
    stdout: string;
    stderr: string;
}

function run(args: string[], options: { env?: Record<string, string>; cwd?: string; input?: string } = {}): Promise<Run> {
    return new Promise((done) => {
        const child = execFile(
            CLI,
            args,
            {
                cwd: options.cwd ?? work,
                encoding: "utf8",
                env: {
                    PATH: process.env.PATH ?? "",
                    HOME: work,
                    CMPSR_CONFIG_DIR: join(work, "config"),
                    CMPSR_NO_KEYCHAIN: "1",
                    COMPRESSOR_API_URL: base,
                    COMPRESSOR_APP_URL: base,
                    COMPRESSOR_API_KEY: KEY,
                    NO_COLOR: "1",
                    ...options.env
                }
            },
            (err, stdout, stderr) => done({ code: err ? ((err as { code?: number }).code ?? 1) : 0, stdout, stderr })
        );

        child.stdin?.end(options.input ?? "");
    });
}

function folder(name: string, files: Record<string, string>): string {
    const path = join(work, name);

    rmSync(path, { recursive: true, force: true });
    mkdirSync(path, { recursive: true });

    for (const [file, content] of Object.entries(files)) {
        mkdirSync(join(path, file, ".."), { recursive: true });
        writeFileSync(join(path, file), content);
    }

    return path;
}

describe("compress", () => {
    it("uploads a file and writes the result next to it", async () => {
        const dir = folder("one", { "photo.png": "x".repeat(100) });
        const result = await run(["photo.png"], { cwd: dir });

        expect(result.code).toBe(0);
        // A plain Windows console gets -> instead of →.
        expect(result.stdout.replaceAll("->", "→")).toContain("photo.png  100 B → 4 B  -96.0%  → photo.min.png");
        expect(readFileSync(join(dir, "photo.min.png"), "utf8")).toBe("tiny");
        expect(readFileSync(join(dir, "photo.png"), "utf8")).toHaveLength(100);

        const upload = seen.find((request) => request.url === "/v1/upload");

        expect(upload?.headers["idempotency-key"]).toMatch(/^[0-9a-f-]{36}$/);
        expect(upload?.headers["user-agent"]).toMatch(/^cmpsr\//);
        expect(Number(upload?.headers["content-length"])).toBe(upload?.body.length);
    });

    it("sends options, converts and mirrors a folder into --out-dir", async () => {
        const dir = folder("many", { "a.png": "aaaaaaaaaa", "sub/b.png": "bbbbbbbbbb", "notes.txt": "n" });
        const result = await run([".", "-r", "--format", "webp", "--width", "300", "-d", "out", "--json"], { cwd: dir });
        const output = JSON.parse(result.stdout) as { results: Array<{ path: string; status: string }>; summary: Record<string, number> };

        expect(result.code).toBe(0);
        expect(output.summary).toMatchObject({ total: 2, completed: 2, failed: 0, input_bytes: 20, output_bytes: 8 });
        expect(output.results.map((entry) => entry.path).sort()).toEqual([join("out", "a.webp"), join("out", "sub", "b.webp")]);
        expect(existsSync(join(dir, "out/sub/b.webp"))).toBe(true);
        expect(seen.find((request) => request.url === "/v1/upload")?.body.toString()).toContain('{"image":{"output":{"format":"webp"},"resize":{"width":300}}}');
    });

    it("replaces in place with a backup, and leaves an optimized file alone", async () => {
        const dir = folder("inplace", { "a.png": "x".repeat(50), "opt.png": "y".repeat(50) });
        const result = await run(["a.png", "opt.png", "--in-place", "--backup"], { cwd: dir });

        expect(result.code).toBe(0);
        expect(readFileSync(join(dir, "a.png"), "utf8")).toBe("tiny");
        expect(statSync(join(dir, "a.png.orig")).size).toBe(50);
        expect(statSync(join(dir, "opt.png")).size).toBe(50);
        expect(existsSync(join(dir, "opt.png.orig"))).toBe(false);
        expect(result.stdout).toContain("already optimized");
    });

    it("retries a 503 with the same idempotency key", async () => {
        const dir = folder("flaky", { "flaky.png": "x".repeat(10) });
        const result = await run(["flaky.png"], { cwd: dir });
        const uploads = seen.filter((request) => request.url === "/v1/upload");

        expect(result.code).toBe(0);
        expect(uploads).toHaveLength(2);
        expect(uploads[0]?.headers["idempotency-key"]).toBe(uploads[1]?.headers["idempotency-key"]);
    });

    it("polls a job that outlives the synchronous wait", async () => {
        const dir = folder("long", { "long.png": "x".repeat(9) });
        const result = await run(["long.png"], { cwd: dir });

        expect(result.code).toBe(0);
        expect(seen.filter((request) => request.url === "/v1/jobs/job_long")).toHaveLength(2);
        expect(existsSync(join(dir, "long.min.png"))).toBe(true);
    });

    it("reports a failed file, keeps going and exits 1", async () => {
        const dir = folder("bad", { "bad.png": "x", "good.png": "xxxxxxxx" });
        const result = await run(["bad.png", "good.png"], { cwd: dir });

        expect(result.code).toBe(1);
        expect(result.stderr).toContain("bad.png   Validation failed");
        expect(result.stderr).toContain("image.resize.width: Too big");
        expect(result.stderr).toContain("validation_failed · request req_422");
        expect(result.stdout).toContain("good.png");
        expect(result.stderr).toContain("1 failed");
    });

    it("fetches a URL, and prints only the link with --no-download", async () => {
        const dir = folder("url", {});
        const saved = await run(["https://example.com/img/hero.png?sig=1"], { cwd: dir });

        expect(saved.code).toBe(0);
        expect(JSON.parse(seen.find((request) => request.url === "/v1/fetch")?.body.toString() ?? "{}")).toEqual({ url: "https://example.com/img/hero.png?sig=1" });
        expect(readFileSync(join(dir, "hero.png"), "utf8")).toBe("tiny");

        const linked = await run(["https://example.com/other.png", "--no-download"], { cwd: dir });

        expect(linked.stdout).toContain(`${base}/d/job_url`);
        expect(existsSync(join(dir, "other.png"))).toBe(false);
    });

    it("works in a pipe", async () => {
        const result = await run(["--filename", "piped.png"], { input: "x".repeat(40) });

        expect(result.code).toBe(0);
        expect(result.stdout).toBe("tiny");
        expect(result.stderr).toContain("stdin");
    });

    it("queues with --async and sends nothing on --dry-run", async () => {
        const dir = folder("async", { "a.png": "xxxx" });
        const queued = await run(["a.png", "--async"], { cwd: dir });

        expect(queued.stdout).toContain("queued  job_async");

        seen = [];

        const dry = await run(["a.png", "--dry-run"], { cwd: dir, env: { COMPRESSOR_API_KEY: "" } });

        expect(dry.code).toBe(0);
        expect(dry.stdout).toContain("a.min.png");
        expect(seen).toHaveLength(0);
    });

    it("uses defaults and presets from .cmpsrrc.json, overridden by flags", async () => {
        const dir = folder("project", {
            "a.png": "xxxxxxxx",
            ".cmpsrrc.json": JSON.stringify({ defaults: { level: "ultra" }, presets: { web: { format: ["webp"], width: 800 } } })
        });

        await run(["a.png", "--preset", "web", "--width", "400"], { cwd: dir });

        expect(seen.find((request) => request.url === "/v1/upload")?.body.toString()).toContain(
            '{"image":{"compression":"ultra","output":{"format":"webp"},"resize":{"width":400}}}'
        );

        const missing = await run(["a.png", "--preset", "nope"], { cwd: dir });

        expect(missing.code).toBe(2);
        expect(missing.stderr).toContain('There is no preset "nope"');
    });

    it("stops the batch and exits 3 when the key is rejected", async () => {
        const dir = folder("auth", { "a.png": "x", "b.png": "x", "c.png": "x" });
        const result = await run(["a.png", "b.png", "c.png", "-c", "1"], { cwd: dir, env: { COMPRESSOR_API_KEY: "wrong" } });

        expect(result.code).toBe(3);
        expect(seen.filter((request) => request.url === "/v1/upload")).toHaveLength(1);
        expect(result.stderr).toContain("2 not started");
        expect(result.stderr).toContain("cmpsr login");
    });
});

describe("login and account", () => {
    const env = { COMPRESSOR_API_KEY: "" };

    it("logs in through the browser flow, stores the key and logs out again", async () => {
        const login = await run(["login", "--no-browser", "--no-copy"], { env });

        expect(login.code).toBe(0);
        expect(login.stderr).toContain("BCDF-GHJK");
        expect(login.stderr).toContain(`${base}/cli`);
        expect(login.stderr).toContain("Logged in as dev@example.com");

        const credentials = join(work, "config", "credentials.json");

        expect(JSON.parse(readFileSync(credentials, "utf8"))).toEqual({ default: KEY });

        if (process.platform !== "win32") {
            expect(statSync(credentials).mode & 0o777).toBe(0o600);
        }

        const account = await run(["account"], { env });

        expect(account.stdout).toContain("dev@example.com");
        expect(account.stdout).toContain("250 B of 1.00 kB");

        const logout = await run(["logout"], { env });

        expect(logout.stderr).toContain('deleted the API key "cmpsr (test)"');
        expect(revoked).toEqual([`Bearer ${KEY}`]);
        expect(existsSync(credentials)).toBe(false);

        const after = await run(["account"], { env });

        expect(after.code).toBe(3);
        expect(after.stderr).toContain("You are not logged in.");
    });

    it("stores a key given on standard input, per profile, without revoking it on logout", async () => {
        const login = await run(["login", "--with-key", "--profile", "work"], { env, input: `${KEY}\n` });

        expect(login.code).toBe(0);
        expect((await run(["account", "--profile", "work", "--json"], { env })).stdout).toContain('"profile": "work"');
        expect((await run(["account"], { env })).code).toBe(3);

        await run(["logout", "--profile", "work"], { env });

        expect(revoked).toEqual([]);
    });

    it("rejects a bad key at login", async () => {
        const login = await run(["login", "--api-key", "wrong"], { env });

        expect(login.code).toBe(3);
        expect(existsSync(join(work, "config", "credentials.json"))).toBe(false);
    });
});

describe("other commands", () => {
    it("prints help, the version and suggestions", async () => {
        expect((await run(["--help"])).stdout).toContain("cmpsr <command> [options]");
        expect((await run(["compress", "--help"])).stdout).toContain("--in-place");
        expect((await run(["--version"])).stdout).toMatch(/^cmpsr \d+\.\d+\.\d+\n$/);

        const typo = await run(["logn"]);

        expect(typo.code).toBe(2);
        expect(typo.stderr).toContain("Did you mean login?");
    });

    it("reads and writes settings", async () => {
        expect((await run(["config", "set", "concurrency", "8"])).code).toBe(0);
        expect((await run(["config", "get", "concurrency"])).stdout).toBe("8\n");
        expect((await run(["config", "set", "level", "max"])).code).toBe(2);
        await run(["config", "unset", "concurrency"]);
        expect((await run(["config", "get", "concurrency"])).code).toBe(1);
    });

    it("looks up a job and explains a missing one", async () => {
        const found = await run(["jobs", "get", "job_long", "--json"]);

        expect(JSON.parse(found.stdout)).toMatchObject({ id: "job_long", status: "processing" });

        const missing = await run(["jobs", "get", "nope"]);

        expect(missing.code).toBe(1);
        expect(missing.stderr).toContain("Job not found.");
    });

    it("checks the API and prints completion scripts", async () => {
        expect((await run(["status"])).stdout).toContain("The API is up");
        expect((await run(["completion", "bash"])).stdout).toContain("complete -o filenames -F _cmpsr cmpsr");
        expect((await run(["completion", "zsh"])).stdout).toContain("#compdef cmpsr");
        expect((await run(["completion", "fish"])).stdout).toContain("complete -c cmpsr");
    });
});

// The MCP server, driven by the official client, so that what an assistant
// sees is checked against the real protocol and not our reading of it.
describe("mcp", () => {
    type Called = { isError?: boolean; content: Array<{ type: string; text: string }>; structuredContent?: Record<string, any> }; // eslint-disable-line @typescript-eslint/no-explicit-any

    async function connect(env: Record<string, string> = {}): Promise<Client> {
        const client = new Client({ name: "cmpsr-tests", version: "1.0.0" });

        await client.connect(
            new StdioClientTransport({
                command: CLI,
                args: ["mcp"],
                cwd: work,
                stderr: "pipe",
                env: {
                    PATH: process.env.PATH ?? "",
                    HOME: work,
                    CMPSR_CONFIG_DIR: join(work, "config-mcp"),
                    CMPSR_NO_KEYCHAIN: "1",
                    COMPRESSOR_API_URL: base,
                    COMPRESSOR_APP_URL: base,
                    COMPRESSOR_API_KEY: KEY,
                    ...env
                }
            })
        );

        return client;
    }

    const call = (client: Client, name: string, args: Record<string, unknown>, onprogress?: (progress: { progress: number; total?: number }) => void): Promise<Called> =>
        client.callTool({ name, arguments: args }, undefined, onprogress ? { onprogress } : undefined) as Promise<Called>;

    it("introduces itself and lists its tools", async () => {
        const client = await connect();

        try {
            expect(client.getServerVersion()).toMatchObject({ name: "compressor", title: "Compressor" });
            expect(client.getInstructions()).toContain("cmpsr login");

            const { tools } = await client.listTools();

            expect(tools.map((tool) => tool.name)).toEqual(["compress", "get_job", "get_account"]);
            expect(tools[0]?.inputSchema.required).toEqual(["inputs"]);
            expect(tools[2]?.annotations?.readOnlyHint).toBe(true);

            for (const tool of tools) {
                expect(tool.description?.length).toBeGreaterThan(40);
            }
        } finally {
            await client.close();
        }
    });

    it("compresses a file and says where the result is", async () => {
        const dir = folder("mcp-one", { "photo.png": "x".repeat(100) });
        const client = await connect();

        try {
            const result = await call(client, "compress", { inputs: [join(dir, "photo.png")] });

            expect(result.isError).toBeFalsy();
            expect(result.structuredContent?.results[0]).toMatchObject({ status: "completed", path: join(dir, "photo.min.png"), input_size: 100, output_size: 4, saved_percent: 96 });
            expect(result.structuredContent?.summary).toMatchObject({ total: 1, completed: 1, failed: 0, saved_bytes: 96 });
            expect(JSON.parse(result.content[0]?.text ?? "")).toEqual(result.structuredContent);
            expect(readFileSync(join(dir, "photo.min.png"), "utf8")).toBe("tiny");
            expect(readFileSync(join(dir, "photo.png"), "utf8")).toHaveLength(100);
        } finally {
            await client.close();
        }
    });

    it("converts a folder into another one and reports progress", async () => {
        const dir = folder("mcp-many", { "a.png": "a".repeat(50), "sub/b.png": "b".repeat(60), "notes.txt": "skip me" });
        const steps: number[] = [];
        const client = await connect();

        try {
            // The notices are read off the wire: the client library hands a notice to its listener
            // in a later tick, and drops it when the answer came in the same chunk of output.
            const transport = client.transport!;
            const deliver = transport.onmessage!;

            transport.onmessage = (message, extra) => {
                if ("method" in message && message.method === "notifications/progress") {
                    steps.push((message.params as { progress: number }).progress);
                }

                deliver(message, extra);
            };

            const result = await call(client, "compress", { inputs: [dir], recursive: true, format: ["webp"], out_dir: join(dir, "out"), width: 800 }, () => undefined);

            expect(result.structuredContent?.summary).toMatchObject({ total: 2, completed: 2 });
            expect(existsSync(join(dir, "out", "a.webp"))).toBe(true);
            expect(existsSync(join(dir, "out", "sub", "b.webp"))).toBe(true);
            expect(steps).toEqual([1, 2]);
            expect(result.structuredContent?.notes?.join(" ")).toContain("1 file in the folders was left out");

            const upload = seen.find((request) => request.url === "/v1/upload");

            expect(upload?.body.toString("latin1")).toContain('"format":"webp"');
            expect(upload?.body.toString("latin1")).toContain('"width":800');
        } finally {
            await client.close();
        }
    });

    it("reports a failed file without failing the batch, and fails when nothing worked", async () => {
        const dir = folder("mcp-bad", { "bad.png": "x".repeat(10), "good.png": "x".repeat(10) });
        const client = await connect();

        try {
            const mixed = await call(client, "compress", { inputs: [dir] });

            expect(mixed.isError).toBeFalsy();
            expect(mixed.structuredContent?.summary).toMatchObject({ completed: 1, failed: 1 });
            expect(mixed.structuredContent?.results.find((entry: { status: string }) => entry.status === "failed").error).toMatchObject({ code: "validation_failed", request_id: "req_422", details: ["image.resize.width: Too big"] });

            const none = await call(client, "compress", { inputs: [join(dir, "bad.png")] });

            expect(none.isError).toBe(true);
        } finally {
            await client.close();
        }
    });

    it("explains wrong arguments in its own words", async () => {
        const dir = folder("mcp-args", { "photo.png": "x" });
        const client = await connect();

        try {
            const unknown = await call(client, "compress", { inputs: [join(dir, "photo.png")], quality: 5 });

            expect(unknown.isError).toBe(true);
            expect(unknown.content[0]?.text).toContain("Unknown argument: quality");

            const clash = await call(client, "compress", { inputs: [join(dir, "photo.png")], in_place: true, out_dir: join(dir, "out") });

            expect(clash.isError).toBe(true);
            expect(clash.content[0]?.text).toContain("in_place");
            expect(clash.content[0]?.text).not.toContain("--");

            const missing = await call(client, "compress", { inputs: [join(dir, "nope.png")] });

            expect(missing.isError).toBe(true);
            expect(missing.content[0]?.text).toContain("nope.png");
            expect(seen.filter((request) => request.url === "/v1/upload")).toHaveLength(0);
        } finally {
            await client.close();
        }
    });

    it("queues a job, then waits for it and saves the result", async () => {
        const dir = folder("mcp-async", { "clip.png": "x".repeat(30) });
        const client = await connect();

        try {
            const queued = await call(client, "compress", { inputs: [join(dir, "clip.png")], async: true });

            expect(queued.structuredContent?.results[0]).toMatchObject({ status: "enqueued", job_id: "job_async", path: null });
            expect(queued.structuredContent?.notes?.join(" ")).toContain("get_job");

            const pending = await call(client, "get_job", { job_id: "job_long" });

            expect(pending.structuredContent).toMatchObject({ status: "processing", path: null });

            const done = await call(client, "get_job", { job_id: "job_long", wait: true, output: `${dir}/` });

            expect(done.structuredContent).toMatchObject({ status: "completed", path: join(dir, "long.png"), saved_bytes: 5 });
            expect(readFileSync(join(dir, "long.png"), "utf8")).toBe("tiny");

            const absent = await call(client, "get_job", { job_id: "nope" });

            expect(absent.isError).toBe(true);
            expect(absent.content[0]?.text).toContain("Job not found");
        } finally {
            await client.close();
        }
    });

    it("shows the account and quota", async () => {
        const client = await connect();

        try {
            const result = await call(client, "get_account", {});

            expect(result.structuredContent).toMatchObject({ logged_in: true, account_id: "acc1", quota: { limit: 1000, remaining: 750, readable: "250 B of 1.00 kB used, 750 B left" }, billing: "monthly quota" });
        } finally {
            await client.close();
        }
    });

    it("says how to log in when there is no key", async () => {
        const client = await connect({ COMPRESSOR_API_KEY: "" });

        try {
            for (const [name, args] of [["get_account", {}], ["compress", { inputs: ["https://example.com/a.png"] }]] as const) {
                const result = await call(client, name, args);

                expect(result.isError).toBe(true);
                expect(result.content[0]?.text).toContain("cmpsr login");
            }

            // A dry run needs no account.
            const dry = await call(client, "compress", { inputs: ["https://example.com/a.png"], dry_run: true });

            expect(dry.isError).toBeFalsy();
            expect(dry.structuredContent?.results[0]).toMatchObject({ status: "planned" });
        } finally {
            await client.close();
        }
    });

    it("answers a ping, refuses what it does not offer and survives garbage", async () => {
        const client = await connect();

        try {
            await expect(client.ping()).resolves.toEqual({});
            await expect(client.listResources()).rejects.toThrow(/Method not found/);
            await expect(client.callTool({ name: "nope", arguments: {} })).rejects.toThrow(/Unknown tool/);
            await expect(client.ping()).resolves.toEqual({});
        } finally {
            await client.close();
        }
    });

    it("explains itself when started by hand, and prints setup instructions", async () => {
        const setup = await run(["mcp", "setup", "cursor"]);

        expect(setup.code).toBe(0);
        expect(setup.stdout).toContain('"command": "npx"');
        expect(setup.stdout).toContain(".cursor/mcp.json");

        const tools = await run(["mcp", "tools", "--json"]);

        expect(JSON.parse(tools.stdout)).toHaveLength(3);

        expect((await run(["mcp", "setup", "curser"])).stderr).toContain("cursor");
    });
});
