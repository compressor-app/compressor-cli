// Where settings live.
//
//   ~/.config/cmpsr/config.json        settings and profiles (no secrets)
//   ~/.config/cmpsr/credentials.json   API keys, only when no system keychain
//                                      is available (mode 0600)
//   .cmpsrrc.json                      per-project defaults and presets, found
//                                      by walking up from the working directory

import { chmodSync, existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join, parse as parsePath, resolve } from "node:path";
import { UsageError } from "./args";

export const DEFAULT_API_URL = "https://api.compressor.app";
export const DEFAULT_APP_URL = "https://app.compressor.app";
export const DOCS_URL = "https://compressor.app/docs/api/getting-started";

export interface Profile {
    /** Where the key is kept. */
    storage?: "keychain" | "file";
    keyName?: string;
    keyPrefix?: string;
    email?: string;
    accountId?: string;
    /** The key was created by `cmpsr login` and is revoked by `cmpsr logout`. */
    managed?: boolean;
    apiUrl?: string;
    appUrl?: string;
    loggedInAt?: string;
}

export interface Config {
    profile?: string;
    settings?: Record<string, string | number | boolean>;
    profiles?: Record<string, Profile>;
}

export function configDir(env: NodeJS.ProcessEnv = process.env): string {
    if (env.CMPSR_CONFIG_DIR) {
        return resolve(env.CMPSR_CONFIG_DIR);
    }

    if (process.platform === "win32" && env.APPDATA) {
        return join(env.APPDATA, "cmpsr");
    }

    return join(env.XDG_CONFIG_HOME || join(homedir(), ".config"), "cmpsr");
}

export const configPath = (): string => join(configDir(), "config.json");
export const credentialsPath = (): string => join(configDir(), "credentials.json");

export function readJson<T>(path: string): T | null {
    let text: string;

    try {
        text = readFileSync(path, "utf8");
    } catch {
        return null;
    }

    try {
        return JSON.parse(text) as T;
    } catch (err) {
        throw new UsageError(`${path} is not valid JSON: ${(err as Error).message}`);
    }
}

/** Writes through a temporary file, so a crash never leaves half a file. */
export function writeJson(path: string, data: unknown, mode = 0o644): void {
    mkdirSync(dirname(path), { recursive: true, mode: 0o700 });

    const temporary = `${path}.${process.pid}.tmp`;

    writeFileSync(temporary, `${JSON.stringify(data, null, 2)}\n`, { mode });
    renameSync(temporary, path);

    if (process.platform !== "win32") {
        chmodSync(path, mode);
    }
}

export function loadConfig(): Config {
    return readJson<Config>(configPath()) ?? {};
}

export function saveConfig(config: Config): void {
    writeJson(configPath(), config);
}

export function activeProfile(config: Config, flag?: string, env: NodeJS.ProcessEnv = process.env): string {
    return flag || env.CMPSR_PROFILE || config.profile || "default";
}

// --- Settings ---------------------------------------------------------------

export interface Setting {
    type: "string" | "number" | "boolean";
    desc: string;
    choices?: readonly string[];
}

/** What `cmpsr config set` accepts. Each one is the default of the flag of the same name. */
export const SETTINGS: Record<string, Setting> = {
    concurrency: { type: "number", desc: "Files processed at the same time (default 4)" },
    suffix: { type: "string", desc: 'Added before the extension of a result (default ".min")' },
    level: { type: "string", desc: "Default compression level", choices: ["medium", "high", "ultra"] },
    "out-dir": { type: "string", desc: "Default directory for results" },
    color: { type: "boolean", desc: "Use colour in the output" },
    progress: { type: "boolean", desc: "Show spinners and progress bars" },
    "api-url": { type: "string", desc: "Address of the API" },
    "app-url": { type: "string", desc: "Address of the dashboard" }
};

export function parseSetting(key: string, raw: string): string | number | boolean {
    const setting = SETTINGS[key];

    if (!setting) {
        throw new UsageError(`Unknown setting "${key}"`, `Settings: ${Object.keys(SETTINGS).join(", ")}`);
    }

    if (setting.type === "number") {
        const value = Number(raw);

        if (!Number.isFinite(value)) {
            throw new UsageError(`${key} must be a number`);
        }

        return value;
    }

    if (setting.type === "boolean") {
        if (["true", "on", "yes", "1"].includes(raw)) {
            return true;
        }

        if (["false", "off", "no", "0"].includes(raw)) {
            return false;
        }

        throw new UsageError(`${key} must be true or false`);
    }

    if (setting.choices && !setting.choices.includes(raw)) {
        throw new UsageError(`${key} must be one of: ${setting.choices.join(", ")}`);
    }

    return raw;
}

// --- Project file -----------------------------------------------------------

export type FlagBundle = Record<string, string | number | boolean | string[]>;

export interface ProjectFile {
    path: string;
    /** Flags applied to every `cmpsr compress` in this project. */
    defaults?: FlagBundle;
    /** Named bundles of flags, used with `--preset <name>`. */
    presets?: Record<string, FlagBundle>;
}

export const PROJECT_FILES = [".cmpsrrc.json", ".cmpsrrc", "cmpsr.json"];

export function findProjectFile(from = process.cwd()): ProjectFile | null {
    let directory = resolve(from);
    const { root } = parsePath(directory);

    for (;;) {
        for (const name of PROJECT_FILES) {
            const path = join(directory, name);

            if (existsSync(path)) {
                const data = readJson<Omit<ProjectFile, "path">>(path);

                if (data && typeof data === "object") {
                    return { ...data, path };
                }
            }
        }

        if (directory === root) {
            return null;
        }

        directory = dirname(directory);
    }
}

/** Turns `{ format: "webp", "in-place": true }` into `--format webp --in-place`. */
export function bundleToArgv(bundle: FlagBundle, where: string): string[] {
    const argv: string[] = [];

    for (const [key, value] of Object.entries(bundle)) {
        const name = key.replace(/^--/, "").replace(/[A-Z]/g, (letter) => `-${letter.toLowerCase()}`);

        if (typeof value === "boolean") {
            argv.push(value ? `--${name}` : `--no-${name}`);
        } else if (Array.isArray(value)) {
            for (const item of value) {
                argv.push(`--${name}=${item}`);
            }
        } else if (typeof value === "string" || typeof value === "number") {
            argv.push(`--${name}=${value}`);
        } else {
            throw new UsageError(`${where}: "${key}" must be a string, a number, true/false or a list`);
        }
    }

    return argv;
}
