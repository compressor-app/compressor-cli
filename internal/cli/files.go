package cli

// Which files to process and where their results go.

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Input is one thing to compress.
type Input struct {
	// "file", "url" or "stdin".
	Type string
	// The path, the URL, or "-".
	Source string
	// What is shown in the output: the path as typed, or the URL without its query.
	Label string
	// The file name sent to the API and used to name the result.
	Name string
	// Path below the folder that was given, used to mirror folders into --out-dir.
	Relative string
	// -1 when it is not known before the upload.
	Size int64
	// The file was named by the user, not found in a folder.
	Explicit bool
}

type WalkOptions struct {
	Recursive bool
	// Take every file from a folder, not only the kinds the API is known to handle.
	All     bool
	Include []string
	Exclude []string
	Kinds   []string
	// Results of earlier runs (photo.min.jpg) are left alone.
	Suffix string
	Hidden bool
}

var skippedDirectories = map[string]bool{"node_modules": true, ".git": true, ".svn": true, ".hg": true, ".DS_Store": true, "__MACOSX": true}

var urlPattern = regexp.MustCompile(`(?i)^https?://`)

func isURL(value string) bool {
	return urlPattern.MatchString(value)
}

// extname is the extension of a file name, with its dot. A name that only
// starts with a dot (.gitignore) has none.
func extname(name string) string {
	base := filepath.Base(name)
	dot := strings.LastIndex(base, ".")

	if dot <= 0 {
		return ""
	}

	return base[dot:]
}

// globToRegexp turns a glob (*, **, ?, {a,b}) into a regular expression.
func globToRegexp(glob string) *regexp.Regexp {
	var pattern strings.Builder

	chars := []rune(glob)

	for index := 0; index < len(chars); index++ {
		char := chars[index]

		switch {
		case char == '*':
			if index+1 < len(chars) && chars[index+1] == '*' {
				// `**/` also matches no folder at all.
				if index+2 < len(chars) && chars[index+2] == '/' {
					pattern.WriteString("(?:.*/)?")
					index += 2
				} else {
					pattern.WriteString(".*")
					index++
				}
			} else {
				pattern.WriteString("[^/]*")
			}

		case char == '?':
			pattern.WriteString("[^/]")

		case char == '{':
			end := -1

			for i := index; i < len(chars); i++ {
				if chars[i] == '}' {
					end = i
					break
				}
			}

			if end == -1 {
				pattern.WriteString(`\{`)
			} else {
				choices := strings.Split(string(chars[index+1:end]), ",")

				for i, choice := range choices {
					choices[i] = regexp.QuoteMeta(choice)
				}

				pattern.WriteString("(?:" + strings.Join(choices, "|") + ")")
				index = end
			}

		default:
			pattern.WriteString(regexp.QuoteMeta(string(char)))
		}
	}

	return regexp.MustCompile("(?i)^" + pattern.String() + "$")
}

// matcher tests paths against globs. A pattern without a slash is matched
// against the file name, otherwise against the path.
func matcher(globs []string) func(path string) bool {
	type test struct {
		expression *regexp.Regexp
		onPath     bool
	}

	tests := make([]test, len(globs))

	for i, glob := range globs {
		tests[i] = test{expression: globToRegexp(strings.TrimPrefix(glob, "./")), onPath: strings.Contains(glob, "/")}
	}

	return func(path string) bool {
		for _, t := range tests {
			subject := path

			if !t.onPath {
				subject = posixBase(path)
			}

			if t.expression.MatchString(subject) {
				return true
			}
		}

		return false
	}
}

func posixBase(path string) string {
	if slash := strings.LastIndex(path, "/"); slash != -1 {
		return path[slash+1:]
	}

	return path
}

// sortEntries orders names the way people expect: a, B, c and not B, a, c.
func sortEntries(entries []os.DirEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := strings.ToLower(entries[i].Name()), strings.ToLower(entries[j].Name())

		if a != b {
			return a < b
		}

		return entries[i].Name() < entries[j].Name()
	})
}

type collector struct {
	options  WalkOptions
	inputs   []*Input
	seen     map[string]bool
	included func(string) bool
	excluded func(string) bool
	ignored  int
}

func (c *collector) wanted(path, name string) bool {
	kind := kindOf(name)

	if len(c.options.Kinds) > 0 && (kind == "" || !contains(c.options.Kinds, kind)) {
		return false
	}

	if c.included != nil && !c.included(path) {
		return false
	}

	if c.excluded != nil && c.excluded(path) {
		return false
	}

	return true
}

func (c *collector) addFile(path, relativePath string, explicit bool, size int64) {
	key, err := filepath.Abs(path)

	if err != nil {
		key = path
	}

	if c.seen[key] {
		return
	}

	c.seen[key] = true
	c.inputs = append(c.inputs, &Input{Type: "file", Source: path, Label: path, Name: filepath.Base(path), Relative: relativePath, Size: size, Explicit: explicit})
}

func (c *collector) walk(directory, root string) error {
	entries, err := os.ReadDir(directory)

	if err != nil {
		return usage(fmt.Sprintf("Cannot read %s: %s", directory, errorText(err)))
	}

	sortEntries(entries)

	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(directory, name)

		if !c.options.Hidden && strings.HasPrefix(name, ".") {
			continue
		}

		if entry.IsDir() {
			if c.options.Recursive && !skippedDirectories[name] {
				if err := c.walk(path, root); err != nil {
					return err
				}
			}

			continue
		}

		if !entry.Type().IsRegular() {
			continue
		}

		relativePath := name

		if rel, err := filepath.Rel(root, path); err == nil {
			relativePath = filepath.ToSlash(rel)
		}

		// Only kinds the API handles are taken from a folder, and never
		// the results of an earlier run.
		if (!c.options.All && kindOf(name) == "") ||
			(c.options.Suffix != "" && strings.HasSuffix(strings.TrimSuffix(name, extname(name)), c.options.Suffix)) ||
			!c.wanted(relativePath, name) {
			c.ignored++
			continue
		}

		info, err := entry.Info()

		if err != nil {
			continue
		}

		c.addFile(path, relativePath, false, info.Size())
	}

	return nil
}

var (
	wildcard      = regexp.MustCompile(`[*?{]`)
	looksLikeHost = regexp.MustCompile(`(?i)^[\w-]+\.[a-z]{2,}(/|$)`)
)

// collectInputs turns the arguments into the list of inputs, in a stable
// order. It also counts the files in folders that were left out.
func collectInputs(args []string, options WalkOptions) ([]*Input, int, error) {
	c := &collector{options: options, seen: map[string]bool{}}

	if len(options.Include) > 0 {
		c.included = matcher(options.Include)
	}

	if len(options.Exclude) > 0 {
		c.excluded = matcher(options.Exclude)
	}

	for _, arg := range args {
		if arg == "-" {
			for _, input := range c.inputs {
				if input.Type == "stdin" {
					return nil, 0, usage("Standard input (-) can only be given once")
				}
			}

			c.inputs = append(c.inputs, &Input{Type: "stdin", Source: "-", Label: "stdin", Name: "file", Relative: "file", Size: -1, Explicit: true})
			continue
		}

		if isURL(arg) {
			if !c.seen[arg] {
				c.seen[arg] = true

				name := urlName(arg)

				c.inputs = append(c.inputs, &Input{Type: "url", Source: arg, Label: urlLabel(arg), Name: name, Relative: name, Size: -1, Explicit: true})
			}

			continue
		}

		stats, err := os.Stat(arg)

		if err != nil {
			// A pattern the shell did not expand (quoted, or on Windows).
			if wildcard.MatchString(arg) {
				before := len(c.inputs)

				c.expandGlob(arg)

				if len(c.inputs) == before {
					return nil, 0, usage("No files match " + arg)
				}

				continue
			}

			hint := ""

			if looksLikeHost.MatchString(arg) {
				hint = "For a URL, include the scheme: https://" + arg
			}

			return nil, 0, usage(arg+": no such file or directory", hint)
		}

		switch {
		case stats.IsDir():
			if err := c.walk(arg, arg); err != nil {
				return nil, 0, err
			}
		case stats.Mode().IsRegular():
			if c.wanted(filepath.ToSlash(arg), filepath.Base(arg)) {
				c.addFile(arg, filepath.Base(arg), true, stats.Size())
			} else {
				c.ignored++
			}
		default:
			return nil, 0, usage(arg + " is not a regular file")
		}
	}

	return c.inputs, c.ignored, nil
}

func (c *collector) expandGlob(pattern string) {
	normalized := filepath.ToSlash(pattern)
	parts := strings.Split(normalized, "/")
	firstWild := 0

	for i, part := range parts {
		if wildcard.MatchString(part) {
			firstWild = i
			break
		}
	}

	root := strings.Join(parts[:firstWild], "/")

	if root == "" {
		root = "."

		if strings.HasPrefix(normalized, "/") {
			root = "/"
		}
	}

	expression := globToRegexp(strings.Join(parts[firstWild:], "/"))
	deep := len(parts[firstWild:]) > 1

	var visit func(directory string)

	visit = func(directory string) {
		entries, err := os.ReadDir(directory)

		if err != nil {
			return
		}

		sortEntries(entries)

		for _, entry := range entries {
			name := entry.Name()
			path := filepath.Join(directory, name)
			relativePath := name

			if rel, err := filepath.Rel(root, path); err == nil {
				relativePath = filepath.ToSlash(rel)
			}

			if entry.IsDir() {
				if deep && !skippedDirectories[name] && (c.options.Hidden || !strings.HasPrefix(name, ".")) {
					visit(path)
				}
			} else if entry.Type().IsRegular() && expression.MatchString(relativePath) && c.wanted(relativePath, name) {
				if info, err := entry.Info(); err == nil {
					c.addFile(path, relativePath, true, info.Size())
				}
			}
		}
	}

	visit(root)
}

var unsafeInName = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]`)

// urlName is the file name at the end of a URL, or a neutral one.
func urlName(address string) string {
	parsed, err := url.Parse(address)

	if err != nil {
		return "download"
	}

	last := ""

	for _, segment := range strings.Split(parsed.EscapedPath(), "/") {
		if segment != "" {
			last = segment
		}
	}

	if decoded, err := url.PathUnescape(last); err == nil {
		last = decoded
	} else {
		return "download"
	}

	safe := unsafeInName.ReplaceAllString(last, "_")

	if safe == "" || safe == "." || safe == ".." {
		return "download"
	}

	return safe
}

// urlLabel is a URL as it is shown: no query string, which may hold a signature.
func urlLabel(address string) string {
	parsed, err := url.Parse(address)

	if err != nil {
		return address
	}

	return parsed.Host + parsed.EscapedPath()
}

// errorText is the short reason of a file system error, without the path it repeats.
func errorText(err error) string {
	if pathError, ok := err.(*os.PathError); ok {
		return pathError.Err.Error()
	}

	return err.Error()
}

// --- Where results go -------------------------------------------------------

type OutputPlan struct {
	// One input, one exact path (-o).
	File string
	// A folder that mirrors the inputs (--out-dir).
	Directory string
	// Results replace their sources.
	InPlace bool
	Suffix  string
	Stdout  bool
}

// withFormat swaps the extension when the result is in another format than its source.
func withFormat(name, inputFormat, outputFormat string) string {
	if outputFormat == "" || outputFormat == inputFormat {
		return name
	}

	extension := extname(name)
	wanted := extensionOf(outputFormat)

	// photo.jpeg converted to jpeg stays photo.jpeg.
	if extension != "" && extensionOf(strings.ToLower(extension[1:])) == wanted {
		return name
	}

	return strings.TrimSuffix(name, extension) + "." + wanted
}

// outputPath is the path a result is written to. outputFormat is what the API
// returned, or what the flags ask for when the path is predicted before the job runs.
func outputPath(input *Input, plan *OutputPlan, inputFormat, outputFormat string) string {
	if plan.File != "" {
		return plan.File
	}

	if plan.Directory != "" {
		return filepath.Join(plan.Directory, filepath.FromSlash(withFormat(input.Relative, inputFormat, outputFormat)))
	}

	converted := withFormat(input.Name, inputFormat, outputFormat)

	// A URL or standard input has no source file to protect: no suffix needed.
	if input.Type != "file" {
		return converted
	}

	directory := filepath.Dir(input.Source)

	// A converted file already has a name of its own (photo.webp).
	if plan.InPlace || converted != input.Name {
		return filepath.Join(directory, converted)
	}

	suffix := plan.Suffix

	if suffix == "" {
		suffix = ".min"
	}

	extension := extname(converted)

	return filepath.Join(directory, strings.TrimSuffix(converted, extension)+suffix+extension)
}

func exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

func isDirectory(path string) bool {
	stats, err := os.Stat(path)

	return err == nil && stats.IsDir()
}

var endsWithSlash = regexp.MustCompile(`[\\/]$`)
