// What the MCP server offers an assistant: the same work as `cmpsr compress`,
// `cmpsr jobs` and `cmpsr account`, described so that a model can call it.
//
// The tools run the code of the commands themselves, so a file compressed by
// an assistant is named, saved and counted exactly like one compressed by hand.

import { existsSync, statSync } from "node:fs";
import { mkdir } from "node:fs/promises";
import { homedir } from "node:os";
import { dirname, isAbsolute, join, resolve } from "node:path";
import { UsageError, parse } from "../args";
import type { Flags } from "../args";
import { ApiError, JobFailedError, NetworkError, download } from "../api";
import type { Job } from "../api";
import { bundleToArgv } from "../config";
import type { FlagBundle } from "../config";
import { AuthError, createContext } from "../context";
import type { Context } from "../context";
import { explain } from "../errors";
import { collectInputs, isUrl, withFormat } from "../files";
import { COMPRESS_FLAGS, createRunner, pool, readConcurrency, readWalkOptions, toJson, totals } from "../commands/compress";
import type { Result } from "../commands/compress";
import { bytes } from "../ui";
import { ToolInputError } from "./server";
import type { Tool, ToolCall, ToolResult } from "./server";

export const INSTRUCTIONS =
    "Compressor makes files smaller and converts them: images, video, audio and documents. " +
    "Use `compress` for local files, folders and URLs. Give absolute paths. " +
    "Originals are never changed unless you set in_place; by default each result is written next to its source as <name>.min.<ext>. " +
    "Every file counts against the monthly quota of the account by its original size; `get_account` shows what is left. " +
    "Large videos can take minutes: set async to true and follow the job with `get_job`. " +
    "If a tool says the user is not logged in, ask them to run `cmpsr login` in a terminal; you cannot do it for them.";

const NOT_LOGGED_IN =
    "Compressor is not connected to an account on this computer. Ask the user to run `cmpsr login` in a terminal " +
    "(it opens the browser to confirm), or to set COMPRESSOR_API_KEY in the configuration of this MCP server. Then try again.";

// --- Arguments ----------------------------------------------------------------

const text = (value: unknown, name: string): string | undefined => {
    if (value === undefined || value === null || value === "") {
        return undefined;
    }

    if (typeof value !== "string") {
        throw new ToolInputError(`${name} must be a string`);
    }

    return value;
};

const flag = (value: unknown, name: string): boolean | undefined => {
    if (value === undefined || value === null) {
        return undefined;
    }

    if (typeof value !== "boolean") {
        throw new ToolInputError(`${name} must be true or false`);
    }

    return value;
};

const count = (value: unknown, name: string): number | undefined => {
    if (value === undefined || value === null) {
        return undefined;
    }

    // Models sometimes send numbers as strings.
    const number = typeof value === "string" && value.trim() !== "" ? Number(value) : value;

    if (typeof number !== "number" || !Number.isInteger(number) || number < 1) {
        throw new ToolInputError(`${name} must be a whole number above zero`);
    }

    return number;
};

/** A list, or a single value where a list was expected. */
const list = (value: unknown, name: string): string[] | undefined => {
    if (value === undefined || value === null) {
        return undefined;
    }

    const items = Array.isArray(value) ? value : [value];

    if (items.some((item) => typeof item !== "string" || item === "")) {
        throw new ToolInputError(`${name} must be a list of strings`);
    }

    return items.length > 0 ? (items as string[]) : undefined;
};

/** `~/Pictures` and relative paths, as a person would type them. */
function localPath(value: string): string {
    if (value === "~" || value.startsWith("~/")) {
        return join(homedir(), value.slice(1));
    }

    return isAbsolute(value) ? value : resolve(value);
}

function context(args: Record<string, unknown>, signal: AbortSignal): Context {
    const profile = text(args.profile, "profile");

    try {
        return createContext(profile ? { profile } : {}, signal);
    } catch (err) {
        throw err instanceof UsageError ? new ToolInputError(err.message) : err;
    }
}

/** Errors a tool call can end in, said so that the assistant can act on them. */
function failure(err: unknown, ctx: Context): ToolInputError {
    if (err instanceof AuthError) {
        return new ToolInputError(NOT_LOGGED_IN);
    }

    if (err instanceof ToolInputError) {
        return err;
    }

    const explained = explain(err, ctx);
    const parts = [explained.message, ...explained.details, explained.hint].filter(Boolean);

    if (err instanceof ApiError && err.status === 401) {
        return new ToolInputError(`The API key was not accepted. ${NOT_LOGGED_IN}`);
    }

    if (explained.requestId) {
        parts.push(`(${explained.requestKind} ${explained.requestId})`);
    }

    return new ToolInputError(parts.join(" "));
}

const answer = (structured: Record<string, unknown>, isError = false): ToolResult => ({
    text: JSON.stringify(structured, null, 2),
    structured,
    isError
});

// --- compress -------------------------------------------------------------------

const FORMATS = ["jpeg", "png", "webp", "avif", "mp4", "webm", "mp3", "opus", "pdf"];

const compressSchema = {
    type: "object",
    properties: {
        inputs: {
            type: "array",
            items: { type: "string" },
            minItems: 1,
            description: "Absolute paths of files or folders, and/or http(s) URLs. A folder contributes its images, video, audio and documents."
        },
        level: { type: "string", enum: ["medium", "high", "ultra"], description: "How hard to compress. high is the default and visually lossless for most files; ultra is smaller with some visible loss." },
        format: {
            type: "array",
            items: { type: "string", enum: FORMATS },
            description: "Convert to this format. Usually one value. For a folder of mixed files give one per kind, such as [\"webp\", \"mp4\"]: each applies only to files of its kind."
        },
        width: { type: "integer", minimum: 1, description: "Resize images and video to this width in pixels. The height follows unless given." },
        height: { type: "integer", minimum: 1, description: "Resize images and video to this height in pixels. The width follows unless given." },
        mode: { type: "string", enum: ["auto", "cover", "contain", "exact"], description: "With width and height: auto fits inside the frame (default), cover fills it and crops, contain pads, exact stretches (video only)." },
        gravity: { type: "string", enum: ["center", "top-left", "top", "top-right", "right", "bottom-right", "bottom", "bottom-left", "left"], description: "Which part mode cover keeps." },
        background: { type: "string", description: "What mode contain pads with: a hex colour such as #ffffff, auto or blur." },
        codec: { type: "string", enum: ["h264", "av1", "vp8", "vp9"], description: "Video codec: h264 or av1 for mp4, vp8 or vp9 for webm." },
        output: { type: "string", description: "Where to write the result: a file path for one input, or a folder. Without output, out_dir or in_place, each result goes next to its source as <name>.min.<ext>." },
        out_dir: { type: "string", description: "Write results to this folder, keeping the folder structure of the inputs." },
        in_place: { type: "boolean", description: "Replace the original files. Only when the user asked to overwrite them." },
        backup: { type: "boolean", description: "With in_place, keep each original as <name>.orig." },
        suffix: { type: "string", description: "Added before the extension of a result. The default is .min" },
        keep_larger: { type: "boolean", description: "Save a result even when it is not smaller than the original. By default such a file is left alone." },
        skip_existing: { type: "boolean", description: "Skip inputs whose result file already exists." },
        download: { type: "boolean", description: "false returns a download URL for each result instead of saving it. The URL works for a limited time." },
        recursive: { type: "boolean", description: "Go into subfolders of the folders given." },
        include: { type: "array", items: { type: "string" }, description: "Only files that match these globs, such as *.png or hero/**." },
        exclude: { type: "array", items: { type: "string" }, description: "Leave out files that match these globs." },
        kinds: { type: "array", items: { type: "string", enum: ["image", "video", "audio", "document"] }, description: "Only these kinds of files from a folder." },
        async: { type: "boolean", description: "Queue the jobs and return their IDs at once, without waiting or saving. Use for large videos, then call get_job." },
        options: { type: "object", description: "Advanced: options of the Compressor API as they appear in its documentation, such as {\"image\": {\"resize\": {\"mode\": \"cover\"}}}. Use only names from the documentation at https://compressor.app/llms.txt. They win over the fields above.", additionalProperties: true },
        dry_run: { type: "boolean", description: "List what would be processed and where results would go, without sending anything or using quota." },
        profile: { type: "string", description: "A saved login other than the default one, when the user names it." }
    },
    required: ["inputs"],
    additionalProperties: false
};

function compressFlags(args: Record<string, unknown>): Flags {
    const known = new Set(Object.keys(compressSchema.properties));
    const unknown = Object.keys(args).filter((name) => !known.has(name));

    if (unknown.length > 0) {
        throw new ToolInputError(`Unknown argument: ${unknown.join(", ")}. The arguments are: ${[...known].join(", ")}.`);
    }

    const bundle: Record<string, string | number | boolean | string[] | undefined> = {
        level: text(args.level, "level"),
        format: list(args.format, "format"),
        width: count(args.width, "width"),
        height: count(args.height, "height"),
        mode: text(args.mode, "mode"),
        gravity: text(args.gravity, "gravity"),
        background: text(args.background, "background"),
        codec: text(args.codec, "codec"),
        suffix: text(args.suffix, "suffix"),
        "in-place": flag(args.in_place, "in_place"),
        backup: flag(args.backup, "backup"),
        "keep-larger": flag(args.keep_larger, "keep_larger"),
        "skip-existing": flag(args.skip_existing, "skip_existing"),
        recursive: flag(args.recursive, "recursive"),
        include: list(args.include, "include"),
        exclude: list(args.exclude, "exclude"),
        type: list(args.kinds, "kinds"),
        async: flag(args.async, "async"),
        "dry-run": flag(args.dry_run, "dry_run")
    };

    const output = text(args.output, "output");
    const outDir = text(args.out_dir, "out_dir");

    if (output !== undefined) {
        // A trailing slash says "this is a folder"; keep it through the path handling.
        bundle.output = localPath(output) + (/[\\/]$/.test(output) && !/[\\/]$/.test(localPath(output)) ? "/" : "");
    }

    if (outDir !== undefined) {
        bundle["out-dir"] = localPath(outDir);
    }

    if (flag(args.download, "download") === false) {
        bundle["no-download"] = true;
    }

    if (args.options !== undefined && args.options !== null) {
        if (typeof args.options !== "object" || Array.isArray(args.options)) {
            throw new ToolInputError("options must be an object");
        }

        bundle.options = JSON.stringify(args.options);
    }

    const given = Object.fromEntries(Object.entries(bundle).filter(([, value]) => value !== undefined && value !== false)) as FlagBundle;

    try {
        return parse(bundleToArgv(given, "compress"), COMPRESS_FLAGS).flags;
    } catch (err) {
        throw err instanceof UsageError ? new ToolInputError(readable(err)) : err;
    }
}

/** The CLI speaks of flags; the assistant knows arguments. */
function readable(err: UsageError): string {
    const message = [err.message, err.hint]
        .filter(Boolean)
        .join(" ")
        .replace(/--(?:no-)?([a-z][a-z-]*)/g, (_, name: string) => {
            const argument = { type: "kinds", "no-download": "download" }[name] ?? name.replace(/-/g, "_");

            return argument;
        });

    return message;
}

async function compress(args: Record<string, unknown>, call: ToolCall): Promise<ToolResult> {
    const inputs = list(args.inputs, "inputs");

    if (!inputs) {
        throw new ToolInputError("inputs is required: a list of file paths, folder paths or URLs");
    }

    const flags = compressFlags(args);
    const ctx = context(args, call.signal);
    const started = Date.now();

    try {
        const { inputs: found, ignored } = collectInputs(
            inputs.map((input) => (isUrl(input) ? input : localPath(input))),
            readWalkOptions(flags, ctx)
        );

        if (found.length === 0) {
            throw new ToolInputError(
                ignored > 0
                    ? `Nothing to compress: ${ignored} ${ignored === 1 ? "file was" : "files were"} left out by include, exclude or kinds, or are not a kind Compressor handles.`
                    : "Nothing to compress: the folders given hold no images, video, audio or documents. Set recursive to look in subfolders."
            );
        }

        const dryRun = flags["dry-run"] === true;
        const client = dryRun ? null : ctx.client();
        const runner = createRunner(flags, ctx, found.length, client);
        const results: Result[] = [];

        await pool(
            found,
            readConcurrency(flags, ctx),
            async (input) => {
                const result = await runner.run(input, 40);

                results.push(result);
                call.progress(results.length, found.length, `${input.label}: ${result.status}`);
            },
            () => call.signal.aborted || runner.fatal
        );

        const summary = totals(results, found.length, Date.now() - started);
        const fatal = results.find((result) => result.error?.fatal);
        const notes: string[] = [];

        if (fatal?.error) {
            notes.push(fatal.error.exitCode === 3 ? NOT_LOGGED_IN : [fatal.error.message, fatal.error.hint].filter(Boolean).join(" "));
        }

        if (ignored > 0) {
            notes.push(`${ignored} ${ignored === 1 ? "file in the folders was" : "files in the folders were"} left out (not a kind Compressor handles, or excluded).`);
        }

        if (summary.enqueued) {
            notes.push("Queued jobs are not finished. Call get_job with a job_id (and wait: true) to follow one and save its result.");
        }

        if (dryRun) {
            notes.push("Dry run: nothing was sent.");
        }

        // An error only when nothing at all went through; a partly failed
        // batch is a result with failures in it.
        const nothingWorked = summary.failed > 0 && summary.failed + summary.skipped === summary.total;

        return answer(
            {
                results: results.map((result) => toJson(result)),
                summary: { ...summary, saved: bytes(summary.saved_bytes) },
                ...(notes.length > 0 ? { notes } : {})
            },
            nothingWorked
        );
    } catch (err) {
        throw err instanceof UsageError ? new ToolInputError(readable(err)) : failure(err, ctx);
    }
}

// --- get_job --------------------------------------------------------------------

const jobSchema = {
    type: "object",
    properties: {
        job_id: { type: "string", description: "The ID of the job, as returned by compress." },
        wait: { type: "boolean", description: "Wait until the job is completed or failed, up to timeout_seconds." },
        timeout_seconds: { type: "integer", minimum: 1, maximum: 900, description: "How long to wait. The default is 60. If the job is still running after that, call again." },
        output: { type: "string", description: "Save the result of a completed job here: a file path or a folder. Without it, only the status and the download URL are returned." },
        profile: { type: "string", description: "A saved login other than the default one, when the user names it." }
    },
    required: ["job_id"],
    additionalProperties: false
};

function describeJob(job: Job, path: string | null): Record<string, unknown> {
    const inputSize = job.input?.size ?? null;
    const outputSize = job.output?.size ?? null;
    const done = job.status === "completed" && inputSize !== null && outputSize !== null;

    return {
        job_id: job.id,
        status: job.status,
        url: job.url,
        path,
        input: job.input,
        output: job.output,
        saved_bytes: done ? inputSize - outputSize : null,
        saved_percent: done && inputSize ? Math.round(((inputSize - outputSize) / inputSize) * 1000) / 10 : null,
        error: job.error
    };
}

async function getJob(args: Record<string, unknown>, call: ToolCall): Promise<ToolResult> {
    const id = text(args.job_id, "job_id");

    if (!id) {
        throw new ToolInputError("job_id is required");
    }

    const output = text(args.output, "output");
    const timeout = Math.min(count(args.timeout_seconds, "timeout_seconds") ?? 60, 900);
    const ctx = context(args, call.signal);

    try {
        const client = ctx.client();

        let job = await client.job(id);
        let note: string | null = null;

        if (flag(args.wait, "wait") === true && (job.status === "enqueued" || job.status === "processing")) {
            const started = Date.now();

            try {
                job = await client.wait(id, (current) => call.progress(Math.round((Date.now() - started) / 1000), timeout, `Job is ${current.status}`), timeout * 1000);
            } catch (err) {
                if (err instanceof JobFailedError) {
                    job = err.job;
                } else if (err instanceof NetworkError && /did not finish/.test(err.message)) {
                    // Still running is an answer, not a failure.
                    job = await client.job(id);
                    note = `Still ${job.status} after ${timeout} seconds. Call get_job again to keep waiting.`;
                } else {
                    throw err;
                }
            }
        }

        let path: string | null = null;

        if (output !== undefined && job.status === "completed") {
            if (!job.url) {
                note = "The job has no file to download: its result went to the user's own storage.";
            } else {
                const name = withFormat(job.output?.name || job.input?.name || job.id, job.input?.format ?? null, job.output?.format ?? null);
                const target = localPath(output);
                const isDirectory = /[\\/]$/.test(output) || (existsSync(target) && statSync(target).isDirectory());

                path = isDirectory ? join(target, name) : target;

                await mkdir(dirname(path), { recursive: true });
                await download(job.url, path, undefined, call.signal);
            }
        } else if (output !== undefined && job.status !== "failed") {
            note ??= `Nothing was saved: the job is ${job.status}. Call again with wait: true.`;
        }

        return answer({ ...describeJob(job, path), ...(note ? { note } : {}) }, job.status === "failed");
    } catch (err) {
        throw failure(err, ctx);
    }
}

// --- get_account ----------------------------------------------------------------

const accountSchema = {
    type: "object",
    properties: {
        profile: { type: "string", description: "A saved login other than the default one, when the user names it." }
    },
    additionalProperties: false
};

async function getAccount(args: Record<string, unknown>, call: ToolCall): Promise<ToolResult> {
    const ctx = context(args, call.signal);

    try {
        const account = await ctx.client().account();
        const { quota } = account;

        return answer({
            logged_in: true,
            email: ctx.key()?.source === "profile" ? (ctx.profile.email ?? null) : null,
            account_id: account.account.id,
            api_key: { name: account.key.name, prefix: account.key.prefix },
            max_file_size: account.account.max_file_size,
            max_file_size_readable: account.account.max_file_size ? bytes(account.account.max_file_size) : null,
            quota: quota
                ? {
                      ...quota,
                      resets_at: quota.resets_at ? new Date(quota.resets_at * 1000).toISOString() : null,
                      readable: `${bytes(quota.used)} of ${bytes(quota.limit)} used, ${bytes(quota.remaining)} left`
                  }
                : null,
            billing: quota ? "monthly quota" : "pay as you go"
        });
    } catch (err) {
        throw failure(err, ctx);
    }
}

// --- The list -------------------------------------------------------------------

export const TOOLS: Tool[] = [
    {
        name: "compress",
        title: "Compress, convert or resize files",
        description:
            "Makes files smaller with Compressor, and optionally converts or resizes them. Takes local files, folders and URLs: " +
            "images (JPEG, PNG, WebP, AVIF, GIF, HEIC, SVG, TIFF), video (MP4, MOV, WebM, MKV, AVI), audio (MP3, WAV, FLAC, AAC, OGG, Opus) and documents (PDF, Office files). " +
            "Use it to optimise images for the web, shrink a video or PDF under a size limit, or convert between formats (to webp, avif, jpeg, png, mp4, webm, mp3, opus or pdf). " +
            "Local files are uploaded to Compressor for processing. Results are saved next to the originals as <name>.min.<ext> unless output, out_dir or in_place says otherwise; originals are kept. " +
            "Returns, for each file, its status, the sizes before and after, and where the result is. A file that cannot be made smaller is reported as unchanged and left alone.",
        inputSchema: compressSchema,
        annotations: { readOnlyHint: false, destructiveHint: true, idempotentHint: false, openWorldHint: true },
        run: compress
    },
    {
        name: "get_job",
        title: "Check or fetch a Compressor job",
        description:
            "Looks up a job that compress queued with async: true. Reports whether it is enqueued, processing, completed or failed. " +
            "With wait: true it waits for the job to finish; with output it saves the result of a completed job to disk.",
        inputSchema: jobSchema,
        annotations: { readOnlyHint: false, destructiveHint: false, idempotentHint: true, openWorldHint: true },
        run: getJob
    },
    {
        name: "get_account",
        title: "Show the Compressor account and quota",
        description:
            "Shows which Compressor account this computer is connected to, how much of the monthly quota is used and left, and the largest file the plan accepts. " +
            "Use it to check that Compressor is set up, or before a large batch.",
        inputSchema: accountSchema,
        annotations: { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: true },
        run: getAccount
    }
];
