// Where the API key is kept: the system keychain when there is one (macOS
// Keychain, or the Secret Service on Linux through `secret-tool`), otherwise
// a file only the user can read.
//
// The key is never passed on a command line, where other processes could see
// it: both tools take it on standard input.

import { spawnSync } from "node:child_process";
import { existsSync, rmSync } from "node:fs";
import { credentialsPath, readJson, writeJson } from "./config";

const SERVICE = "cmpsr";

export type Storage = "keychain" | "file";

function run(command: string, args: string[], input?: string): { ok: boolean; stdout: string } {
    const result = spawnSync(command, args, {
        input,
        encoding: "utf8",
        timeout: 15000,
        stdio: ["pipe", "pipe", "ignore"]
    });

    return { ok: result.status === 0 && !result.error, stdout: result.stdout ?? "" };
}

function keychainKind(env: NodeJS.ProcessEnv = process.env): "macos" | "secret-tool" | null {
    if (env.CMPSR_NO_KEYCHAIN) {
        return null;
    }

    if (process.platform === "darwin") {
        return existsSync("/usr/bin/security") ? "macos" : null;
    }

    if (process.platform === "linux" && (env.DBUS_SESSION_BUS_ADDRESS || env.XDG_RUNTIME_DIR)) {
        return run("secret-tool", ["--version"]).ok ? "secret-tool" : null;
    }

    return null;
}

// `security -i` reads commands from standard input; a quoted argument keeps
// its spaces. API keys are alphanumeric, but quotes and backslashes are
// escaped anyway.
const quote = (value: string): string => `"${value.replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`;

export function storeKey(profile: string, key: string): Storage {
    const kind = keychainKind();

    if (kind === "macos") {
        const command = `add-generic-password -U -s ${quote(SERVICE)} -a ${quote(profile)} -l ${quote(
            `cmpsr (${profile})`
        )} -w ${quote(key)}\n`;

        if (run("/usr/bin/security", ["-i"], command).ok && readKey(profile, "keychain") === key) {
            removeFromFile(profile);
            return "keychain";
        }
    }

    if (kind === "secret-tool") {
        const stored = run(
            "secret-tool",
            ["store", `--label=cmpsr (${profile})`, "service", SERVICE, "account", profile],
            key
        );

        if (stored.ok && readKey(profile, "keychain") === key) {
            removeFromFile(profile);
            return "keychain";
        }
    }

    const file = readJson<Record<string, string>>(credentialsPath()) ?? {};

    file[profile] = key;
    writeJson(credentialsPath(), file, 0o600);

    return "file";
}

export function readKey(profile: string, storage: Storage | undefined): string | null {
    if (storage !== "file") {
        const kind = keychainKind();

        if (kind === "macos") {
            const found = run("/usr/bin/security", ["find-generic-password", "-s", SERVICE, "-a", profile, "-w"]);

            if (found.ok && found.stdout.trim()) {
                return found.stdout.trim();
            }
        }

        if (kind === "secret-tool") {
            const found = run("secret-tool", ["lookup", "service", SERVICE, "account", profile]);

            if (found.ok && found.stdout.trim()) {
                return found.stdout.trim();
            }
        }
    }

    if (storage !== "keychain") {
        return readJson<Record<string, string>>(credentialsPath())?.[profile] ?? null;
    }

    return null;
}

export function deleteKey(profile: string, storage: Storage | undefined): void {
    if (storage !== "file") {
        const kind = keychainKind();

        if (kind === "macos") {
            run("/usr/bin/security", ["delete-generic-password", "-s", SERVICE, "-a", profile]);
        }

        if (kind === "secret-tool") {
            run("secret-tool", ["clear", "service", SERVICE, "account", profile]);
        }
    }

    removeFromFile(profile);
}

function removeFromFile(profile: string): void {
    const file = readJson<Record<string, string>>(credentialsPath());

    if (!file || !(profile in file)) {
        return;
    }

    delete file[profile];

    if (Object.keys(file).length === 0) {
        rmSync(credentialsPath(), { force: true });
    } else {
        writeJson(credentialsPath(), file, 0o600);
    }
}

export function storageLabel(storage: Storage): string {
    if (storage === "file") {
        return credentialsPath();
    }

    return process.platform === "darwin" ? "the macOS Keychain" : "the system keyring";
}
