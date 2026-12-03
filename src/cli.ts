// cmpsr: the command line for Compressor.

import { UsageError, parse, suggestion } from "./args";
import type { Flag, Flags } from "./args";
import { bundleToArgv, findProjectFile } from "./config";
import { createContext } from "./context";
import type { Context } from "./context";
import { report } from "./errors";
import { c, note, out, pad, restoreTerminal, setupTerminal } from "./ui";
import { VERSION } from "./version";
import { account, login, logout } from "./commands/auth";
import { COMPRESS_FLAGS, compress } from "./commands/compress";
import { completion } from "./commands/completion";
import { jobs } from "./commands/jobs";
import { mcp } from "./commands/mcp";
import { config, doctor, init, open, status, webhooks } from "./commands/misc";
import { watch } from "./commands/watch";

export interface Command {
    name: string;
    aliases?: string[];
    summary: string;
    usage: string[];
    flags: Flag[];
    examples?: Array<[string, string]>;
    /** Longer text shown under the usage. */
    about?: string;
    /** Takes defaults and presets from .cmpsrrc.json. */
    project?: boolean;
    group: "Files" | "Account" | "Tools";
    run(positionals: string[], flags: Flags, ctx: Context): Promise<number>;
}

export const GLOBAL_FLAGS: Flag[] = [
    { name: "api-key", type: "string", value: "<key>", group: "Global", desc: "API key for this run (default: your login, or COMPRESSOR_API_KEY)" },
    { name: "profile", type: "string", value: "<name>", group: "Global", desc: "Use another saved login, such as work or staging" },
    { name: "json", type: "boolean", group: "Global", desc: "Print machine-readable JSON" },
    { name: "quiet", short: "q", type: "boolean", group: "Global", desc: "Print errors only" },
    { name: "verbose", short: "v", type: "boolean", group: "Global", desc: "Print more detail, such as retries" },
    { name: "color", type: "boolean", group: "Global", desc: "Force colour on, or off with --no-color" },
    { name: "progress", type: "boolean", group: "Global", desc: "Spinners and progress bars; turn off with --no-progress" },
    { name: "help", short: "h", type: "boolean", group: "Global", desc: "Show help" },
    { name: "version", short: "V", type: "boolean", group: "Global", desc: "Show the version", hidden: true },
    { name: "api-url", type: "string", group: "Global", desc: "Address of the API", hidden: true },
    { name: "app-url", type: "string", group: "Global", desc: "Address of the dashboard", hidden: true }
];

const WATCH_FLAGS = COMPRESS_FLAGS.filter((flag) => !["stdout", "dry-run", "output", "filename", "idempotency-key", "fail-fast", "skip-existing"].includes(flag.name));

export const COMMANDS: Command[] = [
    {
        name: "compress",
        aliases: ["c", "optimize"],
        group: "Files",
        summary: "Compress, convert and resize files, folders and URLs",
        usage: ["cmpsr <files, folders or URLs…> [options]", "cmpsr compress <files, folders or URLs…> [options]"],
        about:
            "Results are written next to their sources as <name>.min.<ext>; originals are never\n" +
            "touched unless you pass --in-place. A result that is not smaller is not saved.",
        flags: COMPRESS_FLAGS,
        project: true,
        examples: [
            ["cmpsr photo.jpg", "writes photo.min.jpg"],
            ["cmpsr images/ -r --in-place", "a whole folder, replacing the originals"],
            ["cmpsr *.png --format webp --width 1600", "convert and resize"],
            ["cmpsr clip.mov -f mp4 --codec av1 -l ultra", "re-encode a video"],
            ["cmpsr https://example.com/hero.png -o hero.png", "from a URL"],
            ["cmpsr assets/ -r -d dist/assets --json", "into another folder, for scripts"],
            ["cat in.pdf | cmpsr --filename in.pdf > out.pdf", "in a pipe"]
        ],
        run: compress
    },
    {
        name: "watch",
        group: "Files",
        summary: "Compress files as they appear in a folder",
        usage: ["cmpsr watch [folders…] [options]"],
        about: "Takes the same options as compress. Stops with Ctrl+C.",
        flags: WATCH_FLAGS,
        project: true,
        examples: [
            ["cmpsr watch uploads/ -d optimized/", "everything dropped into uploads/"],
            ["cmpsr watch . -r --in-place --type image", "images anywhere below this folder"]
        ],
        run: watch
    },
    {
        name: "jobs",
        aliases: ["job"],
        group: "Files",
        summary: "Look up, wait for or download a job",
        usage: ["cmpsr jobs get <id>", "cmpsr jobs wait <id> [-o <path>]", "cmpsr jobs download <id> [-o <path>]"],
        flags: [
            { name: "output", short: "o", type: "string", value: "<path>", desc: "Where to save the result (a file, a folder, or - for stdout)" },
            { name: "stdout", type: "boolean", desc: "Write the result to standard output" },
            { name: "timeout", type: "number", value: "<seconds>", desc: "How long to wait for the job (default 900)" }
        ],
        examples: [["cmpsr video.mov --async", "prints a job ID"], ["cmpsr jobs wait <id> -o small.mp4", "waits and saves the result"]],
        run: jobs
    },
    {
        name: "login",
        group: "Account",
        summary: "Connect this computer to your account",
        usage: ["cmpsr login", "cmpsr login --api-key <key>", "echo $KEY | cmpsr login --with-key"],
        about:
            "Opens your browser to confirm a one-time code. An API key named after this computer is\n" +
            "created and kept in your system keychain; `cmpsr logout` deletes it again.",
        flags: [
            { name: "with-key", type: "boolean", desc: "Read an existing API key from standard input" },
            { name: "browser", type: "boolean", desc: "Open the browser; --no-browser only prints the address" },
            { name: "copy", type: "boolean", desc: "Copy the code to the clipboard; turn off with --no-copy" },
            { name: "force", type: "boolean", desc: "Log in again even when already logged in" }
        ],
        run: login
    },
    {
        name: "logout",
        group: "Account",
        summary: "Remove the saved login and delete its API key",
        usage: ["cmpsr logout"],
        flags: [{ name: "keep-key", type: "boolean", desc: "Leave the API key in your account" }],
        run: logout
    },
    {
        name: "account",
        aliases: ["whoami", "usage"],
        group: "Account",
        summary: "Show who you are logged in as and your quota",
        usage: ["cmpsr account"],
        flags: [],
        run: account
    },
    {
        name: "status",
        group: "Tools",
        summary: "Check that the API can be reached",
        usage: ["cmpsr status"],
        flags: [],
        run: status
    },
    {
        name: "doctor",
        group: "Tools",
        summary: "Check your setup: login, connection, quota",
        usage: ["cmpsr doctor"],
        flags: [],
        run: doctor
    },
    {
        name: "config",
        group: "Tools",
        summary: "Read and change settings",
        usage: ["cmpsr config [list]", "cmpsr config set <setting> <value>", "cmpsr config get|unset <setting>", "cmpsr config path"],
        flags: [],
        examples: [["cmpsr config set concurrency 8", ""], ["cmpsr config set suffix .small", ""]],
        run: config
    },
    {
        name: "init",
        group: "Tools",
        summary: "Create a .cmpsrrc.json with defaults and presets for this project",
        usage: ["cmpsr init"],
        flags: [{ name: "force", type: "boolean", desc: "Replace an existing file" }],
        run: init
    },
    {
        name: "webhooks",
        aliases: ["webhook"],
        group: "Tools",
        summary: "Verify the signature of a webhook",
        usage: ["cmpsr webhooks verify --secret <whsec_…> --signature <header> [payload file]"],
        flags: [
            { name: "secret", type: "string", value: "<secret>", desc: "Your webhook signing secret (or COMPRESSOR_WEBHOOK_SECRET)" },
            { name: "signature", type: "string", value: "<header>", desc: "The value of the Compressor-Signature header" },
            { name: "tolerance", type: "number", value: "<seconds>", desc: "Oldest accepted signature (default 300, 0 for any age)" }
        ],
        run: webhooks
    },
    {
        name: "mcp",
        group: "Tools",
        summary: "Let AI assistants use Compressor (Model Context Protocol)",
        usage: ["cmpsr mcp", "cmpsr mcp setup [claude-code|claude-desktop|cursor|vscode|windsurf|codex]", "cmpsr mcp tools"],
        about:
            "`cmpsr mcp` is the server an assistant starts; it talks over standard input and output.\n" +
            "`cmpsr mcp setup` shows how to add it. The assistant uses the account you are logged in to.",
        flags: [],
        examples: [["cmpsr mcp setup claude-code", "how to add Compressor to Claude Code"], ["cmpsr mcp tools", "what an assistant can do"]],
        run: mcp
    },
    {
        name: "open",
        group: "Tools",
        summary: "Open the dashboard or the docs in your browser",
        usage: ["cmpsr open [dashboard|keys|webhooks|storage|billing|docs|sdks]"],
        flags: [{ name: "print", type: "boolean", desc: "Print the address instead of opening it" }],
        run: open
    },
    {
        name: "completion",
        group: "Tools",
        summary: "Print a shell completion script",
        usage: ["cmpsr completion <bash|zsh|fish>"],
        about: 'Add to your shell profile, for example:  eval "$(cmpsr completion zsh)"',
        flags: [],
        run: completion
    }
];

export function findCommand(name: string): Command | undefined {
    return COMMANDS.find((command) => command.name === name || command.aliases?.includes(name));
}

// --- Help -------------------------------------------------------------------

function flagLabel(flag: Flag): string {
    const long = `--${flag.name}${flag.value ? ` ${flag.value}` : ""}`;

    return flag.short ? `-${flag.short}, ${long}` : `    ${long}`;
}

function flagLines(flags: Flag[]): string[] {
    const visible = flags.filter((flag) => !flag.hidden);
    const size = Math.min(34, Math.max(...visible.map((flag) => flagLabel(flag).length)));
    const lines: string[] = [];

    let group: string | undefined;

    for (const flag of visible) {
        if (flag.group !== group) {
            group = flag.group;
            lines.push("", c.bold(group ?? "Options"));
        }

        const label = flagLabel(flag);

        if (label.length > size) {
            lines.push(`  ${label}`, `  ${" ".repeat(size)}  ${c.dim(flag.desc)}`);
        } else {
            lines.push(`  ${pad(label, size)}  ${c.dim(flag.desc)}`);
        }
    }

    return lines;
}

function examples(list: Array<[string, string]>): string[] {
    const size = Math.max(...list.map(([command]) => command.length));

    return ["", c.bold("Examples"), ...list.map(([command, what]) => `  ${pad(command, size)}  ${what ? c.dim(`# ${what}`) : ""}`.trimEnd())];
}

export function mainHelp(): string {
    const lines = [
        `${c.bold(c.orange("cmpsr"))} ${c.dim(VERSION)}  Compress images, video, audio and documents with Compressor.`,
        "",
        c.bold("Usage"),
        "  cmpsr <files, folders or URLs…> [options]",
        "  cmpsr <command> [options]"
    ];

    const size = Math.max(...COMMANDS.map((command) => command.name.length));

    for (const group of ["Files", "Account", "Tools"] as const) {
        lines.push("", c.bold(group));

        for (const command of COMMANDS.filter((entry) => entry.group === group)) {
            lines.push(`  ${pad(command.name, size)}  ${c.dim(command.summary)}`);
        }
    }

    lines.push(
        ...examples([
            ["cmpsr login", "connect this computer, once"],
            ["cmpsr photo.jpg", "writes photo.min.jpg"],
            ["cmpsr images/ -r --format webp", "a folder, converted to WebP"],
            ["cmpsr clip.mov -f mp4 -o clip.mp4", "re-encode a video"]
        ]),
        "",
        c.dim("Run cmpsr <command> --help for the options of a command."),
        c.dim("Docs: https://compressor.app/docs/api/cli")
    );

    return lines.join("\n");
}

export function commandHelp(command: Command): string {
    const lines = [c.dim(command.summary), "", c.bold("Usage"), ...command.usage.map((line) => `  ${line}`)];

    if (command.about) {
        lines.push("", ...command.about.split("\n"));
    }

    const own = command.flags.map((flag) => ({ ...flag, group: flag.group ?? "Options" }));

    lines.push(...flagLines([...own, ...GLOBAL_FLAGS]));

    if (command.examples) {
        lines.push(...examples(command.examples));
    }

    if (command.aliases?.length) {
        lines.push("", c.dim(`Also: ${command.aliases.map((alias) => `cmpsr ${alias}`).join(", ")}`));
    }

    return lines.join("\n");
}

// --- Running ----------------------------------------------------------------

/** Flags from .cmpsrrc.json: `defaults`, then each `--preset`, each overridden by what was typed. */
function projectFlags(command: Command, spec: Flag[], typed: Flags): Flags {
    const project = findProjectFile();
    const presets = (typed.preset as string[] | undefined) ?? [];

    let flags: Flags = {};

    if (project?.defaults) {
        flags = parse(bundleToArgv(project.defaults, `${project.path}: defaults`), spec).flags;
    }

    for (const name of presets.flatMap((value) => value.split(","))) {
        const preset = project?.presets?.[name];

        if (!preset) {
            const known = Object.keys(project?.presets ?? {});

            throw new UsageError(
                `There is no preset "${name}"`,
                project
                    ? (suggestion(name, known) ?? (known.length > 0 ? `Presets in ${project.path}: ${known.join(", ")}` : `${project.path} has no presets.`))
                    : "Presets live in .cmpsrrc.json. Create one with `cmpsr init`."
            );
        }

        flags = { ...flags, ...parse(bundleToArgv(preset, `${project?.path}: preset "${name}"`), spec).flags };
    }

    if (command.name === "watch") {
        for (const name of Object.keys(flags)) {
            if (!command.flags.some((flag) => flag.name === name)) {
                delete flags[name];
            }
        }
    }

    return flags;
}

export async function main(argv: string[]): Promise<number> {
    const controller = new AbortController();

    let interrupted = false;

    const onSignal = (): void => {
        // A second Ctrl+C does not wait for anything.
        if (interrupted) {
            restoreTerminal();
            process.exit(130);
        }

        interrupted = true;
        controller.abort(new Error("Interrupted"));
    };

    process.on("SIGINT", onSignal);
    process.on("SIGTERM", onSignal);

    // `cmpsr … | head` closes the pipe early; that is not an error.
    process.stdout.on("error", (err: NodeJS.ErrnoException) => {
        if (err.code === "EPIPE") {
            process.exit(0);
        }
    });

    // Enough to draw errors correctly before the flags are parsed.
    setupTerminal({
        color: argv.includes("--no-color") ? false : argv.includes("--color") ? true : undefined,
        json: argv.includes("--json")
    });

    let ctx: Context | undefined;

    try {
        const first = argv[0];

        if (first === "help") {
            const target = argv[1] ? findCommand(argv[1]) : undefined;

            if (argv[1] && !target) {
                throw new UsageError(`Unknown command "${argv[1]}"`, suggestion(argv[1], COMMANDS.map((command) => command.name)));
            }

            out(target ? commandHelp(target) : mainHelp());

            return 0;
        }

        if (first === "version" || first === "--version" || first === "-V") {
            out(`cmpsr ${VERSION}`);

            return 0;
        }

        let command = first && !first.startsWith("-") ? findCommand(first) : undefined;
        let rest = command ? argv.slice(1) : argv;

        // Anything else is something to compress: `cmpsr photo.jpg`.
        if (!command) {
            if (argv.length === 0 && process.stdin.isTTY) {
                out(mainHelp());

                return 0;
            }

            if ((argv.length === 1 && (first === "--help" || first === "-h"))) {
                out(mainHelp());

                return 0;
            }

            command = findCommand("compress") as Command;
            rest = argv;
        }

        const spec = [...command.flags, ...GLOBAL_FLAGS];

        let parsed;

        try {
            parsed = parse(rest, spec);
        } catch (err) {
            // A mistyped command reads better than "no such file".
            if (err instanceof UsageError && !findCommand(first ?? "")) {
                err.hint ??= `See the options with: cmpsr ${command.name} --help`;
            }

            throw err;
        }

        let { flags } = parsed;
        const { positionals } = parsed;

        if (flags.help === true) {
            out(commandHelp(command));

            return 0;
        }

        if (command.project) {
            flags = { ...projectFlags(command, spec, flags), ...flags };
        }

        ctx = createContext(flags, controller.signal);

        setupTerminal({
            color: (flags.color as boolean | undefined) ?? ctx.setting<boolean>("color"),
            progress: (flags.progress as boolean | undefined) ?? ctx.setting<boolean>("progress"),
            quiet: flags.quiet === true,
            verbose: flags.verbose === true,
            json: flags.json === true
        });

        if (command.project && flags.level === undefined && ctx.setting<string>("level")) {
            flags.level = ctx.setting<string>("level");
        }

        // `cmpsr phto.jpg` where phto.jpg is really a mistyped command.
        if (command.name === "compress" && rest === argv && positionals.length === 1 && first && /^[a-z]+$/.test(first)) {
            const { existsSync } = await import("node:fs");

            if (!existsSync(first)) {
                throw new UsageError(
                    `"${first}" is not a command or a file`,
                    suggestion(first, COMMANDS.flatMap((entry) => [entry.name, ...(entry.aliases ?? [])])) ?? "Run cmpsr --help to see the commands."
                );
            }
        }

        return await command.run(positionals, flags, ctx);
    } catch (err) {
        restoreTerminal();

        if (controller.signal.aborted) {
            note("");
            note(c.dim("Cancelled."));

            return 130;
        }

        return report(err, ctx);
    } finally {
        restoreTerminal();
        process.off("SIGINT", onSignal);
        process.off("SIGTERM", onSignal);
    }
}

// Run only as the program, not when imported by the tests.
if (!process.env.VITEST) {
    main(process.argv.slice(2)).then(
        (code) => {
            // Let stdout drain before leaving, so piped output is complete.
            process.exitCode = code;

            if (process.stdin.isTTY) {
                process.stdin.pause();
            }
        },
        (err) => {
            restoreTerminal();
            console.error(err);
            process.exit(1);
        }
    );
}
