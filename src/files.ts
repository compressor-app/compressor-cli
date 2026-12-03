// Which files to process and where their results go.

import { readdirSync, statSync } from "node:fs";
import { basename, dirname, extname, join, relative, resolve, sep } from "node:path";
import { UsageError } from "./args";
import { extensionOf, kindOf } from "./options";
import type { Kind } from "./options";

export interface Input {
    type: "file" | "url" | "stdin";
    /** The path, the URL, or `-`. */
    source: string;
    /** What is shown in the output: the path as typed, or the URL without its query. */
    label: string;
    /** The file name sent to the API and used to name the result. */
    name: string;
    /** Path below the folder that was given, used to mirror folders into --out-dir. */
    relative: string;
    size: number | null;
    /** The file was named by the user, not found in a folder. */
    explicit: boolean;
}

export interface WalkOptions {
    recursive: boolean;
    /** Take every file from a folder, not only the kinds the API is known to handle. */
    all: boolean;
    include: string[];
    exclude: string[];
    kinds: Kind[];
    /** Results of earlier runs (`photo.min.jpg`) are left alone. */
    suffix: string;
    hidden: boolean;
}

const SKIPPED_DIRECTORIES = new Set(["node_modules", ".git", ".svn", ".hg", ".DS_Store", "__MACOSX"]);

export const isUrl = (value: string): boolean => /^https?:\/\//i.test(value);

/** A glob (`*`, `**`, `?`, `{a,b}`) as a regular expression. */
export function globToRegExp(glob: string): RegExp {
    let pattern = "";

    for (let index = 0; index < glob.length; index++) {
        const char = glob[index] as string;

        if (char === "*") {
            if (glob[index + 1] === "*") {
                // `**/` also matches no folder at all.
                if (glob[index + 2] === "/") {
                    pattern += "(?:.*/)?";
                    index += 2;
                } else {
                    pattern += ".*";
                    index++;
                }
            } else {
                pattern += "[^/]*";
            }
        } else if (char === "?") {
            pattern += "[^/]";
        } else if (char === "{") {
            const end = glob.indexOf("}", index);

            if (end === -1) {
                pattern += "\\{";
            } else {
                const choices = glob.slice(index + 1, end).split(",").map(escape);

                pattern += `(?:${choices.join("|")})`;
                index = end;
            }
        } else {
            pattern += escape(char);
        }
    }

    return new RegExp(`^${pattern}$`, "i");
}

function escape(text: string): string {
    return text.replace(/[.+^$()|[\]\\{}*?]/g, "\\$&");
}

/** A pattern without a slash is matched against the file name, otherwise against the path. */
function matcher(globs: string[]): (path: string) => boolean {
    const tests = globs.map((glob) => {
        const expression = globToRegExp(glob.replace(/^\.\//, ""));

        return glob.includes("/")
            ? (path: string): boolean => expression.test(path)
            : (path: string): boolean => expression.test(basename(path));
    });

    return (path) => tests.some((test) => test(path));
}

const posix = (path: string): string => (sep === "/" ? path : path.split(sep).join("/"));

/** Turns the arguments into the list of inputs, in a stable order. */
export function collectInputs(args: string[], options: WalkOptions): { inputs: Input[]; ignored: number } {
    const inputs: Input[] = [];
    const seen = new Set<string>();
    const included = options.include.length > 0 ? matcher(options.include) : null;
    const excluded = options.exclude.length > 0 ? matcher(options.exclude) : null;

    let ignored = 0;

    const wanted = (path: string, name: string): boolean => {
        const kind = kindOf(name);

        if (options.kinds.length > 0 && (!kind || !options.kinds.includes(kind))) {
            return false;
        }

        if (included && !included(path)) {
            return false;
        }

        if (excluded?.(path)) {
            return false;
        }

        return true;
    };

    const addFile = (path: string, relativePath: string, explicit: boolean, size: number): void => {
        const key = resolve(path);

        if (seen.has(key)) {
            return;
        }

        seen.add(key);
        inputs.push({
            type: "file",
            source: path,
            label: path,
            name: basename(path),
            relative: relativePath,
            size,
            explicit
        });
    };

    const walk = (directory: string, root: string, depth: number): void => {
        let entries;

        try {
            entries = readdirSync(directory, { withFileTypes: true });
        } catch (err) {
            throw new UsageError(`Cannot read ${directory}: ${(err as NodeJS.ErrnoException).code ?? err}`);
        }

        entries.sort((a, b) => a.name.localeCompare(b.name));

        for (const entry of entries) {
            const path = join(directory, entry.name);

            if (!options.hidden && entry.name.startsWith(".")) {
                continue;
            }

            if (entry.isDirectory()) {
                if ((options.recursive || depth < 0) && !SKIPPED_DIRECTORIES.has(entry.name)) {
                    walk(path, root, depth + 1);
                }

                continue;
            }

            if (!entry.isFile()) {
                continue;
            }

            const relativePath = posix(relative(root, path));

            // Only kinds the API handles are taken from a folder, and never
            // the results of an earlier run.
            if (
                (!options.all && !kindOf(entry.name)) ||
                (options.suffix && basename(entry.name, extname(entry.name)).endsWith(options.suffix)) ||
                !wanted(relativePath, entry.name)
            ) {
                ignored++;
                continue;
            }

            addFile(path, relativePath, false, statSync(path).size);
        }
    };

    for (const arg of args) {
        if (arg === "-") {
            if (inputs.some((input) => input.type === "stdin")) {
                throw new UsageError("Standard input (-) can only be given once");
            }

            inputs.push({ type: "stdin", source: "-", label: "stdin", name: "file", relative: "file", size: null, explicit: true });
            continue;
        }

        if (isUrl(arg)) {
            if (!seen.has(arg)) {
                seen.add(arg);
                inputs.push({ type: "url", source: arg, label: urlLabel(arg), name: urlName(arg), relative: urlName(arg), size: null, explicit: true });
            }

            continue;
        }

        let stats;

        try {
            stats = statSync(arg);
        } catch {
            // A pattern the shell did not expand (quoted, or on Windows).
            if (/[*?{]/.test(arg)) {
                const before = inputs.length;

                expandGlob(arg, options, wanted, addFile);

                if (inputs.length === before) {
                    throw new UsageError(`No files match ${arg}`);
                }

                continue;
            }

            throw new UsageError(
                `${arg}: no such file or directory`,
                /^[\w-]+\.[a-z]{2,}(\/|$)/i.test(arg) ? `For a URL, include the scheme: https://${arg}` : undefined
            );
        }

        if (stats.isDirectory()) {
            walk(arg, arg, 0);
        } else if (stats.isFile()) {
            if (wanted(posix(arg), basename(arg))) {
                addFile(arg, basename(arg), true, stats.size);
            } else {
                ignored++;
            }
        } else {
            throw new UsageError(`${arg} is not a regular file`);
        }
    }

    return { inputs, ignored };
}

function expandGlob(
    pattern: string,
    options: WalkOptions,
    wanted: (path: string, name: string) => boolean,
    addFile: (path: string, relativePath: string, explicit: boolean, size: number) => void
): void {
    const normalized = posix(pattern);
    const parts = normalized.split("/");
    const firstWild = parts.findIndex((part) => /[*?{]/.test(part));
    const root = parts.slice(0, firstWild).join("/") || (normalized.startsWith("/") ? "/" : ".");
    const expression = globToRegExp(parts.slice(firstWild).join("/"));
    const deep = parts.slice(firstWild).length > 1;

    const visit = (directory: string): void => {
        let entries;

        try {
            entries = readdirSync(directory, { withFileTypes: true });
        } catch {
            return;
        }

        entries.sort((a, b) => a.name.localeCompare(b.name));

        for (const entry of entries) {
            const path = join(directory, entry.name);
            const relativePath = posix(relative(root, path));

            if (entry.isDirectory()) {
                if (deep && !SKIPPED_DIRECTORIES.has(entry.name) && (options.hidden || !entry.name.startsWith("."))) {
                    visit(path);
                }
            } else if (entry.isFile() && expression.test(relativePath) && wanted(relativePath, entry.name)) {
                addFile(path, relativePath, true, statSync(path).size);
            }
        }
    };

    visit(root);
}

/** The file name at the end of a URL, or a neutral one. */
export function urlName(url: string): string {
    try {
        const parsed = new URL(url);
        const last = decodeURIComponent(parsed.pathname.split("/").filter(Boolean).pop() ?? "");
        const safe = last.replace(/[\\/:*?"<>|\u0000-\u001f]/g, "_");

        return safe && safe !== "." && safe !== ".." ? safe : "download";
    } catch {
        return "download";
    }
}

/** A URL as it is shown: no query string, which may hold a signature. */
function urlLabel(url: string): string {
    try {
        const parsed = new URL(url);

        return `${parsed.host}${parsed.pathname}`;
    } catch {
        return url;
    }
}

// --- Where results go -------------------------------------------------------

export interface OutputPlan {
    /** One input, one exact path (-o). */
    file?: string;
    /** A folder that mirrors the inputs (--out-dir). */
    directory?: string;
    /** Results replace their sources. */
    inPlace: boolean;
    suffix: string;
    stdout: boolean;
}

/** Swaps the extension when the result is in another format than its source. */
export function withFormat(name: string, inputFormat: string | null, outputFormat: string | null): string {
    if (!outputFormat || outputFormat === inputFormat) {
        return name;
    }

    const extension = extname(name);
    const wantedExtension = extensionOf(outputFormat);

    // photo.jpeg converted to jpeg stays photo.jpeg.
    if (extensionOf(extension.slice(1).toLowerCase()) === wantedExtension) {
        return name;
    }

    return `${extension ? name.slice(0, -extension.length) : name}.${wantedExtension}`;
}

/**
 * The path a result is written to. `outputFormat` is what the API returned,
 * or what the flags ask for when the path is predicted before the job runs.
 */
export function outputPath(input: Input, plan: OutputPlan, inputFormat: string | null, outputFormat: string | null): string {
    if (plan.file) {
        return plan.file;
    }

    if (plan.directory) {
        return join(plan.directory, withFormat(input.relative, inputFormat, outputFormat));
    }

    const converted = withFormat(input.name, inputFormat, outputFormat);

    // A URL or standard input has no source file to protect: no suffix needed.
    if (input.type !== "file") {
        return converted;
    }

    const directory = dirname(input.source);

    if (plan.inPlace) {
        return join(directory, converted);
    }

    // A converted file already has a name of its own (photo.webp).
    if (converted !== input.name) {
        return join(directory, converted);
    }

    return join(directory, addSuffix(converted, plan.suffix || ".min"));
}

function addSuffix(name: string, suffix: string): string {
    const extension = extname(name);

    return `${extension ? name.slice(0, -extension.length) : name}${suffix}${extension}`;
}
