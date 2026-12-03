// Turning whatever went wrong into something a person can act on.

import { UsageError } from "./args";
import { ApiError, JobFailedError, NetworkError } from "./api";
import { AuthError } from "./context";
import type { Context } from "./context";
import { c, error as printError, note } from "./ui";

export interface Explained {
    message: string;
    code: string | null;
    requestId: string | null;
    /** What the ID refers to. */
    requestKind: "request" | "job";
    /** What to do about it. */
    hint: string | null;
    /** One line per invalid option. */
    details: string[];
    /** Nothing else in the batch can succeed either. */
    fatal: boolean;
    exitCode: number;
}

export function explain(err: unknown, ctx?: Pick<Context, "appUrl">): Explained {
    const result: Explained = {
        message: err instanceof Error ? err.message : String(err),
        code: null,
        requestId: null,
        requestKind: "request",
        hint: null,
        details: [],
        fatal: false,
        exitCode: 1
    };

    const app = ctx?.appUrl ?? "https://app.compressor.app";

    if (err instanceof UsageError) {
        result.hint = err.hint ?? null;
        result.exitCode = 2;
    } else if (err instanceof AuthError) {
        result.hint = "Run `cmpsr login`, or set COMPRESSOR_API_KEY.";
        result.fatal = true;
        result.exitCode = 3;
    } else if (err instanceof JobFailedError) {
        result.code = err.job.error?.code ?? "processing_failed";
        result.requestId = err.job.id;
        result.requestKind = "job";
    } else if (err instanceof ApiError) {
        result.code = err.code;
        result.requestId = err.requestId;
        result.details = err.errors.map((entry) => (entry.field ? `${entry.field}: ${entry.message}` : entry.message));

        if (err.status === 401) {
            result.message = "The API key was not accepted.";
            result.hint = "Run `cmpsr login` to connect again, or check COMPRESSOR_API_KEY.";
            result.fatal = true;
            result.exitCode = 3;
        } else if (err.status === 402) {
            result.hint = `See your usage with \`cmpsr account\`, or change plans at ${app}/billing/plans`;
            result.fatal = true;
        } else if (err.status === 403) {
            result.hint = `API access depends on your plan: ${app}/billing/plans`;
            result.fatal = true;
        } else if (err.status === 429) {
            result.hint = err.retryAfter
                ? `Try again in ${err.retryAfter} seconds, or lower --concurrency.`
                : "Try again shortly, or lower --concurrency.";
        } else if (err.status >= 500 && err.code !== "job_timeout") {
            result.hint = "This is on our side. Try again; if it keeps happening, send us the request ID.";
        }
    } else if (err instanceof NetworkError) {
        result.message = `Could not reach Compressor: ${err.message}`;
        result.code = "network_error";
    } else if (err instanceof Error && "code" in err && typeof err.code === "string") {
        // File system errors.
        const path = "path" in err && typeof err.path === "string" ? err.path : "";

        result.code = err.code;

        if (err.code === "ENOENT") {
            result.message = `${path || "The file"} does not exist.`;
        } else if (err.code === "EACCES" || err.code === "EPERM") {
            result.message = `No permission to access ${path || "the file"}.`;
        } else if (err.code === "ENOSPC") {
            result.message = "The disk is full.";
            result.fatal = true;
        }
    }

    return result;
}

/** The dim line under an error: its code and the ID to quote to support. */
export function reference(explained: Explained): string | null {
    const parts = [explained.code, explained.requestId ? `${explained.requestKind} ${explained.requestId}` : null].filter(Boolean);

    return parts.length > 0 ? parts.join(" · ") : null;
}

/** Prints an error that ends the command and returns the exit code. */
export function report(err: unknown, ctx?: Pick<Context, "appUrl">): number {
    const explained = explain(err, ctx);

    printError(explained.message);

    for (const detail of explained.details) {
        process.stderr.write(`  ${c.dim("-")} ${detail}\n`);
    }

    const ref = reference(explained);

    if (ref && !(err instanceof UsageError)) {
        process.stderr.write(`  ${c.dim(ref)}\n`);
    }

    if (explained.hint) {
        process.stderr.write(`  ${explained.hint}\n`);
    }

    if (!(err instanceof Error) || (process.env.CMPSR_DEBUG && err.stack)) {
        note(c.dim(String(err instanceof Error ? err.stack : err)));
    }

    return explained.exitCode;
}
