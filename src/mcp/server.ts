// A Model Context Protocol server over standard input and output: one JSON-RPC
// message per line. It offers tools and nothing else, which is small enough to
// speak directly, so the CLI keeps installing without dependencies.
//
// Standard output carries the protocol and only the protocol. Anything meant
// for a person goes to standard error.

import { createInterface } from "node:readline";
import type { Readable, Writable } from "node:stream";

/** Newest first. A client that asks for one of these gets it; any other gets the newest. */
export const PROTOCOL_VERSIONS = ["2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"];

export interface ToolResult {
    /** What the assistant reads. */
    text: string;
    /** The same as data, for clients that take structured results. */
    structured?: Record<string, unknown>;
    /** The tool ran but did not do what was asked. */
    isError?: boolean;
}

export interface ToolCall {
    /** Aborted when the client cancels the request or disconnects. */
    signal: AbortSignal;
    /** Tells the client how far along a long call is. Does nothing when it did not ask. */
    progress(done: number, total: number | null, message: string): void;
}

export interface Tool {
    name: string;
    title: string;
    description: string;
    inputSchema: Record<string, unknown>;
    annotations: {
        readOnlyHint?: boolean;
        destructiveHint?: boolean;
        idempotentHint?: boolean;
        openWorldHint?: boolean;
    };
    run(args: Record<string, unknown>, call: ToolCall): Promise<ToolResult>;
}

/** The arguments of a call are wrong. Reported to the assistant so it can correct itself. */
export class ToolInputError extends Error {
    constructor(message: string) {
        super(message);
        this.name = "ToolInputError";
    }
}

export interface ServerOptions {
    name: string;
    title: string;
    version: string;
    /** Told to the assistant once, when it connects. */
    instructions: string;
    tools: Tool[];
    input?: Readable;
    output?: Writable;
    log?: (line: string) => void;
}

type Id = string | number;

interface Message {
    jsonrpc?: string;
    id?: Id | null;
    method?: string;
    params?: Record<string, unknown>;
}

const PARSE_ERROR = -32700;
const INVALID_REQUEST = -32600;
const METHOD_NOT_FOUND = -32601;
const INVALID_PARAMS = -32602;

/** Serves until the input closes. */
export function serve(options: ServerOptions): Promise<void> {
    const input = options.input ?? process.stdin;
    const output = options.output ?? process.stdout;
    const log = options.log ?? ((line: string) => process.stderr.write(`${line}\n`));
    const running = new Map<Id, AbortController>();
    const tools = new Map(options.tools.map((tool) => [tool.name, tool]));

    let closed = false;

    const send = (message: Record<string, unknown>): void => {
        if (!closed) {
            output.write(`${JSON.stringify({ jsonrpc: "2.0", ...message })}\n`);
        }
    };

    const reply = (id: Id, result: Record<string, unknown>): void => send({ id, result });
    const refuse = (id: Id | null, code: number, message: string): void => send({ id, error: { code, message } });

    const call = async (id: Id, params: Record<string, unknown>): Promise<void> => {
        const tool = tools.get(String(params.name));

        if (!tool) {
            return refuse(id, INVALID_PARAMS, `Unknown tool: ${String(params.name)}`);
        }

        const args = params.arguments ?? {};

        if (typeof args !== "object" || args === null || Array.isArray(args)) {
            return refuse(id, INVALID_PARAMS, "The arguments of a tool are an object");
        }

        const controller = new AbortController();
        const token = (params._meta as { progressToken?: Id } | undefined)?.progressToken;

        running.set(id, controller);

        const toolCall: ToolCall = {
            signal: controller.signal,
            progress(done, total, message) {
                if (token !== undefined && !controller.signal.aborted) {
                    send({ method: "notifications/progress", params: { progressToken: token, progress: done, ...(total === null ? {} : { total }), message } });
                }
            }
        };

        let result: ToolResult;

        try {
            result = await tool.run(args as Record<string, unknown>, toolCall);
        } catch (err) {
            // A failed tool is a result the assistant can read and act on,
            // not a protocol error.
            if (!(err instanceof ToolInputError)) {
                log(`${tool.name} failed: ${err instanceof Error ? (err.stack ?? err.message) : String(err)}`);
            }

            result = { text: err instanceof Error ? err.message : String(err), isError: true };
        } finally {
            running.delete(id);
        }

        // A cancelled request gets no answer.
        if (controller.signal.aborted) {
            return;
        }

        reply(id, {
            content: [{ type: "text", text: result.text }],
            ...(result.structured ? { structuredContent: result.structured } : {}),
            ...(result.isError ? { isError: true } : {})
        });
    };

    const handle = (message: Message): void => {
        const { id, method } = message;
        const params = message.params ?? {};

        if (message.jsonrpc !== "2.0" || (method !== undefined && typeof method !== "string")) {
            return refuse(id ?? null, INVALID_REQUEST, "Not a JSON-RPC 2.0 message");
        }

        // A response to something we sent. We send no requests, so there is nothing to match.
        if (method === undefined) {
            return;
        }

        // Notifications carry no ID and get no answer.
        if (id === undefined || id === null) {
            if (method === "notifications/cancelled") {
                running.get(params.requestId as Id)?.abort(new Error("Cancelled"));
            }

            return;
        }

        switch (method) {
            case "initialize": {
                const asked = String(params.protocolVersion ?? "");

                return reply(id, {
                    protocolVersion: PROTOCOL_VERSIONS.includes(asked) ? asked : PROTOCOL_VERSIONS[0],
                    capabilities: { tools: { listChanged: false } },
                    serverInfo: { name: options.name, title: options.title, version: options.version },
                    instructions: options.instructions
                });
            }

            case "ping":
                return reply(id, {});

            case "tools/list":
                return reply(id, {
                    tools: options.tools.map(({ name, title, description, inputSchema, annotations }) => ({
                        name,
                        title,
                        description,
                        inputSchema,
                        annotations: { title, ...annotations }
                    }))
                });

            case "tools/call":
                void call(id, params);
                return;

            default:
                return refuse(id, METHOD_NOT_FOUND, `Method not found: ${method}`);
        }
    };

    return new Promise((resolve) => {
        const lines = createInterface({ input, crlfDelay: Infinity });

        lines.on("line", (line) => {
            if (!line.trim()) {
                return;
            }

            let message: unknown;

            try {
                message = JSON.parse(line);
            } catch {
                return refuse(null, PARSE_ERROR, "Not valid JSON");
            }

            for (const item of Array.isArray(message) ? message : [message]) {
                if (typeof item !== "object" || item === null) {
                    refuse(null, INVALID_REQUEST, "Not a JSON-RPC 2.0 message");
                } else {
                    handle(item as Message);
                }
            }
        });

        // The client went away: stop whatever is still running and leave.
        lines.on("close", () => {
            closed = true;

            for (const controller of running.values()) {
                controller.abort(new Error("Disconnected"));
            }

            resolve();
        });

        output.on("error", () => {
            closed = true;
            lines.close();
        });
    });
}
