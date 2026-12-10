package cli

import (
	"encoding/json"
	"testing"
)

func builder(t *testing.T, flags Flags) *OptionsBuilder {
	t.Helper()

	result, err := newOptionsBuilder(flags)

	if err != nil {
		t.Fatal(err)
	}

	return result
}

// same compares what is sent with what is expected, whatever the order of the keys.
func same(t *testing.T, got *OM, want string) {
	t.Helper()

	var a, b any

	if err := json.Unmarshal([]byte(toJSON(got)), &a); err != nil {
		t.Fatal(err)
	}

	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatal(err)
	}

	if !jsonEqual(a, b) {
		t.Fatalf("got  %s\nwant %s", toJSON(got), want)
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)

	return string(x) == string(y)
}

func builderError(t *testing.T, flags Flags, part string) {
	t.Helper()

	_, err := newOptionsBuilder(flags)

	wantError(t, err, part)
}

func TestOptionsEmpty(t *testing.T) {
	b := builder(t, Flags{})

	same(t, b.Build("a.jpg", false), `{}`)
	equal(t, b.Detached, false)
	equal(t, b.Transforms, false)
}

func TestOptionsByKind(t *testing.T) {
	b := builder(t, Flags{"level": "ultra", "format": []string{"webp", "mp4"}, "codec": "av1", "width": 1280.0})

	same(t, b.Build("a.jpg", false), `{"image":{"compression":"ultra","output":{"format":"webp"},"resize":{"width":1280}}}`)
	same(t, b.Build("a.mov", false), `{"video":{"compression":"ultra","output":{"format":"mp4","codec":"av1"},"resize":{"width":1280}}}`)
	same(t, b.Build("a.wav", false), `{"audio":{"compression":"ultra"}}`)
	equal(t, b.Transforms, true)

	equal(t, builder(t, Flags{"level": "medium"}).Build("download", true).Keys(), []string{"image", "video", "audio", "document"})
}

func TestOptionsResize(t *testing.T) {
	b := builder(t, Flags{"resize": "800x600", "mode": "exact", "gravity": "top", "background": "blur", "upscale": true})

	same(t, b.Build("a.png", false), `{"image":{"resize":{"width":800,"height":600,"background":"blur","gravity":"top"}}}`)
	same(t, b.Build("a.mp4", false), `{"video":{"resize":{"width":800,"height":600,"mode":"exact","upscale":true}}}`)

	same(t, builder(t, Flags{"resize": "1600x"}).Build("a.png", false), `{"image":{"resize":{"width":1600}}}`)
	same(t, builder(t, Flags{"resize": "x900"}).Build("a.png", false), `{"image":{"resize":{"height":900}}}`)
	builderError(t, Flags{"resize": "big"}, "WIDTHxHEIGHT")
	builderError(t, Flags{"mode": "cover"}, "need a size")
}

func TestOptionsStoreAndWebhook(t *testing.T) {
	b := builder(t, Flags{
		"store":        "abcdefghij",
		"store-bucket": "assets",
		"store-path":   "img/",
		"store-header": []string{"Cache-Control=max-age=60"},
		"webhook":      "https://example.com/hook",
		"header":       []string{"Authorization=Bearer x"},
	})

	equal(t, b.Detached, true)
	equal(t, b.Stored, true)
	same(t, b.Build("a.png", true), `{"store":{"id":"abcdefghij","bucket":"assets","path":"img/a.png","headers":{"Cache-Control":"max-age=60"}},"webhook":{"url":"https://example.com/hook"},"headers":{"Authorization":"Bearer x"}}`)

	// Below a folder in the bucket, a converted file is stored under its new extension.
	converted := builder(t, Flags{"store": "abcdefghij", "store-bucket": "assets", "store-path": "img/", "format": []string{"webp"}})

	same(t, converted.Build("a.png", false), `{"image":{"output":{"format":"webp"}},"store":{"id":"abcdefghij","bucket":"assets","path":"img/a.webp"}}`)

	if b.Build("a.png", false).Has("headers") {
		t.Fatal("headers are only for URLs")
	}

	builderError(t, Flags{"store": "abcdefghij"}, "--store-bucket")
	builderError(t, Flags{"store-bucket": "x"}, "needs --store")
}

func TestOptionsOverrides(t *testing.T) {
	b := builder(t, Flags{
		"level":   "high",
		"options": `{"image":{"resize":{"width":100}}}`,
		"set":     []string{"image.resize.mode=cover", "image.resize.width=200", "async=true"},
	})

	same(t, b.Build("a.png", false), `{"image":{"compression":"high","resize":{"width":200,"mode":"cover"}},"async":true}`)
	equal(t, b.Detached, true)

	builderError(t, Flags{"options": "{nope"}, "not valid JSON")
	builderError(t, Flags{"set": []string{"__proto__.x=1"}}, "not a valid option path")
}

func TestOptionsFormats(t *testing.T) {
	builderError(t, Flags{"format": []string{"gif"}}, `does not know "gif"`)
	builderError(t, Flags{"format": []string{"webp", "avif"}}, "two image formats")
	same(t, builder(t, Flags{"format": []string{"jpg,webm"}}).Build("a.png", false), `{"image":{"output":{"format":"jpeg"}}}`)
}

func TestKindOf(t *testing.T) {
	equal(t, kindOf("A.JPG"), "image")
	equal(t, kindOf("clip.mov"), "video")
	equal(t, kindOf("notes.txt"), "")
}
