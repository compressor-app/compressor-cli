// cmpsr mcp: lets AI assistants use Compressor through the Model Context
// Protocol. `cmpsr mcp` is what an assistant starts; `cmpsr mcp setup` tells a
// person how to add it.

import { UsageError, suggestion } from "../args";
import type { Flags } from "../args";
import type { Context } from "../context";
import { serve } from "../mcp/server";
import { INSTRUCTIONS, TOOLS } from "../mcp/tools";
import { c, note, out, term } from "../ui";
import { VERSION } from "../version";

const COMMAND = "npx";
const ARGS = ["-y", "@compressor-app/cli", "mcp"];

const json = (value: unknown): string => JSON.stringify(value, null, 2);

interface Client {
    name: string;
    title: string;
    /** Lines shown under the title. `$` starts a command, anything else is text. */
    steps(): string[];
}

const mcpServers = (): string => json({ mcpServers: { compressor: { command: COMMAND, args: ARGS } } });

const CLIENTS: Client[] = [
    {
        name: "claude-code",
        title: "Claude Code",
        steps: () => ["Run:", `$ claude mcp add compressor -- ${COMMAND} ${ARGS.join(" ")}`]
    },
    {
        name: "claude-desktop",
        title: "Claude Desktop",
        steps: () => ["Open Settings, then Developer, then Edit Config, and add:", mcpServers(), "Restart Claude Desktop."]
    },
    {
        name: "cursor",
        title: "Cursor",
        steps: () => ["Add to ~/.cursor/mcp.json (or .cursor/mcp.json in a project):", mcpServers()]
    },
    {
        name: "vscode",
        title: "VS Code",
        steps: () => ["Add to .vscode/mcp.json:", json({ servers: { compressor: { command: COMMAND, args: ARGS } } })]
    },
    {
        name: "windsurf",
        title: "Windsurf",
        steps: () => ["Add to ~/.codeium/windsurf/mcp_config.json:", mcpServers()]
    },
    {
        name: "codex",
        title: "Codex",
        steps: () => ["Add to ~/.codex/config.toml:", `[mcp_servers.compressor]\ncommand = "${COMMAND}"\nargs = ${JSON.stringify(ARGS)}`]
    }
];

function setup(name: string | undefined, ctx: Context): number {
    const chosen = name ? CLIENTS.filter((client) => client.name === name.toLowerCase()) : CLIENTS;

    if (chosen.length === 0) {
        throw new UsageError(`"${name}" is not an assistant cmpsr knows`, suggestion(name ?? "", CLIENTS.map((client) => client.name)) ?? `Known: ${CLIENTS.map((client) => client.name).join(", ")}`);
    }

    if (term.json) {
        process.stdout.write(`${json({ command: COMMAND, args: ARGS, logged_in: ctx.key() !== null })}\n`);

        return 0;
    }

    if (!name) {
        out(`Any assistant that speaks MCP can use Compressor. It starts this command: ${c.bold(`${COMMAND} ${ARGS.join(" ")}`)}`);
    }

    for (const client of chosen) {
        out("");
        out(c.bold(client.title));

        for (const step of client.steps()) {
            for (const line of step.split("\n")) {
                out(line.startsWith("$ ") ? `  ${c.cyan(line.slice(2))}` : step.includes("\n") || /^[{[]/.test(step) ? `  ${line}` : c.dim(line));
            }
        }
    }

    out("");

    if (ctx.key()) {
        out(c.dim("The assistant uses the account this computer is logged in to. Check it with: cmpsr account"));
    } else {
        out(`${c.yellow("You are not logged in yet.")} Run ${c.bold("cmpsr login")} first; the assistant uses that login.`);
    }

    out(c.dim('Where a login is not possible, add "env": { "COMPRESSOR_API_KEY": "…" } next to "args".'));

    return 0;
}

export async function mcp(positionals: string[], flags: Flags, ctx: Context): Promise<number> {
    const [action, target] = positionals;

    if (action === "setup" || action === "install") {
        return setup(target, ctx);
    }

    if (action === "tools") {
        if (term.json) {
            process.stdout.write(`${json(TOOLS.map(({ name, title, description, inputSchema }) => ({ name, title, description, inputSchema })))}\n`);
        } else {
            for (const tool of TOOLS) {
                out(`${c.bold(tool.name)}  ${c.dim(tool.title)}`);
            }
        }

        return 0;
    }

    if (action !== undefined && action !== "serve") {
        throw new UsageError(`Unknown: cmpsr mcp ${action}`, "Use `cmpsr mcp` to serve, or `cmpsr mcp setup` to see how to add it to an assistant.");
    }

    // Started by hand in a terminal: explain instead of waiting silently for JSON.
    if (process.stdin.isTTY && action !== "serve") {
        out("This command is started by an AI assistant, not typed by hand.");
        out(`Run ${c.bold("cmpsr mcp setup")} to see how to add Compressor to Claude, Cursor and others.`);

        return 0;
    }

    // From here on, standard output belongs to the protocol.
    term.json = true;
    term.quiet = true;
    term.live = false;

    if (flags.verbose === true) {
        note(`cmpsr ${VERSION} MCP server ready (${ctx.key() ? `key from ${ctx.key()?.source}` : "not logged in"})`);
    }

    await serve({
        name: "compressor",
        title: "Compressor",
        version: VERSION,
        instructions: INSTRUCTIONS,
        tools: TOOLS,
        log: (line) => note(line)
    });

    return 0;
}
