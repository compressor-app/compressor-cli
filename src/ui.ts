// Everything that is drawn in the terminal: colour, symbols, the spinner,
// progress bars and the live region that redraws while files are processed.
//
// Results go to stdout, everything else (progress, notes, errors) to stderr,
// so `cmpsr … --json | jq` and `cmpsr … > file` stay clean.

import { WriteStream } from "node:tty";

export interface Terminal {
    /** Colour and symbols are allowed. */
    color: boolean;
    /** stderr is a terminal: spinners and redrawn lines are allowed. */
    live: boolean;
    /** Only errors are printed. */
    quiet: boolean;
    verbose: boolean;
    /** Machine-readable output on stdout; nothing decorative anywhere. */
    json: boolean;
    unicode: boolean;
}

export const term: Terminal = {
    color: false,
    live: false,
    quiet: false,
    verbose: false,
    json: false,
    unicode: true
};

export interface TerminalFlags {
    color?: boolean;
    progress?: boolean;
    quiet?: boolean;
    verbose?: boolean;
    json?: boolean;
}

export function setupTerminal(flags: TerminalFlags, env: NodeJS.ProcessEnv = process.env): void {
    const tty = Boolean(process.stderr.isTTY);
    const dumb = env.TERM === "dumb";
    const ci = Boolean(env.CI);

    let color = tty && !dumb;

    // https://no-color.org and https://force-color.org
    if (env.NO_COLOR !== undefined && env.NO_COLOR !== "") {
        color = false;
    } else if (env.FORCE_COLOR !== undefined && env.FORCE_COLOR !== "0" && env.FORCE_COLOR !== "") {
        color = true;
    }

    if (flags.color !== undefined) {
        color = flags.color;
    }

    term.json = Boolean(flags.json);
    term.quiet = Boolean(flags.quiet);
    term.verbose = Boolean(flags.verbose) && !term.quiet;
    term.color = color;
    term.live = tty && !dumb && !ci && !term.quiet && flags.progress !== false;
    term.unicode = process.platform !== "win32" || Boolean(env.WT_SESSION) || env.TERM_PROGRAM === "vscode";
}

// --- Colour -----------------------------------------------------------------

const paint = (open: number, close: number) => (text: string | number): string =>
    term.color ? `\u001b[${open}m${text}\u001b[${close}m` : String(text);

export const c = {
    bold: paint(1, 22),
    dim: paint(2, 22),
    red: paint(31, 39),
    green: paint(32, 39),
    yellow: paint(33, 39),
    cyan: paint(36, 39),
    orange: (text: string | number): string => (term.color ? `\u001b[38;5;208m${text}\u001b[39m` : String(text)),
    underline: paint(4, 24)
};

const ANSI = /\u001b\[[0-9;]*m/g;

export const stripAnsi = (text: string): string => text.replace(ANSI, "");
export const width = (text: string): number => [...stripAnsi(text)].length;

export function pad(text: string, size: number, align: "left" | "right" = "left"): string {
    const gap = " ".repeat(Math.max(0, size - width(text)));

    return align === "left" ? text + gap : gap + text;
}

/** Shortens the middle of a long name: `a-very-long…name.jpg`. */
export function truncate(text: string, size: number): string {
    const chars = [...text];

    if (chars.length <= size) {
        return text;
    }

    if (size < 6) {
        return chars.slice(0, size).join("");
    }

    const tail = Math.min(12, Math.floor(size / 3));
    const head = size - tail - 1;

    return `${chars.slice(0, head).join("")}…${chars.slice(-tail).join("")}`;
}

export const sym = {
    get ok(): string {
        return c.green(term.unicode ? "✔" : "ok");
    },
    get fail(): string {
        return c.red(term.unicode ? "✖" : "x");
    },
    get warn(): string {
        return c.yellow(term.unicode ? "▲" : "!");
    },
    get info(): string {
        return c.cyan(term.unicode ? "●" : "*");
    },
    get skip(): string {
        return c.dim(term.unicode ? "–" : "-");
    },
    get arrow(): string {
        return c.dim(term.unicode ? "→" : "->");
    },
    get dot(): string {
        return c.dim(term.unicode ? "·" : "|");
    }
};

// --- Plain output -----------------------------------------------------------

/** A result line, on stdout. */
export function out(line = ""): void {
    live.above(line, process.stdout);
}

/** A note for the person at the keyboard, on stderr. Silent with --quiet and --json. */
export function note(line = ""): void {
    if (!term.quiet && !term.json) {
        live.above(line, process.stderr);
    }
}

/** Shown only with --verbose. */
export function debug(line: string): void {
    if (term.verbose) {
        live.above(c.dim(line), process.stderr);
    }
}

export function warn(line: string): void {
    if (!term.quiet) {
        live.above(`${sym.warn} ${line}`, process.stderr);
    }
}

/** Errors are always printed. */
export function error(line: string): void {
    live.above(`${sym.fail} ${line}`, process.stderr);
}

// --- Formatting -------------------------------------------------------------

export function bytes(value: number): string {
    if (!Number.isFinite(value)) {
        return "?";
    }

    const units = ["B", "kB", "MB", "GB", "TB"];
    let size = Math.abs(value);
    let unit = 0;

    while (size >= 1000 && unit < units.length - 1) {
        size /= 1000;
        unit++;
    }

    const digits = unit === 0 || size >= 100 ? 0 : size >= 10 ? 1 : 2;

    return `${value < 0 ? "-" : ""}${size.toFixed(digits)} ${units[unit]}`;
}

export function duration(ms: number): string {
    if (ms < 1000) {
        return `${Math.round(ms)}ms`;
    }

    const seconds = ms / 1000;

    if (seconds < 60) {
        return `${seconds.toFixed(1)}s`;
    }

    const minutes = Math.floor(seconds / 60);

    return `${minutes}m ${Math.round(seconds - minutes * 60)}s`;
}

/** `-66.2%` for a saving, `+4.0%` when the output is larger. */
export function percent(input: number, output: number): string {
    if (input <= 0) {
        return "0%";
    }

    const change = ((output - input) / input) * 100;
    const text = `${change > 0 ? "+" : change < 0 ? "-" : ""}${Math.abs(change).toFixed(1)}%`;

    return change < 0 ? c.green(text) : change > 0 ? c.yellow(text) : c.dim(text);
}

export function bar(fraction: number, size = 16): string {
    const clamped = Math.max(0, Math.min(1, fraction));
    const filled = Math.round(clamped * size);

    if (!term.unicode) {
        return `[${"#".repeat(filled)}${"-".repeat(size - filled)}]`;
    }

    return c.orange("━".repeat(filled)) + c.dim("━".repeat(size - filled));
}

export interface Column {
    title: string;
    align?: "left" | "right";
}

export function table(columns: Column[], rows: string[][]): string[] {
    const sizes = columns.map((column, index) =>
        Math.max(width(column.title), ...rows.map((row) => width(row[index] ?? "")))
    );

    const line = (cells: string[]): string =>
        cells
            .map((cell, index) => pad(cell, sizes[index] ?? 0, columns[index]?.align))
            .join("  ")
            .trimEnd();

    return [line(columns.map((column) => c.dim(column.title))), ...rows.map(line)];
}

/** Key/value pairs with the keys aligned. */
export function fields(pairs: Array<[string, string]>): string[] {
    const size = Math.max(...pairs.map(([key]) => key.length));

    return pairs.map(([key, value]) => `${c.dim(pad(key, size))}  ${value}`);
}

// --- The live region --------------------------------------------------------

const FRAMES = ["⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"];
const ASCII_FRAMES = ["-", "\\", "|", "/"];

type Row = () => string;

/**
 * A block of lines at the bottom of the terminal that is redrawn in place:
 * one per file in flight plus an optional footer. Finished lines are printed
 * above it and scroll away like normal output.
 */
class LiveRegion {
    #rows = new Map<symbol, Row>();
    #footer: Row | null = null;
    #drawn = 0;
    #timer: NodeJS.Timeout | null = null;
    #frame = 0;
    #cursorHidden = false;

    get frame(): string {
        const frames = term.unicode ? FRAMES : ASCII_FRAMES;

        return c.orange(frames[this.#frame % frames.length] ?? "");
    }

    add(row: Row): symbol {
        const id = Symbol("row");

        this.#rows.set(id, row);
        this.#start();

        return id;
    }

    remove(id: symbol): void {
        this.#rows.delete(id);

        if (this.#rows.size === 0 && !this.#footer) {
            this.stop();
        } else {
            this.#draw();
        }
    }

    footer(row: Row | null): void {
        this.#footer = row;

        if (row) {
            this.#start();
        } else if (this.#rows.size === 0) {
            this.stop();
        }
    }

    /** Prints a permanent line above the region. */
    above(line: string, stream: NodeJS.WriteStream): void {
        if (!this.#timer) {
            stream.write(`${line}\n`);
            return;
        }

        this.#clear();
        stream.write(`${line}\n`);
        this.#draw();
    }

    stop(): void {
        if (this.#timer) {
            clearInterval(this.#timer);
            this.#timer = null;
        }

        this.#clear();
        this.#rows.clear();
        this.#footer = null;

        if (this.#cursorHidden) {
            process.stderr.write("\u001b[?25h");
            this.#cursorHidden = false;
        }
    }

    #start(): void {
        if (!term.live || this.#timer) {
            return;
        }

        process.stderr.write("\u001b[?25l");
        this.#cursorHidden = true;

        this.#timer = setInterval(() => {
            this.#frame++;
            this.#draw();
        }, 80);

        this.#timer.unref();
        this.#draw();
    }

    #clear(): void {
        if (this.#drawn > 0) {
            process.stderr.write(`\u001b[${this.#drawn}A\u001b[0J`);
            this.#drawn = 0;
        } else if (this.#timer) {
            process.stderr.write("\r\u001b[0J");
        }
    }

    #draw(): void {
        if (!this.#timer) {
            return;
        }

        const columns = (process.stderr as WriteStream).columns || 80;
        const rows = (process.stderr as WriteStream).rows || 24;
        const lines: string[] = [];

        // Never taller than the window: the rest is summed up in one line.
        const room = Math.max(1, rows - 4);
        const all = [...this.#rows.values()];

        for (const row of all.slice(0, room)) {
            lines.push(row());
        }

        if (all.length > room) {
            lines.push(c.dim(`  … and ${all.length - room} more`));
        }

        if (this.#footer) {
            lines.push(this.#footer());
        }

        this.#clear();

        if (lines.length === 0) {
            return;
        }

        // A wrapped line would break the cursor arithmetic, so lines are cut.
        const text = lines.map((line) => cut(line, columns - 1)).join("\n");

        process.stderr.write(`${text}\n`);
        this.#drawn = lines.length;
    }
}

/** Cuts a line that may contain colour codes to a visible width. */
function cut(line: string, size: number): string {
    if (width(line) <= size) {
        return line;
    }

    let visible = 0;
    let result = "";

    for (const part of line.split(/(\u001b\[[0-9;]*m)/)) {
        if (part.startsWith("\u001b[")) {
            result += part;
            continue;
        }

        for (const char of part) {
            if (visible >= size - 1) {
                return `${result}…\u001b[0m`;
            }

            result += char;
            visible++;
        }
    }

    return result;
}

export const live = new LiveRegion();

/** Restores the cursor if the process is interrupted while the region is up. */
export function restoreTerminal(): void {
    live.stop();
}

export interface Spinner {
    update(text: string): void;
    succeed(text?: string): void;
    fail(text?: string): void;
    stop(): void;
}

/** One spinning line. Without a terminal it prints the text once and the outcome. */
export function spinner(text: string): Spinner {
    let current = text;
    let id: symbol | null = null;

    if (term.live && !term.json) {
        id = live.add(() => `${live.frame} ${current}`);
    } else {
        debug(text);
    }

    const end = (line: string | null): void => {
        if (id) {
            live.remove(id);
            id = null;
        }

        if (line !== null && !term.json && !term.quiet) {
            process.stderr.write(`${line}\n`);
        }
    };

    return {
        update(next) {
            current = next;
        },
        succeed(next) {
            end(`${sym.ok} ${next ?? current}`);
        },
        fail(next) {
            end(next === undefined ? null : `${sym.fail} ${next}`);
        },
        stop() {
            end(null);
        }
    };
}

/** Waits for Enter. Resolves at once when stdin is not a terminal. */
export function waitForEnter(): Promise<void> {
    if (!process.stdin.isTTY) {
        return Promise.resolve();
    }

    return new Promise((resolve) => {
        const done = (): void => {
            process.stdin.off("data", done);
            process.stdin.pause();
            resolve();
        };

        process.stdin.resume();
        process.stdin.once("data", done);
    });
}

/** Asks a yes/no question. Returns the default when there is nobody to ask. */
export async function confirm(question: string, fallback = false): Promise<boolean> {
    if (!process.stdin.isTTY || !process.stderr.isTTY) {
        return fallback;
    }

    process.stderr.write(`${question} ${c.dim(fallback ? "[Y/n]" : "[y/N]")} `);

    const answer = await new Promise<string>((resolve) => {
        process.stdin.resume();
        process.stdin.once("data", (data) => {
            process.stdin.pause();
            resolve(String(data).trim().toLowerCase());
        });
    });

    return answer === "" ? fallback : answer === "y" || answer === "yes";
}
