// The small commands: status, open, config, init, doctor, webhooks verify.

import { createHmac, timingSafeEqual } from "node:crypto";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { UsageError, suggestion } from "../args";
import type { Flags } from "../args";
import { NetworkError, request } from "../api";
import { DOCS_URL, SETTINGS, configPath, findProjectFile, parseSetting, saveConfig } from "../config";
import type { Context } from "../context";
import { storageLabel } from "../credentials";
import { explain } from "../errors";
import { c, duration, fields, note, out, spinner, sym, term } from "../ui";
import { VERSION } from "../version";
import { openBrowser } from "./auth";

async function ping(url: string, signal: AbortSignal): Promise<{ ok: boolean; ms: number; detail: string }> {
    const started = Date.now();

    try {
        const response = await request(url, { timeout: 10_000, signal });
        const ms = Date.now() - started;

        return { ok: response.status < 500, ms, detail: response.status < 500 ? duration(ms) : `HTTP ${response.status}` };
    } catch (err) {
        return { ok: false, ms: Date.now() - started, detail: err instanceof NetworkError ? err.message : String(err) };
    }
}

export async function status(_positionals: string[], _flags: Flags, ctx: Context): Promise<number> {
    const wait = spinner("Checking Compressor");
    const api = await ping(`${ctx.apiUrl}/v1/status`, ctx.signal);

    wait.stop();

    if (term.json) {
        process.stdout.write(`${JSON.stringify({ api: { url: ctx.apiUrl, ok: api.ok, latency_ms: api.ms } }, null, 2)}\n`);
    } else if (api.ok) {
        out(`${sym.ok} The API is up ${c.dim(`(${ctx.apiUrl}, ${api.detail})`)}`);
    } else {
        out(`${sym.fail} The API cannot be reached ${c.dim(`(${ctx.apiUrl}: ${api.detail})`)}`);
    }

    return api.ok ? 0 : 1;
}

export async function open(positionals: string[], flags: Flags, ctx: Context): Promise<number> {
    const pages: Record<string, string> = {
        dashboard: ctx.appUrl,
        keys: `${ctx.appUrl}/api/keys`,
        webhooks: `${ctx.appUrl}/api/webhooks`,
        storage: `${ctx.appUrl}/api/storage`,
        billing: `${ctx.appUrl}/billing/plans`,
        docs: DOCS_URL,
        sdks: "https://compressor.app/docs/api/sdks"
    };

    const page = positionals[0] ?? "dashboard";
    const url = pages[page];

    if (!url) {
        throw new UsageError(`Unknown page "${page}"`, suggestion(page, Object.keys(pages)) ?? `Pages: ${Object.keys(pages).join(", ")}`);
    }

    if (flags.print === true || term.json || !openBrowser(url)) {
        out(url);
    } else {
        note(`${sym.ok} Opened ${c.underline(url)}`);
    }

    return 0;
}

export async function config(positionals: string[], _flags: Flags, ctx: Context): Promise<number> {
    const [action = "list", key, ...rest] = positionals;
    const settings = { ...ctx.config.settings };

    switch (action) {
        case "path":
            out(configPath());
            return 0;

        case "list": {
            if (term.json) {
                process.stdout.write(`${JSON.stringify(settings, null, 2)}\n`);
                return 0;
            }

            for (const line of fields(
                Object.entries(SETTINGS).map(([name, setting]) => [
                    name,
                    `${settings[name] === undefined ? c.dim("not set") : c.bold(String(settings[name]))}  ${c.dim(setting.desc)}`
                ])
            )) {
                out(line);
            }

            note(c.dim(`\n${configPath()}`));
            return 0;
        }

        case "get": {
            if (!key) {
                throw new UsageError("Usage: cmpsr config get <setting>");
            }

            if (!SETTINGS[key]) {
                throw new UsageError(`Unknown setting "${key}"`, suggestion(key, Object.keys(SETTINGS)));
            }

            if (settings[key] !== undefined) {
                out(String(settings[key]));
            }

            return settings[key] === undefined ? 1 : 0;
        }

        case "set": {
            if (!key || rest.length === 0) {
                throw new UsageError("Usage: cmpsr config set <setting> <value>", `Settings: ${Object.keys(SETTINGS).join(", ")}`);
            }

            if (!SETTINGS[key]) {
                throw new UsageError(`Unknown setting "${key}"`, suggestion(key, Object.keys(SETTINGS)));
            }

            settings[key] = parseSetting(key, rest.join(" "));
            ctx.config.settings = settings;
            saveConfig(ctx.config);
            note(`${sym.ok} ${key} = ${c.bold(String(settings[key]))}`);
            return 0;
        }

        case "unset": {
            if (!key) {
                throw new UsageError("Usage: cmpsr config unset <setting>");
            }

            delete settings[key];
            ctx.config.settings = settings;
            saveConfig(ctx.config);
            note(`${sym.ok} ${key} is back to its default`);
            return 0;
        }

        default:
            throw new UsageError(`Unknown action "${action}"`, "Usage: cmpsr config <list|get|set|unset|path>");
    }
}

const PROJECT_TEMPLATE = {
    defaults: {
        level: "high"
    },
    presets: {
        web: {
            format: ["webp", "mp4"],
            width: 1920
        },
        thumbnail: {
            format: ["webp"],
            resize: "400x400",
            mode: "cover"
        },
        archive: {
            level: "ultra",
            "in-place": true,
            backup: true
        }
    }
};

export async function init(_positionals: string[], flags: Flags): Promise<number> {
    const path = ".cmpsrrc.json";

    if (existsSync(path) && flags.force !== true) {
        throw new UsageError(`${path} already exists`, "Use --force to replace it.");
    }

    writeFileSync(path, `${JSON.stringify(PROJECT_TEMPLATE, null, 2)}\n`);
    note(`${sym.ok} Created ${c.bold(path)}`);
    note(c.dim("  defaults apply to every run in this folder; presets are used with --preset <name>:"));
    note(c.dim("  cmpsr images/ -r --preset web"));

    return 0;
}

export async function doctor(_positionals: string[], _flags: Flags, ctx: Context): Promise<number> {
    const checks: Array<{ ok: boolean | null; label: string; detail: string }> = [];
    const major = Number(process.versions.node.split(".")[0]);

    checks.push({ ok: major >= 20, label: "Node.js", detail: `${process.versions.node}${major >= 20 ? "" : " (20 or newer is needed)"}` });
    checks.push({ ok: true, label: "cmpsr", detail: `${VERSION} on ${process.platform}-${process.arch}` });

    const wait = spinner("Running checks");
    const api = await ping(`${ctx.apiUrl}/v1/status`, ctx.signal);

    checks.push({ ok: api.ok, label: "API", detail: `${ctx.apiUrl} ${api.ok ? `answered in ${api.detail}` : `- ${api.detail}`}` });

    const key = ctx.key();

    if (!key) {
        checks.push({ ok: false, label: "API key", detail: "none found. Run `cmpsr login`." });
    } else {
        const where =
            key.source === "env" ? "COMPRESSOR_API_KEY" : key.source === "flag" ? "--api-key" : storageLabel(ctx.profile.storage ?? "file");

        try {
            const data = await ctx.client({ retries: 0 }).account();

            checks.push({ ok: true, label: "API key", detail: `"${data.key.name}" from ${where} is valid` });

            if (data.quota) {
                const left = data.quota.limit > 0 ? data.quota.remaining / data.quota.limit : 0;

                checks.push({ ok: left > 0.05 ? true : left > 0 ? null : false, label: "Quota", detail: `${(left * 100).toFixed(1)}% left this period` });
            }
        } catch (err) {
            const explained = explain(err, ctx);

            checks.push({ ok: false, label: "API key", detail: `from ${where}: ${explained.message}` });
        }
    }

    const project = findProjectFile();

    checks.push({ ok: true, label: "Project file", detail: project ? project.path : "none (create one with `cmpsr init`)" });
    checks.push({ ok: true, label: "Settings", detail: configPath() });
    wait.stop();

    if (term.json) {
        process.stdout.write(`${JSON.stringify(checks, null, 2)}\n`);
    } else {
        const size = Math.max(...checks.map((check) => check.label.length));

        for (const check of checks) {
            out(`${check.ok === true ? sym.ok : check.ok === null ? sym.warn : sym.fail} ${check.label.padEnd(size)}  ${c.dim(check.detail)}`);
        }
    }

    return checks.some((check) => check.ok === false) ? 1 : 0;
}

/** Checks the signature of a webhook the way a receiver should. */
export async function webhooks(positionals: string[], flags: Flags): Promise<number> {
    if (positionals[0] !== "verify") {
        throw new UsageError("Usage: cmpsr webhooks verify --secret <whsec_…> --signature <header> [file]");
    }

    const secret = (flags.secret as string | undefined) ?? process.env.COMPRESSOR_WEBHOOK_SECRET;
    const signature = flags.signature as string | undefined;

    if (!secret || !signature) {
        throw new UsageError(
            "--secret and --signature are needed",
            "The signature is the value of the Compressor-Signature header. The secret can also come from COMPRESSOR_WEBHOOK_SECRET."
        );
    }

    const file = positionals[1];
    let body: Buffer;

    if (file && file !== "-") {
        body = readFileSync(file);
    } else {
        const chunks: Buffer[] = [];

        for await (const chunk of process.stdin) {
            chunks.push(chunk as Buffer);
        }

        body = Buffer.concat(chunks);
    }

    const parts = new Map<string, string[]>();

    for (const item of signature.split(",")) {
        const separator = item.indexOf("=");

        if (separator > 0) {
            const name = item.slice(0, separator).trim();

            parts.set(name, [...(parts.get(name) ?? []), item.slice(separator + 1).trim()]);
        }
    }

    const timestamp = Number(parts.get("t")?.[0]);
    const signatures = parts.get("v1") ?? [];

    if (!Number.isFinite(timestamp) || signatures.length === 0) {
        throw new UsageError("The signature is malformed", "Expected t=<unix seconds>,v1=<hex signature>");
    }

    const expected = createHmac("sha256", secret).update(`${timestamp}.`).update(body).digest();

    const matches = signatures.some((value) => {
        const given = Buffer.from(value, "hex");

        return given.length === expected.length && timingSafeEqual(given, expected);
    });

    const tolerance = (flags.tolerance as number | undefined) ?? 300;
    const age = Math.round(Date.now() / 1000 - timestamp);
    const fresh = tolerance === 0 || Math.abs(age) <= tolerance;

    if (term.json) {
        process.stdout.write(`${JSON.stringify({ valid: matches && fresh, signature_matches: matches, age_seconds: age }, null, 2)}\n`);
    } else if (!matches) {
        out(`${sym.fail} The signature does not match this payload and secret.`);
    } else if (!fresh) {
        out(`${sym.fail} The signature matches, but it is ${age} seconds old ${c.dim(`(tolerance ${tolerance}s; --tolerance 0 turns the check off)`)}`);
    } else {
        out(`${sym.ok} The signature is valid ${c.dim(`(signed ${age} seconds ago)`)}`);
    }

    return matches && fresh ? 0 : 1;
}
