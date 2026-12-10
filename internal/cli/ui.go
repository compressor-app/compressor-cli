package cli

// Everything that is drawn in the terminal: colour, symbols, the spinner,
// progress bars and the live region that redraws while files are processed.
//
// Results go to stdout, everything else (progress, notes, errors) to stderr,
// so `cmpsr … --json | jq` and `cmpsr … > file` stay clean.

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

// Terminal is what the output may use.
type Terminal struct {
	// Colour and symbols are allowed.
	Color bool
	// stderr is a terminal: spinners and redrawn lines are allowed.
	Live bool
	// Only errors are printed.
	Quiet   bool
	Verbose bool
	// Machine-readable output on stdout; nothing decorative anywhere.
	JSON    bool
	Unicode bool
}

var tty = Terminal{Unicode: true}

// TerminalFlags are the flags and settings that shape the output. nil means "not said".
type TerminalFlags struct {
	Color    *bool
	Progress *bool
	Quiet    bool
	Verbose  bool
	JSON     bool
}

func isTerminal(file *os.File) bool {
	return term.IsTerminal(int(file.Fd()))
}

func setupTerminal(flags TerminalFlags) {
	onTerminal := isTerminal(os.Stderr)
	dumb := os.Getenv("TERM") == "dumb"
	ci := os.Getenv("CI") != ""

	// An old Windows console that cannot be switched to ANSI gets plain text.
	ansi := !onTerminal || enableANSI()
	color := onTerminal && !dumb && ansi

	// https://no-color.org and https://force-color.org
	if value, set := os.LookupEnv("NO_COLOR"); set && value != "" {
		color = false
	} else if value, set := os.LookupEnv("FORCE_COLOR"); set && value != "0" && value != "" {
		color = true
	}

	if flags.Color != nil {
		color = *flags.Color
	}

	tty.JSON = flags.JSON
	tty.Quiet = flags.Quiet
	tty.Verbose = flags.Verbose && !tty.Quiet
	tty.Color = color
	tty.Live = onTerminal && !dumb && !ci && ansi && !tty.Quiet && (flags.Progress == nil || *flags.Progress)
	tty.Unicode = runtime.GOOS != "windows" || os.Getenv("WT_SESSION") != "" || os.Getenv("TERM_PROGRAM") == "vscode"
}

// --- Colour -----------------------------------------------------------------

func paint(open, close int, text string) string {
	if !tty.Color {
		return text
	}

	return fmt.Sprintf("\x1b[%dm%s\x1b[%dm", open, text, close)
}

func bold(text string) string      { return paint(1, 22, text) }
func dim(text string) string       { return paint(2, 22, text) }
func red(text string) string       { return paint(31, 39, text) }
func green(text string) string     { return paint(32, 39, text) }
func yellow(text string) string    { return paint(33, 39, text) }
func cyan(text string) string      { return paint(36, 39, text) }
func underline(text string) string { return paint(4, 24, text) }

func orange(text string) string {
	if !tty.Color {
		return text
	}

	return "\x1b[38;5;208m" + text + "\x1b[39m"
}

var ansiCodes = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(text string) string {
	return ansiCodes.ReplaceAllString(text, "")
}

// width is the number of characters a text takes on screen.
func width(text string) int {
	return utf8.RuneCountInString(stripANSI(text))
}

func pad(text string, size int) string {
	return text + strings.Repeat(" ", max(0, size-width(text)))
}

func padLeft(text string, size int) string {
	return strings.Repeat(" ", max(0, size-width(text))) + text
}

// truncate shortens the middle of a long name: a-very-long…name.jpg.
func truncate(text string, size int) string {
	chars := []rune(text)

	if len(chars) <= size {
		return text
	}

	if size < 6 {
		return string(chars[:size])
	}

	tail := min(12, size/3)
	head := size - tail - 1

	return string(chars[:head]) + "…" + string(chars[len(chars)-tail:])
}

func pick(unicode, ascii string) string {
	if tty.Unicode {
		return unicode
	}

	return ascii
}

func symOK() string    { return green(pick("✔", "ok")) }
func symFail() string  { return red(pick("✖", "x")) }
func symWarn() string  { return yellow(pick("▲", "!")) }
func symInfo() string  { return cyan(pick("●", "*")) }
func symSkip() string  { return dim(pick("–", "-")) }
func symArrow() string { return dim(pick("→", "->")) }
func symDot() string   { return dim(pick("·", "|")) }

// --- Plain output -----------------------------------------------------------

// out prints a result line, on stdout.
func out(line string) {
	live.above(line, os.Stdout)
}

// note is for the person at the keyboard, on stderr. Silent with --quiet and --json.
func note(line string) {
	if !tty.Quiet && !tty.JSON {
		live.above(line, os.Stderr)
	}
}

// debug is shown only with --verbose.
func debug(line string) {
	if tty.Verbose {
		live.above(dim(line), os.Stderr)
	}
}

func warn(line string) {
	if !tty.Quiet {
		live.above(symWarn()+" "+line, os.Stderr)
	}
}

// printError is always printed.
func printError(line string) {
	live.above(symFail()+" "+line, os.Stderr)
}

// --- Formatting -------------------------------------------------------------

func bytesText(value float64) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "?"
	}

	units := []string{"B", "kB", "MB", "GB", "TB"}
	size := math.Abs(value)
	unit := 0

	for size >= 1000 && unit < len(units)-1 {
		size /= 1000
		unit++
	}

	digits := 2

	if unit == 0 || size >= 100 {
		digits = 0
	} else if size >= 10 {
		digits = 1
	}

	sign := ""

	if value < 0 {
		sign = "-"
	}

	return fmt.Sprintf("%s%.*f %s", sign, digits, size, units[unit])
}

func durationText(ms float64) string {
	if ms < 1000 {
		return fmt.Sprintf("%.0fms", math.Round(ms))
	}

	seconds := ms / 1000

	if seconds < 60 {
		return fmt.Sprintf("%.1fs", seconds)
	}

	minutes := math.Floor(seconds / 60)

	return fmt.Sprintf("%.0fm %.0fs", minutes, math.Round(seconds-minutes*60))
}

// percentText is -66.2% for a saving, +4.0% when the output is larger.
func percentText(input, output float64) string {
	if input <= 0 {
		return "0%"
	}

	change := (output - input) / input * 100
	sign := ""

	if change > 0 {
		sign = "+"
	} else if change < 0 {
		sign = "-"
	}

	text := fmt.Sprintf("%s%.1f%%", sign, math.Abs(change))

	switch {
	case change < 0:
		return green(text)
	case change > 0:
		return yellow(text)
	}

	return dim(text)
}

func bar(fraction float64, size int) string {
	clamped := math.Max(0, math.Min(1, fraction))
	filled := int(math.Round(clamped * float64(size)))

	if !tty.Unicode {
		return "[" + strings.Repeat("#", filled) + strings.Repeat("-", size-filled) + "]"
	}

	return orange(strings.Repeat("━", filled)) + dim(strings.Repeat("━", size-filled))
}

// fields renders key/value pairs with the keys aligned.
func fields(rows [][2]string) []string {
	size := 0

	for _, row := range rows {
		size = max(size, len(row[0]))
	}

	lines := make([]string, 0, len(rows))

	for _, row := range rows {
		lines = append(lines, dim(pad(row[0], size))+"  "+row[1])
	}

	return lines
}

func plural(count int, one, many string) string {
	if count == 1 {
		return one
	}

	return many
}

// --- The live region --------------------------------------------------------

var (
	frames      = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	asciiFrames = []string{"-", "\\", "|", "/"}
)

type liveRow struct {
	render func() string
}

// liveRegion is a block of lines at the bottom of the terminal that is redrawn
// in place: one per file in flight plus an optional footer. Finished lines are
// printed above it and scroll away like normal output.
//
// A row's render function is called with the region locked, so it must not
// print through the region itself.
type liveRegion struct {
	mu           sync.Mutex
	rows         []*liveRow
	footerRow    func() string
	drawn        int
	running      bool
	stopTicker   chan struct{}
	frame        int
	cursorHidden bool
}

var live = &liveRegion{}

// spinnerFrame is the current frame of the animation. For use inside a row.
func (l *liveRegion) spinnerFrame() string {
	set := frames

	if !tty.Unicode {
		set = asciiFrames
	}

	return orange(set[l.frame%len(set)])
}

func (l *liveRegion) add(render func() string) *liveRow {
	l.mu.Lock()
	defer l.mu.Unlock()

	row := &liveRow{render: render}

	l.rows = append(l.rows, row)
	l.start()

	return row
}

func (l *liveRegion) remove(row *liveRow) {
	if row == nil {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	for i, existing := range l.rows {
		if existing == row {
			l.rows = append(l.rows[:i:i], l.rows[i+1:]...)
			break
		}
	}

	if len(l.rows) == 0 && l.footerRow == nil {
		l.stopLocked()
	} else {
		l.draw()
	}
}

func (l *liveRegion) footer(render func() string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.footerRow = render

	if render != nil {
		l.start()
	} else if len(l.rows) == 0 {
		l.stopLocked()
	}
}

// above prints a permanent line above the region.
func (l *liveRegion) above(line string, stream io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.running {
		fmt.Fprintln(stream, line)
		return
	}

	l.clear()
	fmt.Fprintln(stream, line)
	l.draw()
}

// write sends raw bytes to a stream without the region drawing in between.
func (l *liveRegion) write(text string, stream io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.running {
		io.WriteString(stream, text)
		return
	}

	l.clear()
	io.WriteString(stream, text)
	l.draw()
}

func (l *liveRegion) stop() {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.stopLocked()
}

func (l *liveRegion) stopLocked() {
	if l.running {
		close(l.stopTicker)
		l.running = false
	}

	l.clear()
	l.rows = nil
	l.footerRow = nil

	if l.cursorHidden {
		io.WriteString(os.Stderr, "\x1b[?25h")
		l.cursorHidden = false
	}
}

func (l *liveRegion) start() {
	if !tty.Live || l.running {
		return
	}

	io.WriteString(os.Stderr, "\x1b[?25l")
	l.cursorHidden = true
	l.running = true
	l.stopTicker = make(chan struct{})

	go func(stop chan struct{}) {
		ticker := time.NewTicker(80 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				l.mu.Lock()

				if l.running && l.stopTicker == stop {
					l.frame++
					l.draw()
				}

				l.mu.Unlock()
			}
		}
	}(l.stopTicker)

	l.draw()
}

func (l *liveRegion) clear() {
	if l.drawn > 0 {
		fmt.Fprintf(os.Stderr, "\x1b[%dA\x1b[0J", l.drawn)
		l.drawn = 0
	} else if l.running {
		io.WriteString(os.Stderr, "\r\x1b[0J")
	}
}

func (l *liveRegion) draw() {
	if !l.running {
		return
	}

	columns, rows, err := term.GetSize(int(os.Stderr.Fd()))

	if err != nil || columns <= 0 {
		columns, rows = 80, 24
	}

	// Never taller than the window: the rest is summed up in one line.
	room := max(1, rows-4)
	lines := []string{}

	for i, row := range l.rows {
		if i >= room {
			break
		}

		lines = append(lines, row.render())
	}

	if len(l.rows) > room {
		lines = append(lines, dim(fmt.Sprintf("  … and %d more", len(l.rows)-room)))
	}

	if l.footerRow != nil {
		lines = append(lines, l.footerRow())
	}

	l.clear()

	if len(lines) == 0 {
		return
	}

	// A wrapped line would break the cursor arithmetic, so lines are cut.
	for i, line := range lines {
		lines[i] = cut(line, columns-1)
	}

	io.WriteString(os.Stderr, strings.Join(lines, "\n")+"\n")
	l.drawn = len(lines)
}

var ansiSplit = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// cut shortens a line that may contain colour codes to a visible width.
func cut(line string, size int) string {
	if width(line) <= size {
		return line
	}

	var result strings.Builder
	visible := 0
	rest := line

	for rest != "" {
		if loc := ansiSplit.FindStringIndex(rest); loc != nil && loc[0] == 0 {
			result.WriteString(rest[:loc[1]])
			rest = rest[loc[1]:]
			continue
		}

		if visible >= size-1 {
			return result.String() + "…\x1b[0m"
		}

		char, length := utf8.DecodeRuneInString(rest)

		result.WriteRune(char)
		rest = rest[length:]
		visible++
	}

	return result.String()
}

// restoreTerminal brings the cursor back if the region is still up.
func restoreTerminal() {
	live.stop()
}

// Spinner is one spinning line. Without a terminal it prints the outcome only.
type Spinner struct {
	mu   sync.Mutex
	text string
	row  *liveRow
}

func spinner(text string) *Spinner {
	s := &Spinner{text: text}

	if tty.Live && !tty.JSON {
		s.row = live.add(func() string {
			s.mu.Lock()
			defer s.mu.Unlock()

			return live.spinnerFrame() + " " + s.text
		})
	} else {
		debug(text)
	}

	return s
}

func (s *Spinner) end(line string, print bool) {
	if s.row != nil {
		live.remove(s.row)
		s.row = nil
	}

	if print && !tty.JSON && !tty.Quiet {
		live.above(line, os.Stderr)
	}
}

func (s *Spinner) update(text string) {
	s.mu.Lock()
	s.text = text
	s.mu.Unlock()
}

func (s *Spinner) succeed(text string) {
	s.end(symOK()+" "+text, true)
}

func (s *Spinner) stop() {
	s.end("", false)
}

// stdin is shared, so that a line read for one question does not swallow the next.
var stdin = bufio.NewReader(os.Stdin)

// waitForEnter waits for Enter. Returns at once when stdin is not a terminal.
func waitForEnter(ctx context.Context) error {
	if !isTerminal(os.Stdin) {
		return nil
	}

	done := make(chan struct{})

	go func() {
		stdin.ReadString('\n')
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
