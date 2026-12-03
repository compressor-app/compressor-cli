// The HTTP side: the Compressor API (upload, fetch, jobs, account), the
// dashboard endpoints behind `cmpsr login`, and downloads.
//
// Uploads go through node:http(s) instead of fetch, because that is the only
// way to report how much of a file has been sent, and because it has no
// built-in limit on how long a response may take (a synchronous job can hold
// the connection for ten minutes).

import { randomUUID } from "node:crypto";
import { createReadStream, createWriteStream } from "node:fs";
import { rename, rm } from "node:fs/promises";
import http from "node:http";
import https from "node:https";
import { hostname } from "node:os";
import { Readable, Transform } from "node:stream";
import { pipeline } from "node:stream/promises";
import type { ReadableStream as WebReadableStream } from "node:stream/web";
import { VERSION } from "./version";

export const USER_AGENT = `cmpsr/${VERSION} node/${process.versions.node} ${process.platform}-${process.arch}`;

const RETRYABLE = new Set([408, 409, 429, 500, 502, 503]);
const MAX_RETRY_AFTER = 60;

export interface FileInfo {
    name: string;
    type: string;
    format: string;
    mime: string | null;
    size: number;
    sha1: string;
}

export interface Job {
    id: string;
    status: "enqueued" | "processing" | "completed" | "failed";
    url: string | null;
    input: FileInfo | null;
    output: FileInfo | null;
    error: { code: string; message: string } | null;
}

export interface Account {
    id: string;
    account: { id: string; max_file_size: number | null };
    key: { name: string; prefix: string };
    quota: { limit: number; used: number; remaining: number; resets_at: number | null } | null;
}

export interface FieldError {
    field: string;
    message: string;
}

/** An error response of the API or the dashboard. */
export class ApiError extends Error {
    status: number;
    code: string | null;
    requestId: string | null;
    errors: FieldError[];
    retryAfter: number | null;

    constructor(status: number, body: unknown, headers?: Headers | http.IncomingHttpHeaders) {
        const fields = (typeof body === "object" && body !== null ? body : {}) as Record<string, unknown>;

        super(typeof fields.message === "string" && fields.message ? fields.message : `HTTP ${status}`);

        this.name = "ApiError";
        this.status = status;
        this.code = typeof fields.code === "string" ? fields.code : null;
        this.requestId = typeof fields.id === "string" ? fields.id : header(headers, "x-request-id");
        this.errors = Array.isArray(fields.errors)
            ? fields.errors
                  .filter((entry): entry is Record<string, unknown> => typeof entry === "object" && entry !== null)
                  .map((entry) => ({ field: String(entry.field ?? ""), message: String(entry.message ?? "") }))
            : [];

        const retryAfter = Number(header(headers, "retry-after"));

        this.retryAfter = Number.isFinite(retryAfter) && retryAfter > 0 ? retryAfter : null;
    }
}

/** The request never got an answer: no network, DNS, refused, timed out. */
export class NetworkError extends Error {
    constructor(message: string, options?: ErrorOptions) {
        super(message, options);
        this.name = "NetworkError";
    }
}

/** The job ran and failed. */
export class JobFailedError extends Error {
    job: Job;

    constructor(job: Job) {
        super(job.error?.message || "Processing failed");
        this.name = "JobFailedError";
        this.job = job;
    }
}

function header(headers: Headers | http.IncomingHttpHeaders | undefined, name: string): string | null {
    if (!headers) {
        return null;
    }

    if (typeof (headers as Headers).get === "function") {
        return (headers as Headers).get(name);
    }

    const value = (headers as http.IncomingHttpHeaders)[name];

    return Array.isArray(value) ? (value[0] ?? null) : (value ?? null);
}

function parseBody(text: string): unknown {
    try {
        return JSON.parse(text);
    } catch {
        return text;
    }
}

function reason(err: unknown): string {
    if (!(err instanceof Error)) {
        return String(err);
    }

    const cause = err.cause as (Error & { code?: string }) | undefined;
    const code = (err as Error & { code?: string }).code ?? cause?.code;

    switch (code) {
        case "ENOTFOUND":
        case "EAI_AGAIN":
            return "the server could not be found. Check your internet connection.";
        case "ECONNREFUSED":
            return "the connection was refused.";
        case "ECONNRESET":
        case "EPIPE":
        case "UND_ERR_SOCKET":
            return "the connection was closed unexpectedly.";
        case "ETIMEDOUT":
        case "UND_ERR_CONNECT_TIMEOUT":
            return "the connection timed out.";
        case "CERT_HAS_EXPIRED":
        case "DEPTH_ZERO_SELF_SIGNED_CERT":
        case "UNABLE_TO_VERIFY_LEAF_SIGNATURE":
            return "the server's certificate could not be verified.";
        default:
            return cause?.message || err.message;
    }
}

export function sleep(ms: number, signal?: AbortSignal): Promise<void> {
    return new Promise((resolve, reject) => {
        if (signal?.aborted) {
            reject(signal.reason);
            return;
        }

        const timer = setTimeout(() => {
            signal?.removeEventListener("abort", onAbort);
            resolve();
        }, ms);

        const onAbort = (): void => {
            clearTimeout(timer);
            reject(signal?.reason);
        };

        signal?.addEventListener("abort", onAbort, { once: true });
    });
}

const backoff = (attempt: number): number => Math.min(8000, 500 * 2 ** attempt) * (0.75 + Math.random() * 0.5);

interface RawResponse {
    status: number;
    headers: Headers | http.IncomingHttpHeaders;
    body: unknown;
}

/** Runs a request, again after a failure that is worth retrying. */
async function withRetries(
    send: () => Promise<RawResponse>,
    retries: number,
    signal?: AbortSignal,
    onRetry?: (attempt: number, why: string) => void
): Promise<unknown> {
    for (let attempt = 0; ; attempt++) {
        let response: RawResponse;

        try {
            response = await send();
        } catch (err) {
            if (signal?.aborted || !(err instanceof NetworkError) || attempt >= retries) {
                throw err;
            }

            onRetry?.(attempt + 1, err.message);
            await sleep(backoff(attempt), signal);
            continue;
        }

        if (response.status >= 200 && response.status < 300) {
            return response.body;
        }

        const error = new ApiError(response.status, response.body, response.headers);

        if (attempt >= retries || !RETRYABLE.has(response.status)) {
            throw error;
        }

        let delay = backoff(attempt);

        if ((response.status === 409 || response.status === 429) && error.retryAfter !== null) {
            if (error.retryAfter > MAX_RETRY_AFTER) {
                throw error;
            }

            delay = error.retryAfter * 1000;
        }

        onRetry?.(attempt + 1, error.message);
        await sleep(delay, signal);
    }
}

export interface ClientOptions {
    apiKey: string;
    apiUrl: string;
    retries?: number;
    /** Seconds a submit may take before the CLI gives up on the connection. */
    timeout?: number;
    signal?: AbortSignal;
}

export interface SubmitHooks {
    idempotencyKey?: string;
    /** Bytes of the request body sent so far. */
    onUpload?: (sent: number, total: number) => void;
    /** The request is on its way and the API is working on the file. */
    onProcessing?: () => void;
    /** The synchronous wait ran out; the job is polled from here. */
    onPolling?: (job: Job) => void;
    onRetry?: (attempt: number, why: string) => void;
}

export class Client {
    readonly apiUrl: string;

    readonly #apiKey: string;
    readonly #retries: number;
    readonly #timeout: number;
    readonly #signal?: AbortSignal;

    constructor(options: ClientOptions) {
        this.apiUrl = options.apiUrl.replace(/\/+$/, "");
        this.#apiKey = options.apiKey;
        this.#retries = options.retries ?? 2;
        this.#timeout = (options.timeout ?? 630) * 1000;
        this.#signal = options.signal;
    }

    account(): Promise<Account> {
        return this.#json("GET", "/v1/account") as Promise<Account>;
    }

    async job(id: string): Promise<Job> {
        return normalize(await this.#json("GET", `/v1/jobs/${encodeURIComponent(id)}`));
    }

    /** Polls until the job is completed or failed. */
    async wait(id: string, onPoll?: (job: Job) => void, timeout = 900_000): Promise<Job> {
        const started = Date.now();
        let delay = 1000;

        for (;;) {
            const job = await this.job(id);

            if (job.status === "completed") {
                return job;
            }

            if (job.status === "failed") {
                throw new JobFailedError(job);
            }

            onPoll?.(job);

            if (Date.now() - started > timeout) {
                throw new NetworkError(`Job ${id} did not finish within ${Math.round(timeout / 1000)} seconds.`);
            }

            await sleep(delay, this.#signal);
            delay = Math.min(5000, delay * 1.5);
        }
    }

    /** POST /v1/fetch: the API downloads the file from a URL. */
    fetchUrl(url: string, options: Record<string, unknown>, hooks: SubmitHooks = {}): Promise<Job> {
        const body = JSON.stringify({ ...options, url });
        const key = hooks.idempotencyKey ?? randomUUID();

        hooks.onProcessing?.();

        return this.#finish(
            () =>
                withRetries(
                    () =>
                        this.#send("POST", "/v1/fetch", body, {
                            "Content-Type": "application/json",
                            "Idempotency-Key": key
                        }, this.#timeout),
                    this.#retries,
                    this.#signal,
                    hooks.onRetry
                ),
            options,
            hooks
        );
    }

    /** POST /v1/upload: sends a file from disk, or bytes already in memory. */
    upload(
        file: { path: string; size: number } | { data: Buffer },
        filename: string,
        options: Record<string, unknown>,
        hooks: SubmitHooks = {}
    ): Promise<Job> {
        const boundary = `----cmpsr-${randomUUID()}`;
        const key = hooks.idempotencyKey ?? randomUUID();
        const size = "path" in file ? file.size : file.data.length;

        // The options travel as a part with a JSON content type and no file
        // name; a part with a file name would be counted as a second file.
        const head = Buffer.from(
            (Object.keys(options).length > 0
                ? `--${boundary}\r\n` +
                  'Content-Disposition: form-data; name="data"\r\n' +
                  "Content-Type: application/json\r\n\r\n" +
                  `${JSON.stringify(options)}\r\n`
                : "") +
                `--${boundary}\r\n` +
                `Content-Disposition: form-data; name="file"; filename="${escapeQuoted(filename)}"\r\n` +
                "Content-Type: application/octet-stream\r\n\r\n"
        );

        const tail = Buffer.from(`\r\n--${boundary}--\r\n`);
        const total = head.length + size + tail.length;

        const send = (): Promise<RawResponse> =>
            new Promise((resolve, reject) => {
                const url = new URL(`${this.apiUrl}/v1/upload`);
                const transport = url.protocol === "https:" ? https : http;

                const request = transport.request(
                    url,
                    {
                        method: "POST",
                        headers: {
                            Accept: "application/json",
                            Authorization: `Bearer ${this.#apiKey}`,
                            "User-Agent": USER_AGENT,
                            "Content-Type": `multipart/form-data; boundary=${boundary}`,
                            "Content-Length": total,
                            "Idempotency-Key": key
                        },
                        signal: this.#signal
                    },
                    (response) => {
                        const chunks: Buffer[] = [];

                        response.on("data", (chunk: Buffer) => chunks.push(chunk));
                        response.on("error", (err) => reject(new NetworkError(reason(err), { cause: err })));
                        response.on("end", () => {
                            clearTimeout(timer);
                            resolve({
                                status: response.statusCode ?? 0,
                                headers: response.headers,
                                body: parseBody(Buffer.concat(chunks).toString("utf8"))
                            });
                        });
                    }
                );

                const timer = setTimeout(() => {
                    request.destroy(
                        new NetworkError(`no answer within ${Math.round(this.#timeout / 1000)} seconds.`)
                    );
                }, this.#timeout);

                request.on("error", (err) => {
                    clearTimeout(timer);

                    if (this.#signal?.aborted) {
                        reject(this.#signal.reason ?? err);
                    } else {
                        reject(err instanceof NetworkError ? err : new NetworkError(reason(err), { cause: err }));
                    }
                });

                let sent = 0;

                const count = new Transform({
                    transform(chunk: Buffer, _encoding, callback) {
                        sent += chunk.length;
                        hooks.onUpload?.(Math.min(sent, size), size);
                        callback(null, chunk);
                    }
                });

                const source = "path" in file ? createReadStream(file.path) : Readable.from([file.data]);

                request.write(head);
                hooks.onUpload?.(0, size);

                pipeline(source, count, async function* (stream) {
                    yield* stream;
                    yield tail;
                }, request)
                    .then(() => hooks.onProcessing?.())
                    .catch((err: unknown) => {
                        clearTimeout(timer);
                        request.destroy();
                        reject(
                            this.#signal?.aborted
                                ? (this.#signal.reason ?? err)
                                : err instanceof NetworkError
                                  ? err
                                  : new NetworkError(reason(err), { cause: err })
                        );
                    });
            });

        return this.#finish(() => withRetries(send, this.#retries, this.#signal, hooks.onRetry), options, hooks);
    }

    /** Turns the answer to a submit into a finished job, polling if needed. */
    async #finish(submit: () => Promise<unknown>, options: Record<string, unknown>, hooks: SubmitHooks): Promise<Job> {
        const detached = options.async === true || options.webhook !== undefined;

        let data: unknown;

        try {
            data = await submit();
        } catch (err) {
            // The synchronous wait ran out but the job goes on: the ID of the
            // error is the ID of the job.
            if (!detached && err instanceof ApiError && err.status === 504 && err.code === "job_timeout" && err.requestId) {
                const pending = normalize({ id: err.requestId, status: "processing" });

                hooks.onPolling?.(pending);

                return this.wait(pending.id);
            }

            throw err;
        }

        const job = normalize(data);

        if (detached || job.status === "completed") {
            return job;
        }

        if (job.status === "failed") {
            throw new JobFailedError(job);
        }

        hooks.onPolling?.(job);

        return this.wait(job.id);
    }

    #json(method: "GET" | "POST", path: string): Promise<unknown> {
        return withRetries(() => this.#send(method, path, undefined, {}, 30_000), this.#retries, this.#signal);
    }

    async #send(
        method: string,
        path: string,
        body: string | undefined,
        headers: Record<string, string>,
        timeout: number
    ): Promise<RawResponse> {
        return request(`${this.apiUrl}${path}`, {
            method,
            body,
            timeout,
            signal: this.#signal,
            headers: { Authorization: `Bearer ${this.#apiKey}`, ...headers },
            long: timeout > 60_000
        });
    }
}

function normalize(data: unknown): Job {
    const job = (typeof data === "object" && data !== null ? data : {}) as Partial<Job>;

    return {
        id: String(job.id ?? ""),
        // A synchronous result has no status: it is a finished job.
        status: job.status ?? "completed",
        url: job.url ?? null,
        input: job.input ?? null,
        output: job.output ?? null,
        error: job.error ?? null
    };
}

// The escaping browsers use for names in multipart/form-data.
function escapeQuoted(value: string): string {
    return value.replace(/\r/g, "%0D").replace(/\n/g, "%0A").replace(/"/g, "%22");
}

// --- fetch with a timeout ---------------------------------------------------

// Node's fetch gives up when no response headers arrive for 300 seconds. A
// synchronous /v1/fetch can take longer, so long requests use an agent
// without that limit. Node does not export the class; it is taken from the
// global dispatcher.
let longDispatcher: object | null | undefined;

function dispatcherForLongRequests(): object | null {
    if (longDispatcher !== undefined) {
        return longDispatcher;
    }

    longDispatcher = null;

    try {
        const current = (globalThis as Record<symbol, unknown>)[Symbol.for("undici.globalDispatcher.1")];
        const Agent = (current as { constructor?: unknown } | undefined)?.constructor;

        if (typeof Agent === "function" && Agent.name === "Agent") {
            longDispatcher = new (Agent as new (options: object) => object)({ headersTimeout: 0, bodyTimeout: 0 });
        }
    } catch {
        longDispatcher = null;
    }

    return longDispatcher;
}

interface RequestInitLike {
    method?: string;
    body?: string;
    headers?: Record<string, string>;
    timeout?: number;
    signal?: AbortSignal;
    long?: boolean;
}

export async function request(url: string, init: RequestInitLike = {}): Promise<RawResponse> {
    const timeout = init.timeout ?? 30_000;
    const controller = new AbortController();
    const onAbort = (): void => controller.abort(init.signal?.reason);

    let timedOut = false;

    const timer = setTimeout(() => {
        timedOut = true;
        controller.abort();
    }, timeout);

    init.signal?.addEventListener("abort", onAbort, { once: true });

    try {
        const options: Record<string, unknown> = {
            method: init.method ?? "GET",
            body: init.body,
            signal: controller.signal,
            headers: { Accept: "application/json", "User-Agent": USER_AGENT, ...init.headers }
        };

        const dispatcher = init.long ? dispatcherForLongRequests() : null;

        if (dispatcher) {
            options.dispatcher = dispatcher;
        }

        const response = await fetch(url, options as RequestInit);
        const text = await response.text();

        return { status: response.status, headers: response.headers, body: parseBody(text) };
    } catch (err) {
        if (init.signal?.aborted) {
            throw init.signal.reason ?? err;
        }

        if (timedOut) {
            throw new NetworkError(`no answer within ${Math.round(timeout / 1000)} seconds.`, { cause: err });
        }

        throw new NetworkError(reason(err), { cause: err });
    } finally {
        clearTimeout(timer);
        init.signal?.removeEventListener("abort", onAbort);
    }
}

/** A request that must answer 2xx with JSON. */
export async function requestJson(url: string, init: RequestInitLike = {}): Promise<Record<string, unknown>> {
    const response = await request(url, init);

    if (response.status < 200 || response.status >= 300) {
        throw new ApiError(response.status, response.body, response.headers);
    }

    return (typeof response.body === "object" && response.body !== null ? response.body : {}) as Record<
        string,
        unknown
    >;
}

// --- Downloads --------------------------------------------------------------

/**
 * Streams a result to disk. It is written next to its destination under a
 * temporary name and renamed at the end, so an interrupted download never
 * leaves a broken file where a good one was expected.
 */
export async function download(
    url: string,
    path: string,
    onProgress?: (received: number, total: number | null) => void,
    signal?: AbortSignal
): Promise<number> {
    const temporary = `${path}.${process.pid}.${Date.now()}.part`;

    try {
        const received = await pipeBody(url, createWriteStream(temporary), onProgress, signal);

        await rename(temporary, path);

        return received;
    } catch (err) {
        await rm(temporary, { force: true });
        throw err;
    }
}

/** Streams a result to any writable, such as standard output. */
export async function pipeBody(
    url: string,
    target: NodeJS.WritableStream,
    onProgress?: (received: number, total: number | null) => void,
    signal?: AbortSignal
): Promise<number> {
    let response: Response;

    try {
        // The URL is a signed storage link, so the API key is not sent.
        response = await fetch(url, { signal, headers: { "User-Agent": USER_AGENT } });
    } catch (err) {
        if (signal?.aborted) {
            throw signal.reason ?? err;
        }

        throw new NetworkError(`the download failed: ${reason(err)}`, { cause: err });
    }

    if (!response.ok) {
        throw new ApiError(response.status, parseBody(await response.text().catch(() => "")), response.headers);
    }

    const length = Number(response.headers.get("content-length"));
    const total = Number.isFinite(length) && length > 0 ? length : null;

    let received = 0;

    const count = new Transform({
        transform(chunk: Buffer, _encoding, callback) {
            received += chunk.length;
            onProgress?.(received, total);
            callback(null, chunk);
        }
    });

    try {
        if (response.body) {
            await pipeline(Readable.fromWeb(response.body as WebReadableStream), count, target, {
                end: target !== process.stdout
            });
        }
    } catch (err) {
        if (signal?.aborted) {
            throw signal.reason ?? err;
        }

        throw new NetworkError(`the download failed: ${reason(err)}`, { cause: err });
    }

    return received;
}

// --- Dashboard: `cmpsr login` -----------------------------------------------

export interface DeviceLogin {
    device_code: string;
    user_code: string;
    verification_uri: string;
    expires_in: number;
    interval: number;
}

export interface DeviceToken {
    api_key: string;
    key: { name: string; prefix: string };
    account: { id: string };
    user: { email: string };
}

export function deviceName(): string {
    return hostname().replace(/\.(local|lan|home)$/i, "").slice(0, 64) || "unknown";
}

export async function startDeviceLogin(appUrl: string): Promise<DeviceLogin> {
    const data = await requestJson(`${appUrl}/cli/login`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name: deviceName(), client: `cmpsr/${VERSION}` })
    });

    return data as unknown as DeviceLogin;
}

/** Asks whether the request was confirmed. `null` while it is still pending. */
export async function pollDeviceLogin(appUrl: string, deviceCode: string): Promise<DeviceToken | null> {
    const response = await request(`${appUrl}/cli/token`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ device_code: deviceCode })
    });

    if (response.status >= 200 && response.status < 300) {
        return response.body as DeviceToken;
    }

    const error = new ApiError(response.status, response.body, response.headers);

    if (error.code === "authorization_pending" || error.code === "slow_down") {
        return null;
    }

    throw error;
}

/** Deletes the key it is called with. */
export async function revokeKey(appUrl: string, apiKey: string): Promise<void> {
    await requestJson(`${appUrl}/cli/token`, {
        method: "DELETE",
        headers: { Authorization: `Bearer ${apiKey}` }
    });
}
