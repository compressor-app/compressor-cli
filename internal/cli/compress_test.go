package cli

import (
	"context"
	"path/filepath"
	"testing"
)

func testRunner(t *testing.T, flags Flags, inputs []*Input) *Runner {
	t.Helper()
	t.Setenv("CMPSR_CONFIG_DIR", t.TempDir())

	ctx, err := newCtx(flags, context.Background())

	if err != nil {
		t.Fatal(err)
	}

	runner, err := newRunner(flags, ctx, len(inputs), nil)

	if err != nil {
		t.Fatal(err)
	}

	runner.Reserve(inputs)

	return runner
}

func fileInput(path string) *Input {
	return &Input{Type: "file", Source: path, Label: path, Name: filepath.Base(path), Relative: filepath.Base(path), Size: 1}
}

// Two inputs that would be written to the same file keep the extension of
// their source, so no result replaces another one.
func TestResultsNeverShareAName(t *testing.T) {
	inputs := []*Input{fileInput("in/a.3gp"), fileInput("in/a.m4v"), fileInput("in/a.mp4"), fileInput("in/b.mov")}
	runner := testRunner(t, Flags{"out-dir": "out"}, inputs)

	equal(t, runner.target(inputs[0], "3gp", "mp4"), filepath.Join("out", "a.3gp.mp4"))
	equal(t, runner.target(inputs[1], "m4v", "mp4"), filepath.Join("out", "a.m4v.mp4"))
	equal(t, runner.target(inputs[2], "mp4", "mp4"), filepath.Join("out", "a.mp4"))
	// Nothing else is called b: the short name stays.
	equal(t, runner.target(inputs[3], "mov", "mp4"), filepath.Join("out", "b.mp4"))
}

func TestInPlaceConversionLeavesANeighbourAlone(t *testing.T) {
	inputs := []*Input{fileInput("in/a.tiff"), fileInput("in/a.jpg")}
	runner := testRunner(t, Flags{"in-place": true}, inputs)

	equal(t, runner.target(inputs[0], "tiff", "jpeg"), filepath.Join("in", "a.tiff.jpg"))
	equal(t, runner.target(inputs[1], "jpeg", "jpeg"), filepath.Join("in", "a.jpg"))
}

func TestSameNameInDifferentFoldersIsNoClash(t *testing.T) {
	inputs := []*Input{fileInput("one/a.png"), fileInput("two/a.gif")}
	runner := testRunner(t, Flags{"format": []string{"webp"}}, inputs)

	equal(t, runner.target(inputs[0], "png", "webp"), filepath.Join("one", "a.webp"))
	equal(t, runner.target(inputs[1], "gif", "webp"), filepath.Join("two", "a.webp"))
}

func TestStoredObjectsAreNamedAfterTheirFormat(t *testing.T) {
	inputs := []*Input{
		{Type: "file", Source: "in/a.png", Name: "a.png", Relative: "a.png"},
		{Type: "file", Source: "in/a.gif", Name: "a.gif", Relative: "a.gif"},
		{Type: "file", Source: "in/sub/t.wav", Name: "t.wav", Relative: "sub/t.wav"},
		{Type: "file", Source: "in/sub/d.pdf", Name: "d.pdf", Relative: "sub/d.pdf"},
	}

	flags := Flags{"store": "abcdefghij", "store-bucket": "b", "store-path": "img/", "format": []string{"webp", "opus"}}
	runner := testRunner(t, flags, inputs)
	want := []string{"img/a.png.webp", "img/a.gif.webp", "img/sub/t.opus", "img/sub/d.pdf"}

	for i, input := range inputs {
		options := runner.builder.Build(input.Name, false, runner.storeName(input))
		path, _ := options.Obj("store").Str("path")

		equal(t, path, want[i])
	}
}

func TestOutputOptionsAreRefusedWhereNothingComesBack(t *testing.T) {
	t.Setenv("CMPSR_CONFIG_DIR", t.TempDir())

	ctx, err := newCtx(Flags{}, context.Background())

	if err != nil {
		t.Fatal(err)
	}

	_, err = newRunner(Flags{"store": "abcdefghij", "store-bucket": "b", "output": "x.png"}, ctx, 1, nil)
	wantError(t, err, "--store writes the result to your own storage")

	_, err = newRunner(Flags{"async": true, "in-place": true}, ctx, 1, nil)
	wantError(t, err, "nothing to save")
}

func TestUnusedFormats(t *testing.T) {
	photo := []*Input{fileInput("a.jpg")}

	equal(t, len(testRunner(t, Flags{"format": []string{"pdf"}}, photo).UnusedFormats(photo)), 1)
	equal(t, len(testRunner(t, Flags{"format": []string{"webp"}}, photo).UnusedFormats(photo)), 0)

	// A file of an unknown kind may be anything: say nothing.
	mixed := []*Input{fileInput("a.jpg"), fileInput("download")}

	equal(t, len(testRunner(t, Flags{"format": []string{"pdf"}}, mixed).UnusedFormats(mixed)), 0)
}
