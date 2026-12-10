package cli

// A small argument parser: long and short flags, --key=value, --no-key,
// grouped short flags, repeatable flags and -- to end the flags.

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

const (
	Boolean = "boolean"
	String  = "string"
	Number  = "number"
	List    = "list"
)

// Flag describes one option of a command.
type Flag struct {
	Name  string
	Short string
	Type  string
	// One line for the help text.
	Desc string
	// Shown after the flag in the help text, such as <dir>.
	Value string
	// Heading the flag is listed under in the help text.
	Group string
	// Other spellings that are accepted but not listed.
	Aliases []string
	// The allowed values.
	Choices []string
	Hidden  bool
}

// Flags holds what was given: bool, string, float64 or []string per flag name.
type Flags map[string]any

func (f Flags) Has(name string) bool {
	_, ok := f[name]

	return ok
}

// True reports whether a boolean flag was switched on.
func (f Flags) True(name string) bool {
	value, _ := f[name].(bool)

	return value
}

// False reports whether a boolean flag was switched off with --no-….
func (f Flags) False(name string) bool {
	value, ok := f[name].(bool)

	return ok && !value
}

func (f Flags) Str(name string) (string, bool) {
	value, ok := f[name].(string)

	return value, ok
}

func (f Flags) Num(name string) (float64, bool) {
	value, ok := f[name].(float64)

	return value, ok
}

func (f Flags) List(name string) []string {
	value, _ := f[name].([]string)

	return value
}

// Truthy is JavaScript's idea of "set": true, a number, or a string that is not empty.
func (f Flags) Truthy(name string) bool {
	switch value := f[name].(type) {
	case bool:
		return value
	case string:
		return value != ""
	case float64:
		return value != 0
	case []string:
		return true
	}

	return false
}

// UsageError is a mistake in how the command was called. Exit code 2.
type UsageError struct {
	Message string
	Hint    string
}

func (e *UsageError) Error() string {
	return e.Message
}

func usage(message string, hint ...string) *UsageError {
	err := &UsageError{Message: message}

	if len(hint) > 0 {
		err.Hint = hint[0]
	}

	return err
}

var negativeNumber = regexp.MustCompile(`^-\d`)

// Parse splits the arguments into flags and positionals.
func Parse(argv []string, spec []Flag) (Flags, []string, error) {
	byName := map[string]*Flag{}
	byShort := map[string]*Flag{}
	var names []string

	for i := range spec {
		flag := &spec[i]

		byName[flag.Name] = flag
		names = append(names, flag.Name)

		for _, alias := range flag.Aliases {
			byName[alias] = flag
			names = append(names, alias)
		}

		if flag.Short != "" {
			byShort[flag.Short] = flag
		}
	}

	flags := Flags{}
	positionals := []string{}

	// given is nil when the flag stood alone, without a value.
	assign := func(flag *Flag, given *string, shown string) error {
		if flag.Type == Boolean {
			if given == nil {
				flags[flag.Name] = true

				return nil
			}

			raw := *given

			flags[flag.Name] = raw == "true" || raw == "1" || raw == "yes"

			if !contains([]string{"true", "false", "1", "0", "yes", "no"}, raw) {
				return usage(fmt.Sprintf("%s does not take a value", shown))
			}

			return nil
		}

		if given == nil {
			hint := ""

			if flag.Value != "" {
				hint = fmt.Sprintf(": %s %s", shown, flag.Value)
			}

			return usage(fmt.Sprintf("%s needs a value%s", shown, hint))
		}

		raw := *given

		if len(flag.Choices) > 0 && flag.Type != List && !contains(flag.Choices, raw) {
			return usage(fmt.Sprintf("%s must be one of: %s", shown, strings.Join(flag.Choices, ", ")), suggestion(raw, flag.Choices, ""))
		}

		switch flag.Type {
		case Number:
			value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)

			if err != nil || math.IsInf(value, 0) || math.IsNaN(value) {
				return usage(fmt.Sprintf("%s must be a number, got %q", shown, raw))
			}

			flags[flag.Name] = value
		case List:
			flags[flag.Name] = append(flags.List(flag.Name), raw)
		default:
			flags[flag.Name] = raw
		}

		return nil
	}

	for index := 0; index < len(argv); index++ {
		arg := argv[index]

		if arg == "--" {
			positionals = append(positionals, argv[index+1:]...)
			break
		}

		// A lone dash means standard input.
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			positionals = append(positionals, arg)
			continue
		}

		if strings.HasPrefix(arg, "--") {
			name := arg[2:]
			var inline *string

			if equals := strings.Index(arg, "="); equals != -1 {
				name = arg[2:equals]
				value := arg[equals+1:]
				inline = &value
			}

			flag := byName[name]

			if flag == nil && strings.HasPrefix(name, "no-") {
				if positive := byName[name[3:]]; positive != nil && positive.Type == Boolean {
					flags[positive.Name] = false
					continue
				}
			}

			if flag == nil {
				// --Format and --out_dir are understood.
				flag = byName[strings.ReplaceAll(strings.ToLower(name), "_", "-")]
			}

			if flag == nil {
				return nil, nil, usage(fmt.Sprintf("Unknown option --%s", name), suggestion(name, names, "--"))
			}

			shown := "--" + name

			if flag.Type == Boolean || inline != nil {
				if err := assign(flag, inline, shown); err != nil {
					return nil, nil, err
				}

				continue
			}

			if index+1 >= len(argv) {
				return nil, nil, assign(flag, nil, shown)
			}

			next := argv[index+1]

			if strings.HasPrefix(next, "-") && next != "-" && !negativeNumber.MatchString(next) {
				return nil, nil, assign(flag, nil, shown)
			}

			if err := assign(flag, &next, shown); err != nil {
				return nil, nil, err
			}

			index++

			continue
		}

		// Short flags: -r, -rf, -o file, -ofile, -c4.
		letters := []rune(arg[1:])

		for position := 0; position < len(letters); position++ {
			letter := string(letters[position])
			flag := byShort[letter]

			if flag == nil {
				return nil, nil, usage(fmt.Sprintf("Unknown option -%s", letter))
			}

			if flag.Type == Boolean {
				flags[flag.Name] = true
				continue
			}

			shown := "-" + letter
			rest := string(letters[position+1:])

			if rest != "" {
				rest = strings.TrimPrefix(rest, "=")

				if err := assign(flag, &rest, shown); err != nil {
					return nil, nil, err
				}
			} else if index+1 >= len(argv) {
				return nil, nil, assign(flag, nil, shown)
			} else {
				next := argv[index+1]

				if err := assign(flag, &next, shown); err != nil {
					return nil, nil, err
				}

				index++
			}

			break
		}
	}

	return flags, positionals, nil
}

// suggestion is "Did you mean …?" for a mistyped word, or "" when nothing is close.
func suggestion(word string, candidates []string, prefix string) string {
	best := ""
	bestDistance := math.MaxInt

	for _, candidate := range candidates {
		distance := levenshtein(strings.ToLower(word), strings.ToLower(candidate))

		if distance < bestDistance {
			best = candidate
			bestDistance = distance
		}
	}

	limit := len([]rune(word)) / 3

	if limit < 2 {
		limit = 2
	}

	if best != "" && bestDistance <= limit {
		return fmt.Sprintf("Did you mean %s%s?", prefix, best)
	}

	return ""
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	previous := make([]int, len(rb)+1)

	for i := range previous {
		previous[i] = i
	}

	for i := 1; i <= len(ra); i++ {
		current := make([]int, len(rb)+1)
		current[0] = i

		for j := 1; j <= len(rb); j++ {
			cost := 1

			if ra[i-1] == rb[j-1] {
				cost = 0
			}

			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}

		previous = current
	}

	return previous[len(rb)]
}

// pairs reads key=value pairs from a repeatable flag. nil when there are none.
func pairs(values []string, flag string) (*OM, error) {
	if len(values) == 0 {
		return nil, nil
	}

	result := NewOM()

	for _, value := range values {
		separator := strings.IndexAny(value, "=:")

		if separator < 1 {
			return nil, usage(fmt.Sprintf("%s takes key=value, got %q", flag, value))
		}

		result.Set(strings.TrimSpace(value[:separator]), strings.TrimSpace(value[separator+1:]))
	}

	return result, nil
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}

	return false
}
