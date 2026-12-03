// cmpsr login, logout and account.

import { spawn, spawnSync } from "node:child_process";
import { UsageError } from "../args";
import type { Flags } from "../args";
import { ApiError, Client, pollDeviceLogin, revokeKey, sleep, startDeviceLogin } from "../api";
import type { Account } from "../api";
import { saveConfig } from "../config";
import type { Profile } from "../config";
import type { Context } from "../context";
import { deleteKey, storageLabel, storeKey } from "../credentials";
import { bar, bytes, c, fields, note, out, spinner, sym, term, waitForEnter, warn } from "../ui";

/** Opens a URL in the default browser. Returns false when that is not possible. */
export function openBrowser(url: string): boolean {
    if (!/^https?:\/\//i.test(url)) {
        return false;
    }

    const [command, args]: [string, string[]] =
        process.platform === "darwin"
            ? ["open", [url]]
            : process.platform === "win32"
              ? ["cmd", ["/c", "start", "", url.replace(/&/g, "^&")]]
              : ["xdg-open", [url]];

    try {
        const child = spawn(command, args, { stdio: "ignore", detached: true });

        child.on("error", () => undefined);
        child.unref();

        return true;
    } catch {
        return false;
    }
}

/** Puts text on the clipboard. Returns false when no clipboard tool is there. */
export function copyToClipboard(text: string): boolean {
    const tools: Array<[string, string[]]> =
        process.platform === "darwin"
            ? [["pbcopy", []]]
            : process.platform === "win32"
              ? [["clip", []]]
              : [["wl-copy", []], ["xclip", ["-selection", "clipboard"]], ["xsel", ["--clipboard", "--input"]]];

    for (const [command, args] of tools) {
        const result = spawnSync(command, args, { input: text, stdio: ["pipe", "ignore", "ignore"], timeout: 3000 });

        if (!result.error && result.status === 0) {
            return true;
        }
    }

    return false;
}

function saveProfile(ctx: Context, profile: Profile): void {
    ctx.config.profiles = { ...ctx.config.profiles, [ctx.profileName]: profile };
    saveConfig(ctx.config);
}

/** Custom addresses are remembered with the profile, so later commands use them too. */
function customUrls(ctx: Context): Pick<Profile, "apiUrl" | "appUrl"> {
    return {
        ...(ctx.apiUrl !== "https://api.compressor.app" ? { apiUrl: ctx.apiUrl } : {}),
        ...(ctx.appUrl !== "https://app.compressor.app" ? { appUrl: ctx.appUrl } : {})
    };
}

async function readStdinLine(): Promise<string> {
    let text = "";

    for await (const chunk of process.stdin) {
        text += String(chunk);
    }

    return text.trim();
}

export async function login(_positionals: string[], flags: Flags, ctx: Context): Promise<number> {
    // With a key in hand: check it and store it.
    if (flags["with-key"] === true || typeof flags["api-key"] === "string") {
        const key = flags["with-key"] === true ? await readStdinLine() : (flags["api-key"] as string);

        if (!key) {
            throw new UsageError("No API key on standard input", "Usage: echo $KEY | cmpsr login --with-key");
        }

        const wait = spinner("Checking the API key");

        let account: Account;

        try {
            account = await new Client({ apiKey: key, apiUrl: ctx.apiUrl, signal: ctx.signal }).account();
        } catch (err) {
            wait.stop();
            throw err;
        }

        const storage = storeKey(ctx.profileName, key);

        saveProfile(ctx, {
            storage,
            keyName: account.key.name,
            keyPrefix: account.key.prefix,
            accountId: account.account.id,
            managed: false,
            loggedInAt: new Date().toISOString(),
            ...customUrls(ctx)
        });

        wait.succeed(`Logged in with the key ${c.bold(account.key.name)} ${c.dim(`(${account.key.prefix}…)`)}`);
        note(c.dim(`  Saved to ${storageLabel(storage)}.`));

        return 0;
    }

    if (ctx.profile.storage && ctx.key()?.source === "profile" && flags.force !== true) {
        note(`${sym.info} Already logged in${ctx.profile.email ? ` as ${c.bold(ctx.profile.email)}` : ""}. Use ${c.bold("cmpsr login --force")} to connect again.`);

        return 0;
    }

    const start = spinner("Contacting Compressor");

    let request;

    try {
        request = await startDeviceLogin(ctx.appUrl);
    } catch (err) {
        start.stop();
        throw err;
    }

    start.stop();

    const interactive = Boolean(process.stdin.isTTY && process.stderr.isTTY) && !term.json;
    const copied = flags.copy !== false && copyToClipboard(request.user_code);
    const url = request.verification_uri;

    note("");
    note(`  Your one-time code: ${c.bold(c.orange(request.user_code))}${copied ? c.dim("  (copied to your clipboard)") : ""}`);
    note("");

    let opened = false;

    if (flags.browser !== false && interactive) {
        process.stderr.write(`  Press ${c.bold("Enter")} to open ${c.underline(url)} in your browser `);
        await waitForEnter();
        opened = openBrowser(url);
    }

    if (!opened) {
        note(`  Open ${c.underline(url)} and enter the code.`);
    }

    note("");

    const wait = spinner("Waiting for you to confirm in the browser");
    const deadline = Date.now() + request.expires_in * 1000;
    const interval = Math.max(1, request.interval || 2) * 1000;

    let token = null;

    try {
        while (!token) {
            await sleep(interval, ctx.signal);

            if (Date.now() > deadline) {
                throw new UsageError("The code expired before it was confirmed.", "Run `cmpsr login` again.");
            }

            try {
                token = await pollDeviceLogin(ctx.appUrl, request.device_code);
            } catch (err) {
                if (err instanceof ApiError && err.code === "access_denied") {
                    throw new UsageError("The request was cancelled in the browser.");
                }

                if (err instanceof ApiError && err.code === "expired_token") {
                    throw new UsageError("The code expired before it was confirmed.", "Run `cmpsr login` again.");
                }

                // A dropped connection while waiting is not the end.
                if (err instanceof ApiError) {
                    throw err;
                }
            }
        }
    } catch (err) {
        wait.stop();
        throw err;
    }

    // A key from an earlier login on this profile is no longer needed.
    const previous = ctx.profile.managed ? ctx.key() : null;

    const storage = storeKey(ctx.profileName, token.api_key);

    saveProfile(ctx, {
        storage,
        keyName: token.key.name,
        keyPrefix: token.key.prefix,
        email: token.user.email,
        accountId: token.account.id,
        managed: true,
        loggedInAt: new Date().toISOString(),
        ...customUrls(ctx)
    });

    if (previous?.source === "profile" && previous.value !== token.api_key) {
        await revokeKey(ctx.appUrl, previous.value).catch(() => undefined);
    }

    wait.succeed(`Logged in as ${c.bold(token.user.email)}`);
    note(c.dim(`  API key "${token.key.name}" saved to ${storageLabel(storage)}.`));
    note(c.dim("  Try it: cmpsr photo.jpg"));

    return 0;
}

export async function logout(_positionals: string[], flags: Flags, ctx: Context): Promise<number> {
    const { profile, profileName } = ctx;

    if (!profile.storage) {
        note(`${sym.info} Not logged in${profileName === "default" ? "" : ` to the profile "${profileName}"`}.`);

        if (process.env.COMPRESSOR_API_KEY) {
            note(c.dim("  COMPRESSOR_API_KEY is set in your environment and is still used."));
        }

        return 0;
    }

    // A key made by `cmpsr login` belongs to this computer: delete it for good.
    let revoked = false;

    if (profile.managed && flags["keep-key"] !== true) {
        const stored = ctx.key();

        if (stored?.source === "profile") {
            try {
                await revokeKey(ctx.appUrl, stored.value);
                revoked = true;
            } catch (err) {
                if (!(err instanceof ApiError && err.status === 401)) {
                    warn(`The API key could not be deleted from your account. Delete "${profile.keyName}" at ${ctx.appUrl}/api/keys`);
                }
            }
        }
    }

    deleteKey(profileName, profile.storage);

    const profiles = { ...ctx.config.profiles };

    delete profiles[profileName];
    ctx.config.profiles = profiles;
    saveConfig(ctx.config);

    note(`${sym.ok} Logged out${revoked ? ` and deleted the API key "${profile.keyName}"` : ""}.`);

    return 0;
}

export async function account(_positionals: string[], _flags: Flags, ctx: Context): Promise<number> {
    const key = ctx.key();
    const wait = spinner("Loading your account");

    let data: Account;

    try {
        data = await ctx.client().account();
    } finally {
        wait.stop();
    }

    if (term.json) {
        process.stdout.write(
            `${JSON.stringify({ profile: ctx.profileName, email: ctx.profile.email ?? null, key_source: key?.source, api_url: ctx.apiUrl, ...data, id: undefined }, null, 2)}\n`
        );

        return 0;
    }

    const source =
        key?.source === "env"
            ? "COMPRESSOR_API_KEY"
            : key?.source === "flag"
              ? "--api-key"
              : `${ctx.profile.storage ? storageLabel(ctx.profile.storage) : "profile"}${ctx.profileName === "default" ? "" : `, profile "${ctx.profileName}"`}`;

    const rows: Array<[string, string]> = [];

    if (ctx.profile.email && key?.source === "profile") {
        rows.push(["Logged in as", c.bold(ctx.profile.email)]);
    }

    rows.push(["Account", data.account.id]);
    rows.push(["API key", `${data.key.name} ${c.dim(`(${data.key.prefix}…) from ${source}`)}`]);

    if (data.account.max_file_size) {
        rows.push(["Largest file", bytes(data.account.max_file_size)]);
    }

    if (data.quota) {
        const used = data.quota.limit > 0 ? data.quota.used / data.quota.limit : 0;

        rows.push(["Quota", `${bar(used, 20)}  ${bytes(data.quota.used)} of ${bytes(data.quota.limit)} ${c.dim(`(${(used * 100).toFixed(1)}%)`)}`]);
        rows.push(["Remaining", bytes(data.quota.remaining)]);

        if (data.quota.resets_at) {
            const date = new Date(data.quota.resets_at * 1000);
            const days = Math.max(0, Math.ceil((date.getTime() - Date.now()) / 86_400_000));

            rows.push(["Resets", `${date.toISOString().slice(0, 10)} ${c.dim(`(in ${days} ${days === 1 ? "day" : "days"})`)}`]);
        }
    } else {
        rows.push(["Quota", c.dim("billed by usage")]);
    }

    if (ctx.apiUrl !== "https://api.compressor.app") {
        rows.push(["API", ctx.apiUrl]);
    }

    for (const line of fields(rows)) {
        out(line);
    }

    return 0;
}
