// A small argument parser: long and short flags, `--key=value`, `--no-key`,
// grouped short flags, repeatable flags and `--` to end the flags.

export type FlagType = "boolean" | "string" | "number" | "list";

export interface Flag {
    name: string;
    short?: string;
    type: FlagType;
    /** One line for the help text. */
    desc: string;
    /** Shown after the flag in the help text, such as `<dir>`. */
    value?: string;
    /** Heading the flag is listed under in the help text. */
    group?: string;
    /** Other spellings that are accepted but not listed. */
    aliases?: string[];
    /** The allowed values. */
    choices?: readonly string[];
    hidden?: boolean;
}

export type FlagValue = boolean | string | number | string[];
export type Flags = Record<string, FlagValue | undefined>;

export interface Parsed {
    flags: Flags;
    positionals: string[];
}

/** A mistake in how the command was called. Exit code 2. */
export class UsageError extends Error {
    hint?: string;

    constructor(message: string, hint?: string) {
        super(message);
        this.name = "UsageError";
        this.hint = hint;
    }
}

export function parse(argv: string[], spec: Flag[]): Parsed {
    const byName = new Map<string, Flag>();
    const byShort = new Map<string, Flag>();

    for (const flag of spec) {
        byName.set(flag.name, flag);

        for (const alias of flag.aliases ?? []) {
            byName.set(alias, flag);
        }

        if (flag.short) {
            byShort.set(flag.short, flag);
        }
    }

    const flags: Flags = {};
    const positionals: string[] = [];

    const assign = (flag: Flag, raw: string | boolean, shown: string): void => {
        if (flag.type === "boolean") {
            flags[flag.name] = raw === true || raw === "true" || raw === "1" || raw === "yes";

            if (typeof raw === "string" && !["true", "false", "1", "0", "yes", "no"].includes(raw)) {
                throw new UsageError(`${shown} does not take a value`);
            }

            return;
        }

        if (typeof raw !== "string") {
            throw new UsageError(`${shown} needs a value${flag.value ? `: ${shown} ${flag.value}` : ""}`);
        }

        if (flag.choices && flag.type !== "list" && !flag.choices.includes(raw)) {
            throw new UsageError(`${shown} must be one of: ${flag.choices.join(", ")}`, suggestion(raw, flag.choices));
        }

        if (flag.type === "number") {
            const value = Number(raw);

            if (raw.trim() === "" || !Number.isFinite(value)) {
                throw new UsageError(`${shown} must be a number, got "${raw}"`);
            }

            flags[flag.name] = value;
        } else if (flag.type === "list") {
            const list = (flags[flag.name] as string[] | undefined) ?? [];

            list.push(raw);
            flags[flag.name] = list;
        } else {
            flags[flag.name] = raw;
        }
    };

    for (let index = 0; index < argv.length; index++) {
        const arg = argv[index] as string;

        if (arg === "--") {
            positionals.push(...argv.slice(index + 1));
            break;
        }

        // A lone dash means standard input.
        if (arg === "-" || !arg.startsWith("-")) {
            positionals.push(arg);
            continue;
        }

        if (arg.startsWith("--")) {
            const equals = arg.indexOf("=");
            const name = equals === -1 ? arg.slice(2) : arg.slice(2, equals);
            const inline = equals === -1 ? undefined : arg.slice(equals + 1);

            let flag = byName.get(name);

            if (!flag && name.startsWith("no-")) {
                const positive = byName.get(name.slice(3));

                if (positive?.type === "boolean") {
                    flags[positive.name] = false;
                    continue;
                }
            }

            if (!flag) {
                // --Format and --out_dir are understood.
                flag = byName.get(name.toLowerCase().replace(/_/g, "-"));
            }

            if (!flag) {
                throw new UsageError(`Unknown option --${name}`, suggestion(name, [...byName.keys()], "--"));
            }

            if (flag.type === "boolean") {
                assign(flag, inline ?? true, `--${name}`);
                continue;
            }

            if (inline !== undefined) {
                assign(flag, inline, `--${name}`);
                continue;
            }

            const next = argv[index + 1];

            if (next === undefined || (next.startsWith("-") && next !== "-" && !/^-\d/.test(next))) {
                assign(flag, true, `--${name}`);
            } else {
                assign(flag, next, `--${name}`);
                index++;
            }

            continue;
        }

        // Short flags: -r, -rf, -o file, -ofile, -c4.
        const letters = arg.slice(1);

        for (let position = 0; position < letters.length; position++) {
            const letter = letters[position] as string;
            const flag = byShort.get(letter);

            if (!flag) {
                throw new UsageError(`Unknown option -${letter}`);
            }

            if (flag.type === "boolean") {
                flags[flag.name] = true;
                continue;
            }

            const rest = letters.slice(position + 1);

            if (rest !== "") {
                assign(flag, rest.startsWith("=") ? rest.slice(1) : rest, `-${letter}`);
            } else {
                const next = argv[index + 1];

                if (next === undefined) {
                    assign(flag, true, `-${letter}`);
                } else {
                    assign(flag, next, `-${letter}`);
                    index++;
                }
            }

            break;
        }
    }

    return { flags, positionals };
}

/** "Did you mean …?" for a mistyped word. */
export function suggestion(word: string, candidates: readonly string[], prefix = ""): string | undefined {
    let best: string | undefined;
    let bestDistance = Infinity;

    for (const candidate of candidates) {
        const distance = levenshtein(word.toLowerCase(), candidate.toLowerCase());

        if (distance < bestDistance) {
            best = candidate;
            bestDistance = distance;
        }
    }

    if (best !== undefined && bestDistance <= Math.max(2, Math.floor(word.length / 3))) {
        return `Did you mean ${prefix}${best}?`;
    }

    return undefined;
}

function levenshtein(a: string, b: string): number {
    let previous = Array.from({ length: b.length + 1 }, (_, index) => index);

    for (let i = 1; i <= a.length; i++) {
        const current = [i];

        for (let j = 1; j <= b.length; j++) {
            current[j] = Math.min(
                (previous[j] ?? 0) + 1,
                (current[j - 1] ?? 0) + 1,
                (previous[j - 1] ?? 0) + (a[i - 1] === b[j - 1] ? 0 : 1)
            );
        }

        previous = current;
    }

    return previous[b.length] ?? 0;
}

/** `key=value` pairs from a repeatable flag. */
export function pairs(values: string[] | undefined, flag: string): Record<string, string> | undefined {
    if (!values || values.length === 0) {
        return undefined;
    }

    const result: Record<string, string> = {};

    for (const value of values) {
        const separator = value.search(/[=:]/);

        if (separator < 1) {
            throw new UsageError(`${flag} takes key=value, got "${value}"`);
        }

        result[value.slice(0, separator).trim()] = value.slice(separator + 1).trim();
    }

    return result;
}
