// What every command needs: the settings, the profile, and an API client
// built from whichever key applies.

import { UsageError } from "./args";
import type { Flags } from "./args";
import { Client } from "./api";
import { DEFAULT_API_URL, DEFAULT_APP_URL, activeProfile, loadConfig } from "./config";
import type { Config, Profile } from "./config";
import { readKey } from "./credentials";

/** No API key could be found. Exit code 3. */
export class AuthError extends Error {
    constructor(message: string) {
        super(message);
        this.name = "AuthError";
    }
}

export interface Context {
    config: Config;
    profileName: string;
    profile: Profile;
    apiUrl: string;
    appUrl: string;
    /** Stops requests when the user presses Ctrl+C. */
    signal: AbortSignal;
    setting<T extends string | number | boolean>(key: string): T | undefined;
    /** The key and where it came from, or `null`. */
    key(): { value: string; source: "flag" | "env" | "profile" } | null;
    client(options?: { retries?: number; timeout?: number }): Client;
}

const trimUrl = (url: string): string => url.replace(/\/+$/, "");

export function createContext(flags: Flags, signal: AbortSignal, env: NodeJS.ProcessEnv = process.env): Context {
    const config = loadConfig();
    const profileName = activeProfile(config, flags.profile as string | undefined, env);
    const profile = config.profiles?.[profileName] ?? {};

    if (flags.profile && !/^[\w.-]{1,40}$/.test(profileName)) {
        throw new UsageError("A profile name may contain letters, digits, dots, dashes and underscores.");
    }

    const setting = <T extends string | number | boolean>(key: string): T | undefined =>
        config.settings?.[key] as T | undefined;

    const apiUrl = trimUrl(
        (flags["api-url"] as string) || env.COMPRESSOR_API_URL || profile.apiUrl || setting<string>("api-url") || DEFAULT_API_URL
    );

    const appUrl = trimUrl(
        (flags["app-url"] as string) || env.COMPRESSOR_APP_URL || profile.appUrl || setting<string>("app-url") || DEFAULT_APP_URL
    );

    let cached: ReturnType<Context["key"]> | undefined;

    const key: Context["key"] = () => {
        if (cached !== undefined) {
            return cached;
        }

        if (typeof flags["api-key"] === "string" && flags["api-key"]) {
            cached = { value: flags["api-key"], source: "flag" };
        } else if (env.COMPRESSOR_API_KEY) {
            cached = { value: env.COMPRESSOR_API_KEY, source: "env" };
        } else {
            const stored = profile.storage ? readKey(profileName, profile.storage) : null;

            cached = stored ? { value: stored, source: "profile" } : null;
        }

        return cached;
    };

    return {
        config,
        profileName,
        profile,
        apiUrl,
        appUrl,
        signal,
        setting,
        key,
        client(options = {}) {
            const found = key();

            if (!found) {
                throw new AuthError(
                    profileName === "default"
                        ? "You are not logged in."
                        : `You are not logged in to the profile "${profileName}".`
                );
            }

            return new Client({ apiKey: found.value, apiUrl, signal, ...options });
        }
    };
}
