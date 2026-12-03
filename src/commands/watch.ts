// cmpsr watch: compresses files as they appear in a folder.

import { statSync, watch as watchDirectory } from "node:fs";
import { basename, extname, join, relative, resolve, sep } from "node:path";
import { UsageError } from "../args";
import type { Flags } from "../args";
import type { Context } from "../context";
import { globToRegExp } from "../files";
import type { Input } from "../files";
import { kindOf } from "../options";
import { c, note, sym } from "../ui";
import { createRunner, readConcurrency, readWalkOptions } from "./compress";

export async function watch(positionals: string[], flags: Flags, ctx: Context): Promise<number> {
    const roots = positionals.length > 0 ? positionals : ["."];

    for (const root of roots) {
        let stats;

        try {
            stats = statSync(root);
        } catch {
            throw new UsageError(`${root}: no such directory`);
        }

        if (!stats.isDirectory()) {
            throw new UsageError(`${root} is not a directory`, "cmpsr watch takes folders. For single files use cmpsr compress.");
        }
    }

    if (flags.stdout === true || flags["dry-run"] === true) {
        throw new UsageError("--stdout and --dry-run do not work with watch");
    }

    const walk = readWalkOptions(flags, ctx);
    const concurrency = readConcurrency(flags, ctx);

    // More than one input, as far as the output options are concerned.
    const runner = createRunner(flags, ctx, 2, ctx.client());
    const outputRoot = runner.plan.directory ? resolve(runner.plan.directory) : null;

    const posix = (path: string): string => (sep === "/" ? path : path.split(sep).join("/"));
    const includes = walk.include.map((glob) => ({ glob, expression: globToRegExp(glob) }));
    const excludes = walk.exclude.map((glob) => ({ glob, expression: globToRegExp(glob) }));
    const matches = (list: typeof includes, path: string): boolean =>
        list.some(({ glob, expression }) => expression.test(glob.includes("/") ? path : basename(path)));

    // Files this process wrote, so a result is never taken for a new input.
    const written = new Map<string, number>();
    const timers = new Map<string, NodeJS.Timeout>();
    const queue: Input[] = [];
    const queued = new Set<string>();

    let active = 0;
    let processed = 0;

    const eligible = (path: string, relativePath: string): boolean => {
        const name = basename(path);

        if (!walk.hidden && relativePath.split("/").some((part) => part.startsWith("."))) {
            return false;
        }

        if (/\.(part|tmp|crdownload|download|orig)$/i.test(name) || relativePath.split("/").includes("node_modules")) {
            return false;
        }

        if (outputRoot && (resolve(path) === outputRoot || resolve(path).startsWith(outputRoot + sep))) {
            return false;
        }

        const kind = kindOf(name);

        if ((!walk.all && !kind) || (walk.kinds.length > 0 && (!kind || !walk.kinds.includes(kind)))) {
            return false;
        }

        if (walk.suffix && basename(name, extname(name)).endsWith(walk.suffix)) {
            return false;
        }

        if (includes.length > 0 && !matches(includes, relativePath)) {
            return false;
        }

        return !matches(excludes, relativePath);
    };

    const pump = (): void => {
        while (active < concurrency && queue.length > 0) {
            const input = queue.shift() as Input;

            active++;

            void runner
                .run(input, Math.min(44, [...input.label].length))
                .then((result) => {
                    processed++;

                    if (result.path) {
                        try {
                            written.set(resolve(result.path), statSync(result.path).mtimeMs);
                        } catch {
                            // The file is gone again: nothing to remember.
                        }
                    }
                })
                .finally(() => {
                    active--;
                    queued.delete(resolve(input.source));
                    pump();
                });
        }
    };

    /** Waits until a file has stopped growing, then queues it. */
    const settle = (path: string, root: string, lastSize = -1): void => {
        const key = resolve(path);

        clearTimeout(timers.get(key));

        timers.set(
            key,
            setTimeout(() => {
                timers.delete(key);

                let stats;

                try {
                    stats = statSync(path);
                } catch {
                    return;
                }

                if (!stats.isFile() || stats.size === 0) {
                    return;
                }

                if (stats.size !== lastSize) {
                    settle(path, root, stats.size);
                    return;
                }

                // Our own result, unchanged since we wrote it.
                if (written.get(key) === stats.mtimeMs || queued.has(key)) {
                    return;
                }

                queued.add(key);
                queue.push({
                    type: "file",
                    source: path,
                    label: path,
                    name: basename(path),
                    relative: posix(relative(root, path)),
                    size: stats.size,
                    explicit: false
                });

                pump();
            }, 400)
        );
    };

    const watchers = roots.map((root) => {
        try {
            return watchDirectory(root, { recursive: walk.recursive }, (_event, filename) => {
                if (!filename) {
                    return;
                }

                const path = join(root, String(filename));

                if (eligible(path, posix(String(filename)))) {
                    settle(path, root);
                }
            });
        } catch (err) {
            throw new UsageError(`Cannot watch ${root}: ${(err as Error).message}`);
        }
    });

    note(`${sym.info} Watching ${roots.map((root) => c.bold(root)).join(", ")}${walk.recursive ? " and subfolders" : ""} for new files. ${c.dim("Ctrl+C to stop.")}`);

    await new Promise<void>((done) => {
        ctx.signal.addEventListener("abort", () => done(), { once: true });
    });

    for (const watcher of watchers) {
        watcher.close();
    }

    for (const timer of timers.values()) {
        clearTimeout(timer);
    }

    note(`\n${sym.ok} Stopped. ${processed} ${processed === 1 ? "file" : "files"} processed.`);

    return 0;
}
