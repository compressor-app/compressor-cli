package cli

// From command-line flags to the options object of the API.
//
// The API takes one object per kind of file (image, video, audio, document)
// and uses the one that matches what it detects. The CLI has one set of
// flags for all kinds, so `--format webp --format mp4 --width 1280` does the
// right thing in a folder of mixed files: each flag goes to the kinds it is
// valid for.

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var kinds = []string{"image", "video", "audio", "document"}

var extensions = map[string][]string{
	"image":    {"jpg", "jpeg", "png", "gif", "webp", "avif", "heic", "heif", "tif", "tiff", "bmp", "svg", "ico", "jxl", "psd"},
	"video":    {"mp4", "mov", "webm", "mkv", "avi", "m4v", "wmv", "flv", "mpg", "mpeg", "3gp", "ogv", "ts", "mts"},
	"audio":    {"mp3", "wav", "flac", "aac", "m4a", "ogg", "opus", "wma", "aiff", "aif"},
	"document": {"pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "odt", "ods", "odp", "rtf", "pages", "numbers", "key"},
}

var kindByExtension = func() map[string]string {
	result := map[string]string{}

	for kind, list := range extensions {
		for _, extension := range list {
			result[extension] = kind
		}
	}

	return result
}()

// kindOf guesses the kind of a file from its name, "" when it cannot tell.
// The API decides from the content.
func kindOf(name string) string {
	return kindByExtension[strings.ToLower(strings.TrimPrefix(extname(name), "."))]
}

type knownFormat struct {
	kind   string
	format string
}

var formats = map[string]knownFormat{
	"jpeg": {"image", "jpeg"},
	"jpg":  {"image", "jpeg"},
	"png":  {"image", "png"},
	"webp": {"image", "webp"},
	"avif": {"image", "avif"},
	"mp4":  {"video", "mp4"},
	"webm": {"video", "webm"},
	"mp3":  {"audio", "mp3"},
	"opus": {"audio", "opus"},
	"pdf":  {"document", "pdf"},
}

// extensionOf is the file extension of an output format.
func extensionOf(format string) string {
	if format == "jpeg" {
		return "jpg"
	}

	return format
}

var (
	levels         = []string{"medium", "high", "ultra"}
	modes          = []string{"auto", "cover", "contain", "exact"}
	gravities      = []string{"center", "top-left", "top", "top-right", "right", "bottom-right", "bottom", "bottom-left", "left"}
	codecs         = []string{"h264", "av1", "vp8", "vp9"}
	storageClasses = []string{"standard", "reduced-redundancy", "standard-ia", "onezone-ia", "intelligent-tiering", "glacier", "deep-archive"}
)

var processingFlags = []Flag{
	{Name: "level", Short: "l", Type: String, Value: "<level>", Group: "Compression", Choices: levels, Aliases: []string{"compression"}, Desc: "How hard to compress: medium, high (default) or ultra"},
	{Name: "format", Short: "f", Type: List, Value: "<format>", Group: "Compression", Desc: "Convert to jpeg, png, webp, avif, mp4, webm, mp3, opus or pdf. Repeat for mixed folders"},
	{Name: "codec", Type: String, Value: "<codec>", Group: "Compression", Choices: codecs, Desc: "Video codec: h264 or av1 (mp4), vp8 or vp9 (webm)"},

	{Name: "resize", Type: String, Value: "<WxH>", Group: "Resizing", Desc: "Resize images and video: 1600x900, 1600x (width only) or x900"},
	{Name: "width", Short: "w", Type: Number, Value: "<px>", Group: "Resizing", Desc: "Target width in pixels"},
	{Name: "height", Short: "H", Type: Number, Value: "<px>", Group: "Resizing", Desc: "Target height in pixels"},
	{Name: "mode", Type: String, Value: "<mode>", Group: "Resizing", Choices: modes, Desc: "auto fits inside (default), cover crops, contain pads, exact stretches (video)"},
	{Name: "gravity", Type: String, Value: "<side>", Group: "Resizing", Choices: gravities, Desc: "Part of the image kept by --mode cover, such as top or bottom-right"},
	{Name: "background", Type: String, Value: "<color>", Group: "Resizing", Desc: "Padding for --mode contain: a hex colour, auto or blur"},
	{Name: "upscale", Type: Boolean, Group: "Resizing", Desc: "Allow video to be enlarged beyond its source size"},

	{Name: "store", Type: String, Value: "<id>", Group: "Your own storage", Aliases: []string{"store-id"}, Desc: "Write the result through this storage connector"},
	{Name: "store-bucket", Type: String, Value: "<name>", Group: "Your own storage", Aliases: []string{"bucket"}, Desc: "Target bucket, or container on Azure"},
	{Name: "store-path", Type: String, Value: "<path>", Group: "Your own storage", Desc: "Object path. Ends with / to keep each file's own name and folder"},
	{Name: "store-region", Type: String, Value: "<region>", Group: "Your own storage", Desc: "Region of the bucket"},
	{Name: "store-acl", Type: String, Value: "<acl>", Group: "Your own storage", Desc: "Access permissions of the object"},
	{Name: "store-class", Type: String, Value: "<class>", Group: "Your own storage", Choices: storageClasses, Desc: "Storage class (Amazon S3)"},
	{Name: "store-header", Type: List, Value: "<k=v>", Group: "Your own storage", Desc: "HTTP header stored with the object, such as Cache-Control=max-age=31536000"},
	{Name: "store-metadata", Type: List, Value: "<k=v>", Group: "Your own storage", Desc: "Custom metadata stored with the object"},
	{Name: "store-tag", Type: List, Value: "<k=v>", Group: "Your own storage", Desc: "Object tag (Amazon S3)"},

	{Name: "async", Type: Boolean, Group: "Delivery", Desc: "Queue the job and return its ID at once"},
	{Name: "webhook", Type: String, Value: "<url>", Group: "Delivery", Desc: "Send the result to this URL when the job is done"},
	{Name: "header", Type: List, Value: "<k=v>", Group: "Delivery", Desc: "HTTP header the API sends when it fetches a URL input"},

	{Name: "set", Type: List, Value: "<path=value>", Group: "Advanced", Desc: "Set any API option by path, such as image.resize.mode=cover"},
	{Name: "options", Type: String, Value: "<json|@file>", Group: "Advanced", Desc: "API options as JSON, or @file.json to read them from a file"},
}

type resizeOptions struct {
	width, height             *float64
	mode, gravity, background *string
	upscale                   *bool
}

func (r *resizeOptions) empty() bool {
	return r.width == nil && r.height == nil && r.mode == nil && r.gravity == nil && r.background == nil && r.upscale == nil
}

// OptionsBuilder holds the checked flags and builds the options of each input.
type OptionsBuilder struct {
	// Whether results are not expected back (--async or --webhook).
	Detached bool
	// Whether results go to the user's own storage.
	Stored bool
	// Whether the result may differ in more than size, so a larger file is still wanted.
	Transforms bool

	level                string
	formats              map[string]string
	codec                string
	resize               resizeOptions
	store                *OM
	storePathIsDirectory bool
	webhook              string
	async                bool
	headers              *OM
	overrides            *OM
}

var (
	resizePattern    = regexp.MustCompile(`(?i)^(\d+)?\s*[x×]\s*(\d+)?$`)
	widthOnlyPattern = regexp.MustCompile(`^(\d+)$`)
	hexColour        = regexp.MustCompile(`(?i)^#?[0-9a-f]{3,8}$`)
	jsonLiteral      = regexp.MustCompile(`(?s)^(true|false|null|-?\d+(\.\d+)?|\[.*\]|\{.*\}|".*")$`)
)

// newOptionsBuilder checks the flags once.
func newOptionsBuilder(flags Flags) (*OptionsBuilder, error) {
	b := &OptionsBuilder{formats: map[string]string{}, overrides: NewOM()}

	for _, raw := range flags.List("format") {
		for _, value := range strings.Split(raw, ",") {
			known, ok := formats[strings.TrimPrefix(strings.ToLower(strings.TrimSpace(value)), ".")]

			if !ok {
				return nil, usage(fmt.Sprintf("--format does not know %q", value), "Formats: jpeg, png, webp, avif (images), mp4, webm (video), mp3, opus (audio), pdf (documents)")
			}

			if current := b.formats[known.kind]; current != "" && current != known.format {
				return nil, usage(fmt.Sprintf("--format was given two %s formats: %s and %s", known.kind, current, known.format))
			}

			b.formats[known.kind] = known.format
		}
	}

	if resize, ok := flags.Str("resize"); ok {
		text := strings.TrimSpace(resize)
		match := resizePattern.FindStringSubmatch(text)

		if match == nil {
			if only := widthOnlyPattern.FindStringSubmatch(text); only != nil {
				match = []string{only[0], only[1], ""}
			}
		}

		if match == nil || (match[1] == "" && match[2] == "") {
			return nil, usage(fmt.Sprintf("--resize takes WIDTHxHEIGHT, such as 1600x900, 1600x or x900. Got %q", resize))
		}

		if match[1] != "" {
			value, _ := strconv.ParseFloat(match[1], 64)
			b.resize.width = &value
		}

		if match[2] != "" {
			value, _ := strconv.ParseFloat(match[2], 64)
			b.resize.height = &value
		}
	}

	if value, ok := flags.Num("width"); ok {
		b.resize.width = &value
	}

	if value, ok := flags.Num("height"); ok {
		b.resize.height = &value
	}

	for side, value := range map[string]*float64{"width": b.resize.width, "height": b.resize.height} {
		if value != nil && (*value != math.Trunc(*value) || *value < 1) {
			return nil, usage(fmt.Sprintf("--%s must be a whole number of pixels, 1 or more", side))
		}
	}

	if value, ok := flags.Str("mode"); ok {
		b.resize.mode = &value
	}

	if value, ok := flags.Str("gravity"); ok {
		b.resize.gravity = &value
	}

	if value, ok := flags.Str("background"); ok {
		b.resize.background = &value
	}

	if value, ok := flags["upscale"].(bool); ok {
		b.resize.upscale = &value
	}

	if b.resize.width == nil && b.resize.height == nil && !b.resize.empty() {
		return nil, usage("--mode, --gravity, --background and --upscale need a size: add --resize, --width or --height")
	}

	if id, ok := flags.Str("store"); ok {
		bucket, ok := flags.Str("store-bucket")

		if !ok {
			return nil, usage("--store needs --store-bucket <name>")
		}

		b.store = NewOM("id", id, "bucket", bucket)

		for _, part := range [][2]string{{"path", "store-path"}, {"region", "store-region"}, {"acl", "store-acl"}, {"class", "store-class"}} {
			if value, ok := flags.Str(part[1]); ok {
				b.store.Set(part[0], value)
			}
		}

		for _, part := range [][2]string{{"headers", "store-header"}, {"metadata", "store-metadata"}, {"tags", "store-tag"}} {
			values, err := pairs(flags.List(part[1]), "--"+part[1])

			if err != nil {
				return nil, err
			}

			if values != nil {
				b.store.Set(part[0], values)
			}
		}
	} else {
		for _, flag := range processingFlags {
			if strings.HasPrefix(flag.Name, "store-") && flags.Has(flag.Name) {
				return nil, usage(fmt.Sprintf("--%s needs --store <connector id>", flag.Name))
			}
		}
	}

	if options, ok := flags.Str("options"); ok {
		source := options

		if strings.HasPrefix(options, "@") {
			data, err := os.ReadFile(options[1:])

			if err != nil {
				return nil, usage("--options: cannot read " + options[1:])
			}

			source = string(data)
		}

		value, err := decodeOrdered([]byte(source))

		if err != nil {
			return nil, usage("--options is not valid JSON: " + err.Error())
		}

		object, ok := value.(*OM)

		if !ok {
			return nil, usage("--options must be a JSON object")
		}

		b.overrides = object
	}

	for _, entry := range flags.List("set") {
		separator := strings.Index(entry, "=")

		if separator < 1 {
			return nil, usage(fmt.Sprintf("--set takes path=value, such as image.resize.mode=cover. Got %q", entry))
		}

		if err := setPath(b.overrides, strings.TrimSpace(entry[:separator]), parseValue(entry[separator+1:])); err != nil {
			return nil, err
		}
	}

	headers, err := pairs(flags.List("header"), "--header")

	if err != nil {
		return nil, err
	}

	b.level, _ = flags.Str("level")
	b.codec, _ = flags.Str("codec")
	b.webhook, _ = flags.Str("webhook")
	b.async = flags.True("async")
	b.headers = headers

	if path, ok := flags.Str("store-path"); ok {
		b.storePathIsDirectory = strings.HasSuffix(path, "/")
	}

	overrideAsync, _ := b.overrides.Get("async")

	b.Detached = b.async || b.webhook != "" || overrideAsync == true || b.overrides.Has("webhook")
	b.Stored = b.store != nil || b.overrides.Has("store")
	b.Transforms = len(b.formats) > 0 || !b.resize.empty() || b.codec != ""

	for _, kind := range kinds {
		if section := b.overrides.Obj(kind); section != nil && (section.Has("resize") || section.Has("output")) {
			b.Transforms = true
		}
	}

	return b, nil
}

// Build returns the options for one input.
// Build makes the options of one file. storeName is the object name used
// below a --store-path that ends with a slash; without it the name of the
// file is used, with the extension of the format it is converted to.
func (b *OptionsBuilder) Build(name string, isURL bool, storeName ...string) *OM {
	guessed := kindOf(name)
	options := NewOM()

	// Each flag goes to every kind it is valid for. When the name tells the
	// kind of the file, only that kind is sent.
	for _, kind := range kinds {
		if guessed != "" && kind != guessed {
			continue
		}

		section := NewOM()

		if b.level != "" {
			section.Set("compression", b.level)
		}

		output := NewOM()

		if format := b.formats[kind]; format != "" {
			output.Set("format", format)
		}

		if kind == "video" && b.codec != "" {
			output.Set("codec", b.codec)
		}

		if output.Len() > 0 {
			section.Set("output", output)
		}

		r := b.resize

		if (kind == "image" || kind == "video") && (r.width != nil || r.height != nil) {
			resize := NewOM()

			if r.width != nil {
				resize.Set("width", *r.width)
			}

			if r.height != nil {
				resize.Set("height", *r.height)
			}

			if r.mode != nil {
				resize.Set("mode", *r.mode)
			}

			if r.background != nil {
				resize.Set("background", *r.background)
			}

			if kind == "image" {
				// `exact` is a video mode; an image is fitted inside instead.
				if r.mode != nil && *r.mode == "exact" {
					resize.Del("mode")
				}

				if r.gravity != nil {
					resize.Set("gravity", *r.gravity)
				}
			} else {
				// Video padding is a colour: `auto` and `blur` are for images.
				if r.background != nil && !hexColour.MatchString(*r.background) {
					resize.Del("background")
				}

				if r.upscale != nil {
					resize.Set("upscale", *r.upscale)
				}
			}

			section.Set("resize", resize)
		}

		if section.Len() > 0 {
			options.Set(kind, section)
		}
	}

	if b.store != nil {
		store := b.store.Clone()

		if b.storePathIsDirectory {
			path, _ := store.Str("path")

			object := withFormat(name, "", b.formats[guessed])

			if len(storeName) > 0 && storeName[0] != "" {
				object = storeName[0]
			}

			store.Set("path", strings.TrimLeft(path, "/")+object)
		}

		options.Set("store", store)
	}

	if b.webhook != "" {
		options.Set("webhook", NewOM("url", b.webhook))
	}

	if b.async {
		options.Set("async", true)
	}

	if isURL && b.headers != nil {
		options.Set("headers", b.headers)
	}

	return merge(options, b.overrides)
}

// parseValue reads true, 12 and {"a":1} as JSON values; anything else stays text.
func parseValue(raw string) any {
	text := strings.TrimSpace(raw)

	if jsonLiteral.MatchString(text) {
		if value, err := decodeOrdered([]byte(text)); err == nil {
			return value
		}
	}

	return text
}

func setPath(target *OM, path string, value any) error {
	keys := []string{}

	for _, key := range strings.Split(path, ".") {
		if key != "" {
			keys = append(keys, key)
		}
	}

	if len(keys) == 0 {
		return usage(fmt.Sprintf("--set: %q is not a valid option path", path))
	}

	for _, key := range keys {
		if key == "__proto__" || key == "constructor" || key == "prototype" {
			return usage(fmt.Sprintf("--set: %q is not a valid option path", path))
		}
	}

	node := target

	for _, key := range keys[:len(keys)-1] {
		child := node.Obj(key)

		if child == nil {
			child = NewOM()
			node.Set(key, child)
		}

		node = child
	}

	node.Set(keys[len(keys)-1], value)

	return nil
}

// merge lays extra over base, object by object.
func merge(base, extra *OM) *OM {
	result := base.Clone()

	for _, key := range extra.Keys() {
		value, _ := extra.Get(key)
		current := result.Obj(key)

		if object, ok := value.(*OM); ok && current != nil {
			result.Set(key, merge(current, object))
		} else {
			result.Set(key, value)
		}
	}

	return result
}
