// cmpsr completion: scripts that complete commands and options in the shell.

import { UsageError } from "../args";
import type { Flag } from "../args";

interface CommandInfo {
    name: string;
    summary: string;
    flags: Flag[];
}

// The command table lives in cli.ts, which imports this file; it is read
// when the command runs, not when the module loads.
async function table(): Promise<{ commands: CommandInfo[]; globals: Flag[] }> {
    const { COMMANDS, GLOBAL_FLAGS } = await import("../cli");

    return { commands: COMMANDS, globals: GLOBAL_FLAGS.filter((flag) => !flag.hidden) };
}

const names = (flags: Flag[]): string => flags.filter((flag) => !flag.hidden).map((flag) => `--${flag.name}`).join(" ");

function bash(commands: CommandInfo[], globals: Flag[]): string {
    const cases = commands.map((command) => `        ${command.name}) options="${names(command.flags)}" ;;`).join("\n");

    return `# cmpsr completion for bash
_cmpsr() {
    local current="\${COMP_WORDS[COMP_CWORD]}"
    local command="\${COMP_WORDS[1]}"
    local commands="${commands.map((command) => command.name).join(" ")}"
    local globals="${names(globals)}"
    local options=""

    case "$command" in
${cases}
        *) options="${names(commands[0]?.flags ?? [])}" ;;
    esac

    if [[ "$current" == -* ]]; then
        COMPREPLY=($(compgen -W "$options $globals" -- "$current"))
    elif [[ $COMP_CWORD -eq 1 ]]; then
        COMPREPLY=($(compgen -W "$commands" -- "$current") $(compgen -f -- "$current"))
    else
        COMPREPLY=($(compgen -f -- "$current"))
    fi
}

complete -o filenames -F _cmpsr cmpsr
`;
}

const zshEscape = (text: string): string => text.replace(/'/g, "'\\''").replace(/[[\]:]/g, "\\$&");

function zsh(commands: CommandInfo[], globals: Flag[]): string {
    const option = (flag: Flag): string => `'--${flag.name}[${zshEscape(flag.desc)}]${flag.type === "boolean" ? "" : flag.choices ? `:value:(${flag.choices.join(" ")})` : ":value:_files"}'`;

    const cases = commands
        .map((command) => `        ${command.name})\n            _arguments -s ${[...command.flags, ...globals].filter((flag) => !flag.hidden).map(option).join(" \\\n                ")} '*:file:_files'\n            ;;`)
        .join("\n");

    return `#compdef cmpsr
# cmpsr completion for zsh

_cmpsr() {
    local -a commands
    commands=(
${commands.map((command) => `        '${command.name}:${zshEscape(command.summary)}'`).join("\n")}
    )

    if (( CURRENT == 2 )) && [[ "\${words[2]}" != -* ]]; then
        _describe -t commands 'command' commands
        _files
        return
    fi

    case "\${words[2]}" in
${cases}
        *)
            _arguments -s ${[...(commands[0]?.flags ?? []), ...globals].filter((flag) => !flag.hidden).map(option).join(" \\\n                ")} '*:file:_files'
            ;;
    esac
}

if [[ "\${zsh_eval_context[-1]}" == "loadautofunc" ]]; then
    _cmpsr "$@"
else
    compdef _cmpsr cmpsr
fi
`;
}

function fish(commands: CommandInfo[], globals: Flag[]): string {
    const quote = (text: string): string => `'${text.replace(/\\/g, "\\\\").replace(/'/g, "\\'")}'`;
    const list = commands.map((command) => command.name).join(" ");
    const lines = ["# cmpsr completion for fish"];

    for (const command of commands) {
        lines.push(`complete -c cmpsr -n "not __fish_seen_subcommand_from ${list}" -a ${command.name} -d ${quote(command.summary)}`);
    }

    const flagLine = (flag: Flag, condition: string): string =>
        `complete -c cmpsr ${condition} -l ${flag.name}${flag.short ? ` -s ${flag.short}` : ""}${flag.type === "boolean" ? "" : " -r"}${flag.choices ? ` -a ${quote(flag.choices.join(" "))}` : ""} -d ${quote(flag.desc)}`;

    for (const flag of globals) {
        lines.push(flagLine(flag, ""));
    }

    for (const command of commands) {
        for (const flag of command.flags.filter((entry) => !entry.hidden)) {
            lines.push(flagLine(flag, `-n "__fish_seen_subcommand_from ${command.name}"`));
        }
    }

    // Without a command, the options of compress apply.
    for (const flag of (commands[0]?.flags ?? []).filter((entry) => !entry.hidden)) {
        lines.push(flagLine(flag, `-n "not __fish_seen_subcommand_from ${list}"`));
    }

    return `${lines.join("\n")}\n`;
}

export async function completion(positionals: string[]): Promise<number> {
    const shell = positionals[0] ?? (process.env.SHELL ?? "").split("/").pop();
    const { commands, globals } = await table();

    switch (shell) {
        case "bash":
            process.stdout.write(bash(commands, globals));
            return 0;
        case "zsh":
            process.stdout.write(zsh(commands, globals));
            return 0;
        case "fish":
            process.stdout.write(fish(commands, globals));
            return 0;
        default:
            throw new UsageError("Usage: cmpsr completion <bash|zsh|fish>");
    }
}
