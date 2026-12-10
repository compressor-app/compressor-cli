package cli

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

var testSpec = []Flag{
	{Name: "output", Short: "o", Type: String},
	{Name: "recursive", Short: "r", Type: Boolean},
	{Name: "in-place", Short: "i", Type: Boolean, Aliases: []string{"overwrite"}},
	{Name: "concurrency", Short: "c", Type: Number},
	{Name: "format", Short: "f", Type: List},
	{Name: "level", Type: String, Choices: []string{"medium", "high", "ultra"}},
	{Name: "no-download", Type: Boolean},
	{Name: "color", Type: Boolean},
}

func mustParse(t *testing.T, argv ...string) (Flags, []string) {
	t.Helper()

	flags, positionals, err := Parse(argv, testSpec)

	if err != nil {
		t.Fatalf("Parse(%v): %v", argv, err)
	}

	return flags, positionals
}

func wantError(t *testing.T, err error, part string) {
	t.Helper()

	if err == nil {
		t.Fatalf("expected an error with %q, got none", part)
	}

	var usageError *UsageError

	text := err.Error()

	if errors.As(err, &usageError) {
		text = usageError.Message + " " + usageError.Hint
	}

	if !strings.Contains(text, part) {
		t.Fatalf("expected an error with %q, got %q", part, text)
	}
}

func equal(t *testing.T, got, want any) {
	t.Helper()

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}

func TestParseForms(t *testing.T) {
	flags, positionals := mustParse(t, "a.jpg", "-ri", "-o", "out", "--concurrency=8", "-c4", "b.jpg")

	equal(t, positionals, []string{"a.jpg", "b.jpg"})
	equal(t, flags, Flags{"recursive": true, "in-place": true, "output": "out", "concurrency": 4.0})
}

func TestParseRepeatedAndNegated(t *testing.T) {
	flags, _ := mustParse(t, "-f", "webp", "--format", "mp4", "--no-color", "--no-download")

	equal(t, flags.List("format"), []string{"webp", "mp4"})
	equal(t, flags["color"], false)
	equal(t, flags["no-download"], true)
}

func TestParseDashes(t *testing.T) {
	_, positionals := mustParse(t, "-", "--", "-r", "--x")

	equal(t, positionals, []string{"-", "-r", "--x"})

	flags, _ := mustParse(t, "-o", "-")

	equal(t, flags["output"], "-")
}

func TestParseAliases(t *testing.T) {
	flags, _ := mustParse(t, "--overwrite")

	equal(t, flags["in-place"], true)
}

func TestParseUnknownFlag(t *testing.T) {
	_, _, err := Parse([]string{"--fromat", "webp"}, testSpec)

	var usageError *UsageError

	if !errors.As(err, &usageError) {
		t.Fatalf("expected a usage error, got %v", err)
	}

	equal(t, usageError.Hint, "Did you mean --format?")
}

func TestParseRejects(t *testing.T) {
	for _, test := range []struct {
		argv []string
		part string
	}{
		{[]string{"--output"}, "needs a value"},
		{[]string{"--output", "--recursive"}, "needs a value"},
		{[]string{"-c", "many"}, "must be a number"},
		{[]string{"--level", "max"}, "one of: medium, high, ultra"},
	} {
		_, _, err := Parse(test.argv, testSpec)

		wantError(t, err, test.part)
	}
}

func TestSuggestion(t *testing.T) {
	equal(t, suggestion("logn", []string{"login", "logout"}, ""), "Did you mean login?")
	equal(t, suggestion("zzzzzz", []string{"login", "logout"}, ""), "")
}

func TestPairs(t *testing.T) {
	result, err := pairs([]string{"Cache-Control=max-age=60", "a:b"}, "--x")

	if err != nil {
		t.Fatal(err)
	}

	equal(t, toJSON(result), `{"Cache-Control":"max-age=60","a":"b"}`)

	if _, err := pairs([]string{"nope"}, "--x"); err == nil {
		t.Fatal("expected an error")
	}

	if result, _ := pairs(nil, "--x"); result != nil {
		t.Fatal("expected nothing for no values")
	}
}
