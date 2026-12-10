package cli

// cmpsr completion: scripts that complete commands and options in the shell.

import (
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"
)

func visibleFlags(flags []Flag) []Flag {
	visible := []Flag{}

	for _, flag := range flags {
		if !flag.Hidden {
			visible = append(visible, flag)
		}
	}

	return visible
}

func flagNames(flags []Flag) string {
	names := []string{}

	for _, flag := range visibleFlags(flags) {
		names = append(names, "--"+flag.Name)
	}

	return strings.Join(names, " ")
}

func bashCompletion(globals []Flag) string {
	cases := []string{}

	for _, command := range commands {
		cases = append(cases, fmt.Sprintf("        %s) options=\"%s\" ;;", command.Name, flagNames(command.Flags)))
	}

	return fmt.Sprintf(`# cmpsr completion for bash
_cmpsr() {
    local current="${COMP_WORDS[COMP_CWORD]}"
    local command="${COMP_WORDS[1]}"
    local commands="%s"
    local globals="%s"
    local options=""

    case "$command" in
%s
        *) options="%s" ;;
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
`, strings.Join(commandNames(false), " "), flagNames(globals), strings.Join(cases, "\n"), flagNames(commands[0].Flags))
}

var zshSpecial = regexp.MustCompile(`[\[\]:]`)

func zshEscape(text string) string {
	return zshSpecial.ReplaceAllString(strings.ReplaceAll(text, `'`, `'\''`), `\$0`)
}

func zshOption(flag Flag) string {
	value := ":value:_files"

	if flag.Type == Boolean {
		value = ""
	} else if len(flag.Choices) > 0 {
		value = fmt.Sprintf(":value:(%s)", strings.Join(flag.Choices, " "))
	}

	return fmt.Sprintf("'--%s[%s]%s'", flag.Name, zshEscape(flag.Desc), value)
}

func zshOptions(flags, globals []Flag) string {
	options := []string{}

	for _, flag := range visibleFlags(append(append([]Flag{}, flags...), globals...)) {
		options = append(options, zshOption(flag))
	}

	return strings.Join(options, " \\\n                ")
}

func zshCompletion(globals []Flag) string {
	summaries := []string{}
	cases := []string{}

	for _, command := range commands {
		summaries = append(summaries, fmt.Sprintf("        '%s:%s'", command.Name, zshEscape(command.Summary)))
		cases = append(cases, fmt.Sprintf("        %s)\n            _arguments -s %s '*:file:_files'\n            ;;", command.Name, zshOptions(command.Flags, globals)))
	}

	return fmt.Sprintf(`#compdef cmpsr
# cmpsr completion for zsh

_cmpsr() {
    local -a commands
    commands=(
%s
    )

    if (( CURRENT == 2 )) && [[ "${words[2]}" != -* ]]; then
        _describe -t commands 'command' commands
        _files
        return
    fi

    case "${words[2]}" in
%s
        *)
            _arguments -s %s '*:file:_files'
            ;;
    esac
}

if [[ "${zsh_eval_context[-1]}" == "loadautofunc" ]]; then
    _cmpsr "$@"
else
    compdef _cmpsr cmpsr
fi
`, strings.Join(summaries, "\n"), strings.Join(cases, "\n"), zshOptions(commands[0].Flags, globals))
}

func fishQuote(text string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(text, `\`, `\\`), `'`, `\'`) + "'"
}

func fishFlag(flag Flag, condition string) string {
	line := "complete -c cmpsr " + condition + " -l " + flag.Name

	if flag.Short != "" {
		line += " -s " + flag.Short
	}

	if flag.Type != Boolean {
		line += " -r"
	}

	if len(flag.Choices) > 0 {
		line += " -a " + fishQuote(strings.Join(flag.Choices, " "))
	}

	return line + " -d " + fishQuote(flag.Desc)
}

func fishCompletion(globals []Flag) string {
	list := strings.Join(commandNames(false), " ")
	lines := []string{"# cmpsr completion for fish"}

	for _, command := range commands {
		lines = append(lines, fmt.Sprintf(`complete -c cmpsr -n "not __fish_seen_subcommand_from %s" -a %s -d %s`, list, command.Name, fishQuote(command.Summary)))
	}

	for _, flag := range globals {
		lines = append(lines, fishFlag(flag, ""))
	}

	for _, command := range commands {
		for _, flag := range visibleFlags(command.Flags) {
			lines = append(lines, fishFlag(flag, fmt.Sprintf(`-n "__fish_seen_subcommand_from %s"`, command.Name)))
		}
	}

	// Without a command, the options of compress apply.
	for _, flag := range visibleFlags(commands[0].Flags) {
		lines = append(lines, fishFlag(flag, fmt.Sprintf(`-n "not __fish_seen_subcommand_from %s"`, list)))
	}

	return strings.Join(lines, "\n") + "\n"
}

func runCompletion(positionals []string, _ Flags, _ *Ctx) (int, error) {
	shell := path.Base(strings.ReplaceAll(os.Getenv("SHELL"), `\`, "/"))

	if len(positionals) > 0 {
		shell = positionals[0]
	}

	globals := visibleFlags(globalFlags)

	switch shell {
	case "bash":
		fmt.Fprint(os.Stdout, bashCompletion(globals))
	case "zsh":
		fmt.Fprint(os.Stdout, zshCompletion(globals))
	case "fish":
		fmt.Fprint(os.Stdout, fishCompletion(globals))
	default:
		return 0, usage("Usage: cmpsr completion <bash|zsh|fish>")
	}

	return 0, nil
}
