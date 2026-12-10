// Package cli is cmpsr: the command line for Compressor.
package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
)

// Command is one thing cmpsr can do. Group is Files, Account or Tools.
type Command struct {
	Name     string
	Aliases  []string
	Summary  string
	Usage    []string
	Flags    []Flag
	Examples [][2]string
	// Longer text shown under the usage.
	About string
	// Takes defaults and presets from .cmpsrrc.json.
	Project bool
	Group   string
	Run     func(positionals []string, flags Flags, ctx *Ctx) (int, error)
}

var globalFlags = []Flag{
	{Name: "api-key", Type: String, Value: "<key>", Group: "Global", Desc: "API key for this run (default: your login, or COMPRESSOR_API_KEY)"},
	{Name: "profile", Type: String, Value: "<name>", Group: "Global", Desc: "Use another saved login, such as work or staging"},
	{Name: "json", Type: Boolean, Group: "Global", Desc: "Print machine-readable JSON"},
	{Name: "quiet", Short: "q", Type: Boolean, Group: "Global", Desc: "Print errors only"},
	{Name: "verbose", Short: "v", Type: Boolean, Group: "Global", Desc: "Print more detail, such as retries"},
	{Name: "color", Type: Boolean, Group: "Global", Desc: "Force colour on, or off with --no-color"},
	{Name: "progress", Type: Boolean, Group: "Global", Desc: "Spinners and progress bars; turn off with --no-progress"},
	{Name: "help", Short: "h", Type: Boolean, Group: "Global", Desc: "Show help"},
	{Name: "version", Short: "V", Type: Boolean, Group: "Global", Desc: "Show the version", Hidden: true},
	{Name: "api-url", Type: String, Group: "Global", Desc: "Address of the API", Hidden: true},
	{Name: "app-url", Type: String, Group: "Global", Desc: "Address of the dashboard", Hidden: true},
}

var watchFlags = func() []Flag {
	left := []string{"stdout", "dry-run", "output", "filename", "idempotency-key", "fail-fast", "skip-existing"}
	list := []Flag{}

	for _, flag := range compressFlags {
		if !contains(left, flag.Name) {
			list = append(list, flag)
		}
	}

	return list
}()

var commands []Command

func init() {
	commands = []Command{
		{
			Name:    "compress",
			Aliases: []string{"c", "optimize"},
			Group:   "Files",
			Summary: "Compress, convert and resize files, folders and URLs",
			Usage:   []string{"cmpsr <files, folders or URLs…> [options]", "cmpsr compress <files, folders or URLs…> [options]"},
			About: "Results are written next to their sources as <name>.min.<ext>; originals are never\n" +
				"touched unless you pass --in-place. A result that is not smaller is not saved.",
			Flags:   compressFlags,
			Project: true,
			Examples: [][2]string{
				{"cmpsr photo.jpg", "writes photo.min.jpg"},
				{"cmpsr images/ -r --in-place", "a whole folder, replacing the originals"},
				{"cmpsr *.png --format webp --width 1600", "convert and resize"},
				{"cmpsr clip.mov -f mp4 --codec av1 -l ultra", "re-encode a video"},
				{"cmpsr https://example.com/hero.png -o hero.png", "from a URL"},
				{"cmpsr assets/ -r -d dist/assets --json", "into another folder, for scripts"},
				{"cat in.pdf | cmpsr --filename in.pdf > out.pdf", "in a pipe"},
			},
			Run: runCompress,
		},
		{
			Name:    "watch",
			Group:   "Files",
			Summary: "Compress files as they appear in a folder",
			Usage:   []string{"cmpsr watch [folders…] [options]"},
			About:   "Takes the same options as compress. Stops with Ctrl+C.",
			Flags:   watchFlags,
			Project: true,
			Examples: [][2]string{
				{"cmpsr watch uploads/ -d optimized/", "everything dropped into uploads/"},
				{"cmpsr watch . -r --in-place --type image", "images anywhere below this folder"},
			},
			Run: runWatch,
		},
		{
			Name:    "jobs",
			Aliases: []string{"job"},
			Group:   "Files",
			Summary: "Look up, wait for or download a job",
			Usage:   []string{"cmpsr jobs get <id>", "cmpsr jobs wait <id> [-o <path>]", "cmpsr jobs download <id> [-o <path>]"},
			Flags: []Flag{
				{Name: "output", Short: "o", Type: String, Value: "<path>", Desc: "Where to save the result (a file, a folder, or - for stdout)"},
				{Name: "stdout", Type: Boolean, Desc: "Write the result to standard output"},
				{Name: "timeout", Type: Number, Value: "<seconds>", Desc: "How long to wait for the job (default 900)"},
			},
			Examples: [][2]string{{"cmpsr video.mov --async", "prints a job ID"}, {"cmpsr jobs wait <id> -o small.mp4", "waits and saves the result"}},
			Run:      runJobs,
		},
		{
			Name:    "login",
			Group:   "Account",
			Summary: "Connect this computer to your account",
			Usage:   []string{"cmpsr login", "cmpsr login --api-key <key>", "echo $KEY | cmpsr login --with-key"},
			About: "Opens your browser to confirm a one-time code. An API key named after this computer is\n" +
				"created and kept in your system keychain; `cmpsr logout` deletes it again.",
			Flags: []Flag{
				{Name: "with-key", Type: Boolean, Desc: "Read an existing API key from standard input"},
				{Name: "browser", Type: Boolean, Desc: "Open the browser; --no-browser only prints the address"},
				{Name: "copy", Type: Boolean, Desc: "Copy the code to the clipboard; turn off with --no-copy"},
				{Name: "force", Type: Boolean, Desc: "Log in again even when already logged in"},
			},
			Run: runLogin,
		},
		{
			Name:    "logout",
			Group:   "Account",
			Summary: "Remove the saved login and delete its API key",
			Usage:   []string{"cmpsr logout"},
			Flags:   []Flag{{Name: "keep-key", Type: Boolean, Desc: "Leave the API key in your account"}},
			Run:     runLogout,
		},
		{
			Name:    "account",
			Aliases: []string{"whoami", "usage"},
			Group:   "Account",
			Summary: "Show who you are logged in as and your quota",
			Usage:   []string{"cmpsr account"},
			Run:     runAccount,
		},
		{
			Name:    "status",
			Group:   "Tools",
			Summary: "Check that the API can be reached",
			Usage:   []string{"cmpsr status"},
			Run:     runStatus,
		},
		{
			Name:    "doctor",
			Group:   "Tools",
			Summary: "Check your setup: login, connection, quota",
			Usage:   []string{"cmpsr doctor"},
			Run:     runDoctor,
		},
		{
			Name:     "config",
			Group:    "Tools",
			Summary:  "Read and change settings",
			Usage:    []string{"cmpsr config [list]", "cmpsr config set <setting> <value>", "cmpsr config get|unset <setting>", "cmpsr config path"},
			Examples: [][2]string{{"cmpsr config set concurrency 8", ""}, {"cmpsr config set suffix .small", ""}},
			Run:      runConfig,
		},
		{
			Name:    "init",
			Group:   "Tools",
			Summary: "Create a .cmpsrrc.json with defaults and presets for this project",
			Usage:   []string{"cmpsr init"},
			Flags:   []Flag{{Name: "force", Type: Boolean, Desc: "Replace an existing file"}},
			Run:     runInit,
		},
		{
			Name:    "webhooks",
			Aliases: []string{"webhook"},
			Group:   "Tools",
			Summary: "Verify the signature of a webhook",
			Usage:   []string{"cmpsr webhooks verify --secret <whsec_…> --signature <header> [payload file]"},
			Flags: []Flag{
				{Name: "secret", Type: String, Value: "<secret>", Desc: "Your webhook signing secret (or COMPRESSOR_WEBHOOK_SECRET)"},
				{Name: "signature", Type: String, Value: "<header>", Desc: "The value of the Compressor-Signature header"},
				{Name: "tolerance", Type: Number, Value: "<seconds>", Desc: "Oldest accepted signature (default 300, 0 for any age)"},
			},
			Run: runWebhooks,
		},
		{
			Name:    "mcp",
			Group:   "Tools",
			Summary: "Let AI assistants use Compressor (Model Context Protocol)",
			Usage:   []string{"cmpsr mcp", "cmpsr mcp setup [claude-code|claude-desktop|cursor|vscode|windsurf|codex]", "cmpsr mcp tools"},
			About: "`cmpsr mcp` is the server an assistant starts; it talks over standard input and output.\n" +
				"`cmpsr mcp setup` shows how to add it. The assistant uses the account you are logged in to.",
			Flags:    []Flag{{Name: "binary", Type: Boolean, Desc: "With setup: start the cmpsr program itself instead of going through npx"}},
			Examples: [][2]string{{"cmpsr mcp setup claude-code", "how to add Compressor to Claude Code"}, {"cmpsr mcp tools", "what an assistant can do"}},
			Run:      runMCP,
		},
		{
			Name:    "open",
			Group:   "Tools",
			Summary: "Open the dashboard or the docs in your browser",
			Usage:   []string{"cmpsr open [dashboard|keys|webhooks|storage|billing|docs|sdks]"},
			Flags:   []Flag{{Name: "print", Type: Boolean, Desc: "Print the address instead of opening it"}},
			Run:     runOpen,
		},
		{
			Name:    "completion",
			Group:   "Tools",
			Summary: "Print a shell completion script",
			Usage:   []string{"cmpsr completion <bash|zsh|fish>"},
			About:   `Add to your shell profile, for example:  eval "$(cmpsr completion zsh)"`,
			Run:     runCompletion,
		},
	}
}

func findCommand(name string) *Command {
	for i := range commands {
		if commands[i].Name == name || contains(commands[i].Aliases, name) {
			return &commands[i]
		}
	}

	return nil
}

func commandNames(withAliases bool) []string {
	names := []string{}

	for _, command := range commands {
		names = append(names, command.Name)

		if withAliases {
			names = append(names, command.Aliases...)
		}
	}

	return names
}

// --- Help -------------------------------------------------------------------

func flagLabel(flag Flag) string {
	long := "--" + flag.Name

	if flag.Value != "" {
		long += " " + flag.Value
	}

	if flag.Short != "" {
		return "-" + flag.Short + ", " + long
	}

	return "    " + long
}

func flagLines(flags []Flag) []string {
	visible := []Flag{}
	size := 0

	for _, flag := range flags {
		if !flag.Hidden {
			visible = append(visible, flag)
			size = max(size, len(flagLabel(flag)))
		}
	}

	size = min(34, size)

	lines := []string{}
	group := ""

	for _, flag := range visible {
		if flag.Group != group {
			group = flag.Group
			lines = append(lines, "", bold(group))
		}

		label := flagLabel(flag)

		if len(label) > size {
			lines = append(lines, "  "+label, "  "+strings.Repeat(" ", size)+"  "+dim(flag.Desc))
		} else {
			lines = append(lines, "  "+pad(label, size)+"  "+dim(flag.Desc))
		}
	}

	return lines
}

func exampleLines(list [][2]string) []string {
	size := 0

	for _, example := range list {
		size = max(size, width(example[0]))
	}

	lines := []string{"", bold("Examples")}

	for _, example := range list {
		what := ""

		if example[1] != "" {
			what = dim("# " + example[1])
		}

		lines = append(lines, strings.TrimRight("  "+pad(example[0], size)+"  "+what, " "))
	}

	return lines
}

func mainHelp() string {
	lines := []string{
		fmt.Sprintf("%s %s  Compress images, video, audio and documents with Compressor.", bold(orange("cmpsr")), dim(Version)),
		"",
		bold("Usage"),
		"  cmpsr <files, folders or URLs…> [options]",
		"  cmpsr <command> [options]",
	}

	size := 0

	for _, command := range commands {
		size = max(size, len(command.Name))
	}

	for _, group := range []string{"Files", "Account", "Tools"} {
		lines = append(lines, "", bold(group))

		for _, command := range commands {
			if command.Group == group {
				lines = append(lines, "  "+pad(command.Name, size)+"  "+dim(command.Summary))
			}
		}
	}

	lines = append(lines, exampleLines([][2]string{
		{"cmpsr login", "connect this computer, once"},
		{"cmpsr photo.jpg", "writes photo.min.jpg"},
		{"cmpsr images/ -r --format webp", "a folder, converted to WebP"},
		{"cmpsr clip.mov -f mp4 -o clip.mp4", "re-encode a video"},
	})...)

	lines = append(lines, "", dim("Run cmpsr <command> --help for the options of a command."), dim("Docs: "+DocsURL))

	return strings.Join(lines, "\n")
}

func commandHelp(command *Command) string {
	lines := []string{dim(command.Summary), "", bold("Usage")}

	for _, line := range command.Usage {
		lines = append(lines, "  "+line)
	}

	if command.About != "" {
		lines = append(lines, "")
		lines = append(lines, strings.Split(command.About, "\n")...)
	}

	all := []Flag{}

	for _, flag := range command.Flags {
		if flag.Group == "" {
			flag.Group = "Options"
		}

		all = append(all, flag)
	}

	lines = append(lines, flagLines(append(all, globalFlags...))...)

	if len(command.Examples) > 0 {
		lines = append(lines, exampleLines(command.Examples)...)
	}

	if len(command.Aliases) > 0 {
		also := make([]string, len(command.Aliases))

		for i, alias := range command.Aliases {
			also[i] = "cmpsr " + alias
		}

		lines = append(lines, "", dim("Also: "+strings.Join(also, ", ")))
	}

	return strings.Join(lines, "\n")
}

// --- Running ----------------------------------------------------------------

// projectFlags reads the flags of .cmpsrrc.json: `defaults`, then each
// --preset. What was typed overrides them.
func projectFlags(command *Command, spec []Flag, typed Flags) (Flags, error) {
	project, err := findProjectFile(".")

	if err != nil {
		return nil, err
	}

	flags := Flags{}

	if project != nil && project.Defaults != nil {
		argv, err := bundleToArgv(project.Defaults, project.Path+": defaults")

		if err != nil {
			return nil, err
		}

		if flags, _, err = Parse(argv, spec); err != nil {
			return nil, err
		}
	}

	for _, value := range typed.List("preset") {
		for _, name := range strings.Split(value, ",") {
			var preset *OM

			if project != nil {
				preset = project.Presets.Obj(name)
			}

			if preset == nil {
				if project == nil {
					return nil, usage(fmt.Sprintf("There is no preset %q", name), "Presets live in .cmpsrrc.json. Create one with `cmpsr init`.")
				}

				known := project.Presets.Keys()
				hint := suggestion(name, known, "")

				if hint == "" && len(known) > 0 {
					hint = fmt.Sprintf("Presets in %s: %s", project.Path, strings.Join(known, ", "))
				} else if hint == "" {
					hint = project.Path + " has no presets."
				}

				return nil, usage(fmt.Sprintf("There is no preset %q", name), hint)
			}

			argv, err := bundleToArgv(preset, fmt.Sprintf("%s: preset %q", project.Path, name))

			if err != nil {
				return nil, err
			}

			parsed, _, err := Parse(argv, spec)

			if err != nil {
				return nil, err
			}

			for key, value := range parsed {
				flags[key] = value
			}
		}
	}

	if command.Name == "watch" {
		for name := range flags {
			known := false

			for _, flag := range command.Flags {
				known = known || flag.Name == name
			}

			if !known {
				delete(flags, name)
			}
		}
	}

	return flags, nil
}

var plainWord = regexp.MustCompile(`^[a-z]+$`)

// Main runs cmpsr with the given arguments and returns the exit code.
func Main(argv []string) int {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	signals := make(chan os.Signal, 2)

	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-signals
		cancel()

		// A second Ctrl+C does not wait for anything.
		<-signals
		restoreTerminal()
		os.Exit(130)
	}()

	// Enough to draw errors correctly before the flags are parsed.
	early := TerminalFlags{JSON: contains(argv, "--json")}

	if contains(argv, "--no-color") {
		off := false
		early.Color = &off
	} else if contains(argv, "--color") {
		on := true
		early.Color = &on
	}

	setupTerminal(early)

	var commandCtx *Ctx

	code, err := run(argv, ctx, &commandCtx)

	restoreTerminal()

	if err == nil {
		return code
	}

	if ctx.Err() != nil {
		note("")
		note(dim("Cancelled."))

		return 130
	}

	return report(err, commandCtx)
}

func run(argv []string, context context.Context, commandCtx **Ctx) (int, error) {
	first := ""

	if len(argv) > 0 {
		first = argv[0]
	}

	if first == "help" {
		if len(argv) > 1 {
			target := findCommand(argv[1])

			if target == nil {
				return 0, usage(fmt.Sprintf("Unknown command %q", argv[1]), suggestion(argv[1], commandNames(false), ""))
			}

			out(commandHelp(target))

			return 0, nil
		}

		out(mainHelp())

		return 0, nil
	}

	if first == "version" || first == "--version" || first == "-V" {
		out("cmpsr " + Version)

		return 0, nil
	}

	var command *Command

	if first != "" && !strings.HasPrefix(first, "-") {
		command = findCommand(first)
	}

	rest := argv
	named := command != nil

	if named {
		rest = argv[1:]
	} else {
		// Anything else is something to compress: `cmpsr photo.jpg`.
		if (len(argv) == 0 && isTerminal(os.Stdin)) || (len(argv) == 1 && (first == "--help" || first == "-h")) {
			out(mainHelp())

			return 0, nil
		}

		command = findCommand("compress")
	}

	spec := append(append([]Flag{}, command.Flags...), globalFlags...)
	flags, positionals, err := Parse(rest, spec)

	if err != nil {
		var usageError *UsageError

		// A mistyped command reads better than "no such file".
		if errors.As(err, &usageError) && usageError.Hint == "" && findCommand(first) == nil {
			usageError.Hint = fmt.Sprintf("See the options with: cmpsr %s --help", command.Name)
		}

		return 0, err
	}

	if flags.True("help") {
		out(commandHelp(command))

		return 0, nil
	}

	if command.Project {
		project, err := projectFlags(command, spec, flags)

		if err != nil {
			return 0, err
		}

		for name, value := range flags {
			project[name] = value
		}

		flags = project
	}

	ctx, err := newCtx(flags, context)

	if err != nil {
		return 0, err
	}

	*commandCtx = ctx

	setupTerminal(TerminalFlags{
		Color:    boolOption(flags, ctx, "color"),
		Progress: boolOption(flags, ctx, "progress"),
		Quiet:    flags.True("quiet"),
		Verbose:  flags.True("verbose"),
		JSON:     flags.True("json"),
	})

	if level, ok := ctx.Setting("level").(string); ok && command.Project && !flags.Has("level") && level != "" {
		flags["level"] = level
	}

	// `cmpsr phto` where phto is really a mistyped command.
	if command.Name == "compress" && !named && len(positionals) == 1 && plainWord.MatchString(first) && !exists(first) {
		hint := suggestion(first, commandNames(true), "")

		if hint == "" {
			hint = "Run cmpsr --help to see the commands."
		}

		return 0, usage(fmt.Sprintf("%q is not a command or a file", first), hint)
	}

	return command.Run(positionals, flags, ctx)
}

// boolOption is a flag, or else the setting of the same name, or else nil.
func boolOption(flags Flags, ctx *Ctx, name string) *bool {
	if value, ok := flags[name].(bool); ok {
		return &value
	}

	if value, ok := ctx.Setting(name).(bool); ok {
		return &value
	}

	return nil
}
