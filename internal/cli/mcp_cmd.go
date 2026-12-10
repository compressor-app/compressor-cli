package cli

// cmpsr mcp: lets AI assistants use Compressor through the Model Context
// Protocol. `cmpsr mcp` is what an assistant starts; `cmpsr mcp setup` tells a
// person how to add it.

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

type mcpClient struct {
	name  string
	title string
	// Lines shown under the title. `$ ` starts a command, anything else is text.
	steps func(command string, args []string) []string
}

func mcpServersJSON(command string, args []string) string {
	return prettyJSON(NewOM("mcpServers", NewOM("compressor", NewOM("command", command, "args", args))))
}

var mcpClients = []mcpClient{
	{"claude-code", "Claude Code", func(command string, args []string) []string {
		return []string{"Run:", fmt.Sprintf("$ claude mcp add compressor -- %s %s", command, strings.Join(args, " "))}
	}},
	{"claude-desktop", "Claude Desktop", func(command string, args []string) []string {
		return []string{"Open Settings, then Developer, then Edit Config, and add:", mcpServersJSON(command, args), "Restart Claude Desktop."}
	}},
	{"cursor", "Cursor", func(command string, args []string) []string {
		return []string{"Add to ~/.cursor/mcp.json (or .cursor/mcp.json in a project):", mcpServersJSON(command, args)}
	}},
	{"vscode", "VS Code", func(command string, args []string) []string {
		return []string{"Add to .vscode/mcp.json:", prettyJSON(NewOM("servers", NewOM("compressor", NewOM("command", command, "args", args))))}
	}},
	{"windsurf", "Windsurf", func(command string, args []string) []string {
		return []string{"Add to ~/.codeium/windsurf/mcp_config.json:", mcpServersJSON(command, args)}
	}},
	{"codex", "Codex", func(command string, args []string) []string {
		return []string{"Add to ~/.codex/config.toml:", fmt.Sprintf("[mcp_servers.compressor]\ncommand = %s\nargs = %s", toJSON(command), toJSON(args))}
	}},
}

var startsLikeJSON = regexp.MustCompile(`^[{\[]`)

// mcpCommand is what an assistant should start. Through npx it needs no
// install; --binary names this program directly, for computers without Node.js.
func mcpCommand(flags Flags) (string, []string) {
	if flags.True("binary") {
		return "cmpsr", []string{"mcp"}
	}

	return "npx", []string{"-y", "@compressor-app/cli", "mcp"}
}

func mcpSetup(name string, flags Flags, ctx *Ctx) (int, error) {
	command, args := mcpCommand(flags)
	chosen := []mcpClient{}
	names := []string{}

	for _, client := range mcpClients {
		names = append(names, client.name)

		if name == "" || client.name == strings.ToLower(name) {
			chosen = append(chosen, client)
		}
	}

	if len(chosen) == 0 {
		hint := suggestion(name, names, "")

		if hint == "" {
			hint = "Known: " + strings.Join(names, ", ")
		}

		return 0, usage(fmt.Sprintf("%q is not an assistant cmpsr knows", name), hint)
	}

	if tty.JSON {
		fmt.Fprintln(os.Stdout, prettyJSON(NewOM("command", command, "args", args, "logged_in", ctx.Key() != nil)))

		return 0, nil
	}

	if name == "" {
		out("Any assistant that speaks MCP can use Compressor. It starts this command: " + bold(command+" "+strings.Join(args, " ")))
	}

	for _, client := range chosen {
		out("")
		out(bold(client.title))

		for _, step := range client.steps(command, args) {
			for _, line := range strings.Split(step, "\n") {
				switch {
				case strings.HasPrefix(line, "$ "):
					out("  " + cyan(line[2:]))
				case strings.Contains(step, "\n") || startsLikeJSON.MatchString(step):
					out("  " + line)
				default:
					out(dim(line))
				}
			}
		}
	}

	out("")

	if ctx.Key() != nil {
		out(dim("The assistant uses the account this computer is logged in to. Check it with: cmpsr account"))
	} else {
		out(fmt.Sprintf("%s Run %s first; the assistant uses that login.", yellow("You are not logged in yet."), bold("cmpsr login")))
	}

	out(dim(`Where a login is not possible, add "env": { "COMPRESSOR_API_KEY": "…" } next to "args".`))

	if !flags.True("binary") {
		out(dim("No Node.js on this computer? `cmpsr mcp setup --binary` shows the same with the cmpsr program itself."))
	}

	return 0, nil
}

func runMCP(positionals []string, flags Flags, ctx *Ctx) (int, error) {
	action, target := "", ""

	if len(positionals) > 0 {
		action = positionals[0]
	}

	if len(positionals) > 1 {
		target = positionals[1]
	}

	switch action {
	case "setup", "install":
		return mcpSetup(target, flags, ctx)

	case "tools":
		if tty.JSON {
			list := make([]*OM, len(mcpTools))

			for i, tool := range mcpTools {
				list[i] = tool.describe(false)
			}

			fmt.Fprintln(os.Stdout, prettyJSON(list))
		} else {
			for _, tool := range mcpTools {
				out(fmt.Sprintf("%s  %s", bold(tool.Name), dim(tool.Title)))
			}
		}

		return 0, nil

	case "", "serve":

	default:
		return 0, usage("Unknown: cmpsr mcp "+action, "Use `cmpsr mcp` to serve, or `cmpsr mcp setup` to see how to add it to an assistant.")
	}

	// Started by hand in a terminal: explain instead of waiting silently for JSON.
	if isTerminal(os.Stdin) && action != "serve" {
		out("This command is started by an AI assistant, not typed by hand.")
		out(fmt.Sprintf("Run %s to see how to add Compressor to Claude, Cursor and others.", bold("cmpsr mcp setup")))

		return 0, nil
	}

	// From here on, standard output belongs to the protocol.
	tty.JSON = true
	tty.Quiet = true
	tty.Live = false

	if flags.True("verbose") {
		state := "not logged in"

		if key := ctx.Key(); key != nil {
			state = "key from " + key.Source
		}

		fmt.Fprintf(os.Stderr, "cmpsr %s MCP server ready (%s)\n", Version, state)
	}

	serve(ServerOptions{
		Name:         "compressor",
		Title:        "Compressor",
		Version:      Version,
		Instructions: mcpInstructions,
		Tools:        mcpTools,
		Input:        stdin,
		Output:       os.Stdout,
		Log:          func(line string) { fmt.Fprintln(os.Stderr, line) },
	})

	return 0, nil
}
