package cli

import (
	"os"
	"path/filepath"
	"testing"
)

var testWalk = WalkOptions{Suffix: ".min"}

func testTree(t *testing.T) string {
	t.Helper()

	root := t.TempDir()

	for _, name := range []string{"a.png", "b.jpg", "b.min.jpg", "notes.txt", ".hidden.png", "sub/c.mp4", "sub/deep/d.pdf", "node_modules/x/e.png"} {
		path := filepath.Join(root, filepath.FromSlash(name))

		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return root
}

func collected(t *testing.T, args []string, options WalkOptions) ([]string, []*Input, int) {
	t.Helper()

	inputs, ignored, err := collectInputs(args, options)

	if err != nil {
		t.Fatal(err)
	}

	names := []string{}

	for _, input := range inputs {
		names = append(names, input.Relative)
	}

	return names, inputs, ignored
}

func TestCollectInputs(t *testing.T) {
	root := testTree(t)

	names, _, ignored := collected(t, []string{root}, testWalk)

	equal(t, names, []string{"a.png", "b.jpg"})
	equal(t, ignored, 2)

	recursive := testWalk
	recursive.Recursive = true

	names, _, _ = collected(t, []string{root}, recursive)
	equal(t, names, []string{"a.png", "b.jpg", "sub/c.mp4", "sub/deep/d.pdf"})

	kinds := recursive
	kinds.Kinds = []string{"video", "document"}
	names, _, _ = collected(t, []string{root}, kinds)
	equal(t, names, []string{"sub/c.mp4", "sub/deep/d.pdf"})

	include := recursive
	include.Include = []string{"*.png"}
	names, _, _ = collected(t, []string{root}, include)
	equal(t, names, []string{"a.png"})

	exclude := recursive
	exclude.Exclude = []string{"sub/**"}
	names, _, _ = collected(t, []string{root}, exclude)
	equal(t, names, []string{"a.png", "b.jpg"})

	all := testWalk
	all.All, all.Hidden = true, true
	names, _, _ = collected(t, []string{root}, all)
	equal(t, names, []string{".hidden.png", "a.png", "b.jpg", "notes.txt"})
}

func TestCollectNamedFilesAndURLs(t *testing.T) {
	root := testTree(t)

	_, inputs, _ := collected(t, []string{filepath.Join(root, "notes.txt"), filepath.Join(root, "b.min.jpg"), "https://example.com/img/hero.png?sig=secret", "-"}, testWalk)

	types := []string{}

	for _, input := range inputs {
		types = append(types, input.Type)
	}

	equal(t, types, []string{"file", "file", "url", "stdin"})
	equal(t, inputs[2].Name, "hero.png")
	equal(t, inputs[2].Label, "example.com/img/hero.png")
}

func TestCollectPatterns(t *testing.T) {
	root := testTree(t)

	names, _, _ := collected(t, []string{filepath.ToSlash(root) + "/**/*.{mp4,pdf}"}, testWalk)
	equal(t, names, []string{"sub/c.mp4", "sub/deep/d.pdf"})

	_, _, err := collectInputs([]string{filepath.ToSlash(root) + "/*.gif"}, testWalk)
	wantError(t, err, "No files match")

	_, _, err = collectInputs([]string{filepath.Join(root, "nope.png")}, testWalk)
	wantError(t, err, "no such file")
}

func TestOutputPaths(t *testing.T) {
	file := &Input{Type: "file", Source: "photos/a.jpg", Label: "photos/a.jpg", Name: "a.jpg", Relative: "sub/a.jpg", Size: 1, Explicit: true}
	link := &Input{Type: "url", Source: "https://example.com/a.jpg", Label: "photos/a.jpg", Name: "a.jpg", Relative: "sub/a.jpg", Size: 1, Explicit: true}
	plan := func(change func(*OutputPlan)) *OutputPlan {
		result := &OutputPlan{Suffix: ".min"}

		if change != nil {
			change(result)
		}

		return result
	}

	equal(t, outputPath(file, plan(nil), "jpeg", "jpeg"), filepath.Join("photos", "a.min.jpg"))
	equal(t, outputPath(file, plan(nil), "jpeg", "webp"), filepath.Join("photos", "a.webp"))
	equal(t, outputPath(file, plan(func(p *OutputPlan) { p.InPlace = true }), "jpeg", "webp"), filepath.Join("photos", "a.webp"))
	equal(t, outputPath(file, plan(func(p *OutputPlan) { p.InPlace = true }), "jpeg", "jpeg"), filepath.Join("photos", "a.jpg"))
	equal(t, outputPath(file, plan(func(p *OutputPlan) { p.Directory = "out" }), "jpeg", "avif"), filepath.Join("out", "sub", "a.avif"))
	equal(t, outputPath(file, plan(func(p *OutputPlan) { p.File = "x/y.bin" }), "jpeg", "avif"), "x/y.bin")
	equal(t, outputPath(link, plan(nil), "jpeg", "jpeg"), "a.jpg")

	equal(t, withFormat("a.jpeg", "png", "jpeg"), "a.jpeg")
	equal(t, withFormat("a", "", "pdf"), "a.pdf")
}

func TestGlobs(t *testing.T) {
	for _, test := range []struct {
		glob, path string
		want       bool
	}{
		{"*.png", "a.png", true},
		{"*.png", "sub/a.png", false},
		{"**/*.png", "a.png", true},
		{"**/*.png", "x/y/a.PNG", true},
		{"img?.{jpg,png}", "img1.jpg", true},
	} {
		if got := globToRegexp(test.glob).MatchString(test.path); got != test.want {
			t.Errorf("%s on %s: got %v", test.glob, test.path, got)
		}
	}
}

func TestURLNames(t *testing.T) {
	equal(t, urlName("https://x.test/a/b%20c.png?x=1"), "b c.png")
	equal(t, urlName("https://x.test/"), "download")
	equal(t, urlName("https://x.test/.."), "download")
}
