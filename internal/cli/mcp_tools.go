package cli

// What the MCP server offers an assistant: the same work as `cmpsr compress`,
// `cmpsr jobs` and `cmpsr account`, described so that a model can call it.
//
// The tools run the code of the commands themselves, so a file compressed by
// an assistant is named, saved and counted exactly like one compressed by hand.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const mcpInstructions = "Compressor makes files smaller and converts them: images, video, audio and documents. " +
	"Use `compress` for local files, folders and URLs. Give absolute paths. " +
	"Originals are never changed unless you set in_place; by default each result is written next to its source as <name>.min.<ext>. " +
	"Every file counts against the monthly quota of the account by its original size; `get_account` shows what is left. " +
	"Large videos can take minutes: set async to true and follow the job with `get_job`. " +
	"If a tool says the user is not logged in, ask them to run `cmpsr login` in a terminal; you cannot do it for them."

const notLoggedIn = "Compressor is not connected to an account on this computer. Ask the user to run `cmpsr login` in a terminal " +
	"(it opens the browser to confirm), or to set COMPRESSOR_API_KEY in the configuration of this MCP server. Then try again."

// --- Arguments ----------------------------------------------------------------

func argText(args *OM, name string) (string, error) {
	value, _ := args.Get(name)

	if value == nil || value == "" {
		return "", nil
	}

	text, ok := value.(string)

	if !ok {
		return "", toolError("%s must be a string", name)
	}

	return text, nil
}

// argFlag returns nil when the argument was not given.
func argFlag(args *OM, name string) (*bool, error) {
	value, _ := args.Get(name)

	if value == nil {
		return nil, nil
	}

	flag, ok := value.(bool)

	if !ok {
		return nil, toolError("%s must be true or false", name)
	}

	return &flag, nil
}

// argCount returns 0 when the argument was not given.
func argCount(args *OM, name string) (float64, error) {
	value, _ := args.Get(name)

	if value == nil {
		return 0, nil
	}

	// Models sometimes send numbers as strings.
	if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(text), 64); err == nil {
			value = parsed
		}
	}

	number, ok := value.(float64)

	if !ok || number != math.Trunc(number) || number < 1 {
		return 0, toolError("%s must be a whole number above zero", name)
	}

	return number, nil
}

// argList takes a list, or a single value where a list was expected.
func argList(args *OM, name string) ([]string, error) {
	value, _ := args.Get(name)

	if value == nil {
		return nil, nil
	}

	items, ok := value.([]any)

	if !ok {
		items = []any{value}
	}

	list := []string{}

	for _, item := range items {
		text, ok := item.(string)

		if !ok || text == "" {
			return nil, toolError("%s must be a list of strings", name)
		}

		list = append(list, text)
	}

	if len(list) == 0 {
		return nil, nil
	}

	return list, nil
}

// localPath reads `~/Pictures` and relative paths as a person would type them.
func localPath(value string) string {
	if value == "~" || strings.HasPrefix(value, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, value[1:])
		}
	}

	if absolute, err := filepath.Abs(value); err == nil {
		return absolute
	}

	return value
}

func toolContext(args *OM, ctx context.Context) (*Ctx, error) {
	profile, err := argText(args, "profile")

	if err != nil {
		return nil, err
	}

	flags := Flags{}

	if profile != "" {
		flags["profile"] = profile
	}

	result, err := newCtx(flags, ctx)

	var usageError *UsageError

	if errors.As(err, &usageError) {
		return nil, toolError("%s", usageError.Message)
	}

	return result, err
}

var flagInText = regexp.MustCompile(`--(?:no-)?([a-z][a-z-]*)`)

// readable turns a message of the CLI, which speaks of flags, into one about arguments.
func readable(err *UsageError) *ToolInputError {
	message := err.Message

	if err.Hint != "" {
		message += " " + err.Hint
	}

	return toolError("%s", flagInText.ReplaceAllStringFunc(message, func(found string) string {
		switch name := strings.TrimPrefix(found, "--"); name {
		case "type":
			return "kinds"
		case "no-download":
			return "download"
		default:
			return strings.ReplaceAll(strings.TrimPrefix(name, "no-"), "-", "_")
		}
	}))
}

// toolFailure says an error so that the assistant can act on it.
func toolFailure(err error, ctx *Ctx) error {
	var authError *AuthError
	var inputError *ToolInputError
	var usageError *UsageError
	var apiError *APIError

	switch {
	case errors.As(err, &authError):
		return toolError("%s", notLoggedIn)
	case errors.As(err, &inputError):
		return inputError
	case errors.As(err, &usageError):
		return readable(usageError)
	case errors.As(err, &apiError) && apiError.Status == 401:
		return toolError("The API key was not accepted. %s", notLoggedIn)
	}

	explained := explain(err, ctx.AppURL)
	parts := []string{explained.Message}

	parts = append(parts, explained.Details...)

	if explained.Hint != "" {
		parts = append(parts, explained.Hint)
	}

	if explained.RequestID != "" {
		parts = append(parts, fmt.Sprintf("(%s %s)", explained.RequestKind, explained.RequestID))
	}

	return toolError("%s", strings.Join(parts, " "))
}

// --- compress -------------------------------------------------------------------

const compressSchema = `{
    "type": "object",
    "properties": {
        "inputs": {
            "type": "array",
            "items": { "type": "string" },
            "minItems": 1,
            "description": "Absolute paths of files or folders, and/or http(s) URLs. A folder contributes its images, video, audio and documents."
        },
        "level": { "type": "string", "enum": ["medium", "high", "ultra"], "description": "How hard to compress. high is the default and visually lossless for most files; ultra is smaller with some visible loss." },
        "format": {
            "type": "array",
            "items": { "type": "string", "enum": ["jpeg", "png", "webp", "avif", "mp4", "webm", "mp3", "opus", "pdf"] },
            "description": "Convert to this format. Usually one value. For a folder of mixed files give one per kind, such as [\"webp\", \"mp4\"]: each applies only to files of its kind."
        },
        "width": { "type": "integer", "minimum": 1, "description": "Resize images and video to this width in pixels. The height follows unless given." },
        "height": { "type": "integer", "minimum": 1, "description": "Resize images and video to this height in pixels. The width follows unless given." },
        "mode": { "type": "string", "enum": ["auto", "cover", "contain", "exact"], "description": "With width and height: auto fits inside the frame (default), cover fills it and crops, contain pads, exact stretches (video only)." },
        "gravity": { "type": "string", "enum": ["center", "top-left", "top", "top-right", "right", "bottom-right", "bottom", "bottom-left", "left"], "description": "Which part mode cover keeps." },
        "background": { "type": "string", "description": "What mode contain pads with: a hex colour such as #ffffff, auto or blur." },
        "codec": { "type": "string", "enum": ["h264", "av1", "vp8", "vp9"], "description": "Video codec: h264 or av1 for mp4, vp8 or vp9 for webm." },
        "output": { "type": "string", "description": "Where to write the result: a file path for one input, or a folder. Without output, out_dir or in_place, each result goes next to its source as <name>.min.<ext>." },
        "out_dir": { "type": "string", "description": "Write results to this folder, keeping the folder structure of the inputs." },
        "in_place": { "type": "boolean", "description": "Replace the original files. Only when the user asked to overwrite them." },
        "backup": { "type": "boolean", "description": "With in_place, keep each original as <name>.orig." },
        "suffix": { "type": "string", "description": "Added before the extension of a result. The default is .min" },
        "keep_larger": { "type": "boolean", "description": "Save a result even when it is not smaller than the original. By default such a file is left alone." },
        "skip_existing": { "type": "boolean", "description": "Skip inputs whose result file already exists." },
        "download": { "type": "boolean", "description": "false returns a download URL for each result instead of saving it. The URL works for a limited time." },
        "recursive": { "type": "boolean", "description": "Go into subfolders of the folders given." },
        "include": { "type": "array", "items": { "type": "string" }, "description": "Only files that match these globs, such as *.png or hero/**." },
        "exclude": { "type": "array", "items": { "type": "string" }, "description": "Leave out files that match these globs." },
        "kinds": { "type": "array", "items": { "type": "string", "enum": ["image", "video", "audio", "document"] }, "description": "Only these kinds of files from a folder." },
        "async": { "type": "boolean", "description": "Queue the jobs and return their IDs at once, without waiting or saving. Use for large videos, then call get_job." },
        "options": { "type": "object", "description": "Advanced: options of the Compressor API as they appear in its documentation, such as {\"image\": {\"resize\": {\"mode\": \"cover\"}}}. Use only names from the documentation at https://compressor.app/llms.txt. They win over the fields above.", "additionalProperties": true },
        "dry_run": { "type": "boolean", "description": "List what would be processed and where results would go, without sending anything or using quota." },
        "profile": { "type": "string", "description": "A saved login other than the default one, when the user names it." }
    },
    "required": ["inputs"],
    "additionalProperties": false
}`

var compressArguments = []string{
	"inputs", "level", "format", "width", "height", "mode", "gravity", "background", "codec", "output", "out_dir", "in_place", "backup",
	"suffix", "keep_larger", "skip_existing", "download", "recursive", "include", "exclude", "kinds", "async", "options", "dry_run", "profile",
}

func toolCompressFlags(args *OM) (Flags, error) {
	unknown := []string{}

	for _, name := range args.Keys() {
		if !contains(compressArguments, name) {
			unknown = append(unknown, name)
		}
	}

	if len(unknown) > 0 {
		return nil, toolError("Unknown argument: %s. The arguments are: %s.", strings.Join(unknown, ", "), strings.Join(compressArguments, ", "))
	}

	bundle := NewOM()

	// name of the flag, name of the argument, how it is read
	for _, entry := range [][3]string{
		{"level", "level", "text"}, {"format", "format", "list"}, {"width", "width", "count"}, {"height", "height", "count"},
		{"mode", "mode", "text"}, {"gravity", "gravity", "text"}, {"background", "background", "text"}, {"codec", "codec", "text"},
		{"suffix", "suffix", "text"}, {"in-place", "in_place", "flag"}, {"backup", "backup", "flag"}, {"keep-larger", "keep_larger", "flag"},
		{"skip-existing", "skip_existing", "flag"}, {"recursive", "recursive", "flag"}, {"include", "include", "list"},
		{"exclude", "exclude", "list"}, {"type", "kinds", "list"}, {"async", "async", "flag"}, {"dry-run", "dry_run", "flag"},
	} {
		flag, name := entry[0], entry[1]

		switch entry[2] {
		case "text":
			value, err := argText(args, name)

			if err != nil {
				return nil, err
			}

			if value != "" {
				bundle.Set(flag, value)
			}

		case "list":
			value, err := argList(args, name)

			if err != nil {
				return nil, err
			}

			if value != nil {
				items := make([]any, len(value))

				for i, item := range value {
					items[i] = item
				}

				bundle.Set(flag, items)
			}

		case "count":
			value, err := argCount(args, name)

			if err != nil {
				return nil, err
			}

			if value != 0 {
				bundle.Set(flag, value)
			}

		case "flag":
			value, err := argFlag(args, name)

			if err != nil {
				return nil, err
			}

			if value != nil && *value {
				bundle.Set(flag, true)
			}
		}
	}

	output, err := argText(args, "output")

	if err != nil {
		return nil, err
	}

	if output != "" {
		target := localPath(output)

		// A trailing slash says "this is a folder"; keep it through the path handling.
		if endsWithSlash.MatchString(output) && !endsWithSlash.MatchString(target) {
			target += "/"
		}

		bundle.Set("output", target)
	}

	outDir, err := argText(args, "out_dir")

	if err != nil {
		return nil, err
	}

	if outDir != "" {
		bundle.Set("out-dir", localPath(outDir))
	}

	if wanted, err := argFlag(args, "download"); err != nil {
		return nil, err
	} else if wanted != nil && !*wanted {
		bundle.Set("no-download", true)
	}

	if options, ok := args.Get("options"); ok && options != nil {
		object, isObject := options.(*OM)

		if !isObject {
			return nil, toolError("options must be an object")
		}

		bundle.Set("options", toJSON(object))
	}

	argv, err := bundleToArgv(bundle, "compress")

	if err != nil {
		return nil, err
	}

	flags, _, err := Parse(argv, compressFlags)

	return flags, err
}

func toolCompress(args *OM, call *ToolCall) (*ToolResult, error) {
	inputs, err := argList(args, "inputs")

	if err != nil {
		return nil, err
	}

	if inputs == nil {
		return nil, toolError("inputs is required: a list of file paths, folder paths or URLs")
	}

	flags, err := toolCompressFlags(args)

	if err != nil {
		var usageError *UsageError

		if errors.As(err, &usageError) {
			return nil, readable(usageError)
		}

		return nil, err
	}

	ctx, err := toolContext(args, call.Context)

	if err != nil {
		return nil, err
	}

	result, err := toolCompressRun(inputs, flags, ctx, call)

	if err != nil {
		return nil, toolFailure(err, ctx)
	}

	return result, nil
}

func toolCompressRun(inputs []string, flags Flags, ctx *Ctx, call *ToolCall) (*ToolResult, error) {
	started := time.Now()
	sources := make([]string, len(inputs))

	for i, input := range inputs {
		sources[i] = input

		if !isURL(input) {
			sources[i] = localPath(input)
		}
	}

	walk, err := readWalkOptions(flags, ctx)

	if err != nil {
		return nil, err
	}

	found, ignored, err := collectInputs(sources, walk)

	if err != nil {
		return nil, err
	}

	if len(found) == 0 {
		if ignored > 0 {
			return nil, toolError("Nothing to compress: %d %s left out by include, exclude or kinds, or are not a kind Compressor handles.", ignored, plural(ignored, "file was", "files were"))
		}

		return nil, toolError("Nothing to compress: the folders given hold no images, video, audio or documents. Set recursive to look in subfolders.")
	}

	dryRun := flags.True("dry-run")
	concurrency, err := readConcurrency(flags, ctx)

	if err != nil {
		return nil, err
	}

	var client *Client

	if !dryRun {
		if client, err = ctx.DefaultClient(); err != nil {
			return nil, err
		}
	}

	runner, err := newRunner(flags, ctx, len(found), client)

	if err != nil {
		return nil, err
	}

	runner.Reserve(found)

	var mu sync.Mutex

	results := []*Result{}

	pool(found, concurrency, func(input *Input) {
		result := runner.Run(input, 40)

		mu.Lock()
		results = append(results, result)
		done := len(results)
		mu.Unlock()

		call.Progress(float64(done), float64(len(found)), fmt.Sprintf("%s: %s", input.Label, result.Status))
	}, func() bool {
		return call.Context.Err() != nil || runner.Fatal()
	})

	summary := totals(results, len(found), time.Since(started).Milliseconds())
	notes := []string{}

	for _, result := range results {
		if result.Error == nil || !result.Error.Fatal {
			continue
		}

		if result.Error.ExitCode == 3 {
			notes = append(notes, notLoggedIn)
		} else {
			notes = append(notes, strings.TrimSpace(result.Error.Message+" "+result.Error.Hint))
		}

		break
	}

	for _, unused := range runner.UnusedFormats(found) {
		notes = append(notes, strings.TrimPrefix(unused, "--"))
	}

	if ignored > 0 {
		notes = append(notes, fmt.Sprintf("%d %s left out (not a kind Compressor handles, or excluded).", ignored, plural(ignored, "file in the folders was", "files in the folders were")))
	}

	if summary.Enqueued > 0 {
		notes = append(notes, "Queued jobs are not finished. Call get_job with a job_id (and wait: true) to follow one and save its result.")
	}

	if dryRun {
		notes = append(notes, "Dry run: nothing was sent.")
	}

	list := make([]*OM, len(results))

	for i, result := range results {
		list[i] = resultJSON(result)
	}

	structured := NewOM("results", list, "summary", NewOM(
		"total", summary.Total,
		"completed", summary.Completed,
		"unchanged", summary.Unchanged,
		"enqueued", summary.Enqueued,
		"skipped", summary.Skipped,
		"failed", summary.Failed,
		"input_bytes", summary.InputBytes,
		"output_bytes", summary.OutputBytes,
		"saved_bytes", summary.SavedBytes,
		"duration_ms", summary.DurationMs,
		"saved", bytesText(summary.SavedBytes),
	))

	if len(notes) > 0 {
		structured.Set("notes", notes)
	}

	// An error only when nothing at all went through; a partly failed batch
	// is a result with failures in it.
	nothingWorked := summary.Failed > 0 && summary.Failed+summary.Skipped == summary.Total

	return &ToolResult{Structured: structured, IsError: nothingWorked}, nil
}

// --- get_job --------------------------------------------------------------------

const jobSchema = `{
    "type": "object",
    "properties": {
        "job_id": { "type": "string", "description": "The ID of the job, as returned by compress." },
        "wait": { "type": "boolean", "description": "Wait until the job is completed or failed, up to timeout_seconds." },
        "timeout_seconds": { "type": "integer", "minimum": 1, "maximum": 900, "description": "How long to wait. The default is 60. If the job is still running after that, call again." },
        "output": { "type": "string", "description": "Save the result of a completed job here: a file path or a folder. Without it, only the status and the download URL are returned." },
        "profile": { "type": "string", "description": "A saved login other than the default one, when the user names it." }
    },
    "required": ["job_id"],
    "additionalProperties": false
}`

func describeJob(job *Job, path string) *OM {
	var savedBytes, savedPercent, link any

	if job.Status == "completed" && job.Input != nil && job.Output != nil {
		savedBytes = job.Input.Size - job.Output.Size

		if job.Input.Size != 0 {
			savedPercent = math.Round((job.Input.Size-job.Output.Size)/job.Input.Size*1000) / 10
		}
	}

	if job.URL != nil {
		link = *job.URL
	}

	return NewOM(
		"job_id", job.ID,
		"status", job.Status,
		"url", link,
		"path", nullable(path),
		"input", job.Input,
		"output", job.Output,
		"saved_bytes", savedBytes,
		"saved_percent", savedPercent,
		"error", job.Error,
	)
}

func toolGetJob(args *OM, call *ToolCall) (*ToolResult, error) {
	id, err := argText(args, "job_id")

	if err != nil {
		return nil, err
	}

	if id == "" {
		return nil, toolError("job_id is required")
	}

	output, err := argText(args, "output")

	if err != nil {
		return nil, err
	}

	timeout, err := argCount(args, "timeout_seconds")

	if err != nil {
		return nil, err
	}

	if timeout == 0 {
		timeout = 60
	}

	timeout = math.Min(timeout, 900)

	wait, err := argFlag(args, "wait")

	if err != nil {
		return nil, err
	}

	ctx, err := toolContext(args, call.Context)

	if err != nil {
		return nil, err
	}

	result, err := toolGetJobRun(id, output, timeout, wait != nil && *wait, ctx, call)

	if err != nil {
		return nil, toolFailure(err, ctx)
	}

	return result, nil
}

func toolGetJobRun(id, output string, timeout float64, wait bool, ctx *Ctx, call *ToolCall) (*ToolResult, error) {
	client, err := ctx.DefaultClient()

	if err != nil {
		return nil, err
	}

	job, err := client.Job(id)

	if err != nil {
		return nil, err
	}

	note := ""

	if wait && (job.Status == "enqueued" || job.Status == "processing") {
		started := time.Now()

		waited, err := client.Wait(id, func(current *Job) {
			call.Progress(math.Round(time.Since(started).Seconds()), timeout, "Job is "+current.Status)
		}, time.Duration(timeout*float64(time.Second)))

		var failed *JobFailedError
		var network *NetworkError

		switch {
		case err == nil:
			job = waited
		case errors.As(err, &failed):
			job = failed.Job
		case errors.As(err, &network) && network.StillRunning:
			// Still running is an answer, not a failure.
			if job, err = client.Job(id); err != nil {
				return nil, err
			}

			note = fmt.Sprintf("Still %s after %s seconds. Call get_job again to keep waiting.", job.Status, formatNumber(timeout))
		default:
			return nil, err
		}
	}

	path := ""

	if output != "" && job.Status == "completed" {
		if job.URL == nil || *job.URL == "" {
			note = "The job has no file to download: its result went to the user's own storage."
		} else {
			target := localPath(output)
			path = target

			if endsWithSlash.MatchString(output) || isDirectory(target) {
				path = filepath.Join(target, resultName(job))
			}

			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return nil, err
			}

			if _, err := download(call.Context, *job.URL, path, nil); err != nil {
				return nil, err
			}
		}
	} else if output != "" && job.Status != "failed" && note == "" {
		note = fmt.Sprintf("Nothing was saved: the job is %s. Call again with wait: true.", job.Status)
	}

	structured := describeJob(job, path)

	if note != "" {
		structured.Set("note", note)
	}

	return &ToolResult{Structured: structured, IsError: job.Status == "failed"}, nil
}

// --- get_account ----------------------------------------------------------------

const accountSchema = `{
    "type": "object",
    "properties": {
        "profile": { "type": "string", "description": "A saved login other than the default one, when the user names it." }
    },
    "additionalProperties": false
}`

func toolGetAccount(args *OM, call *ToolCall) (*ToolResult, error) {
	ctx, err := toolContext(args, call.Context)

	if err != nil {
		return nil, err
	}

	client, err := ctx.DefaultClient()

	var account *Account

	if err == nil {
		account, err = client.Account()
	}

	if err != nil {
		return nil, toolFailure(err, ctx)
	}

	var email, maxSize, maxSizeReadable, quota any

	if key := ctx.Key(); key != nil && key.Source == "profile" {
		email = nullable(ctx.Profile.Email)
	}

	if account.Account.MaxFileSize != nil {
		maxSize = *account.Account.MaxFileSize

		if *account.Account.MaxFileSize > 0 {
			maxSizeReadable = bytesText(*account.Account.MaxFileSize)
		}
	}

	billing := "pay as you go"

	if account.Quota != nil {
		billing = "monthly quota"

		described := NewOM()

		if raw := account.Raw.Obj("quota"); raw != nil {
			described = raw.Clone()
		}

		var resets any

		if account.Quota.ResetsAt != nil && *account.Quota.ResetsAt > 0 {
			resets = time.UnixMilli(int64(*account.Quota.ResetsAt * 1000)).UTC().Format("2006-01-02T15:04:05.000Z")
		}

		described.Set("resets_at", resets)
		described.Set("readable", fmt.Sprintf("%s of %s used, %s left", bytesText(account.Quota.Used), bytesText(account.Quota.Limit), bytesText(account.Quota.Remaining)))

		quota = described
	}

	return &ToolResult{Structured: NewOM(
		"logged_in", true,
		"email", email,
		"account_id", account.Account.ID,
		"api_key", NewOM("name", account.Key.Name, "prefix", account.Key.Prefix),
		"max_file_size", maxSize,
		"max_file_size_readable", maxSizeReadable,
		"quota", quota,
		"billing", billing,
	)}, nil
}

// --- The list -------------------------------------------------------------------

var mcpTools = []*Tool{
	{
		Name:  "compress",
		Title: "Compress, convert or resize files",
		Description: "Makes files smaller with Compressor, and optionally converts or resizes them. Takes local files, folders and URLs: " +
			"images (JPEG, PNG, WebP, AVIF, GIF, HEIC, SVG, TIFF), video (MP4, MOV, WebM, MKV, AVI), audio (MP3, WAV, FLAC, AAC, OGG, Opus) and documents (PDF, Office files). " +
			"Use it to optimise images for the web, shrink a video or PDF under a size limit, or convert between formats (to webp, avif, jpeg, png, mp4, webm, mp3, opus or pdf). " +
			"Local files are uploaded to Compressor for processing. Results are saved next to the originals as <name>.min.<ext> unless output, out_dir or in_place says otherwise; originals are kept. " +
			"Returns, for each file, its status, the sizes before and after, and where the result is. A file that cannot be made smaller is reported as unchanged and left alone.",
		InputSchema: compressSchema,
		Annotations: ToolAnnotations{Destructive: true, OpenWorld: true},
		Run:         toolCompress,
	},
	{
		Name:  "get_job",
		Title: "Check or fetch a Compressor job",
		Description: "Looks up a job that compress queued with async: true. Reports whether it is enqueued, processing, completed or failed. " +
			"With wait: true it waits for the job to finish; with output it saves the result of a completed job to disk.",
		InputSchema: jobSchema,
		Annotations: ToolAnnotations{Idempotent: true, OpenWorld: true},
		Run:         toolGetJob,
	},
	{
		Name:  "get_account",
		Title: "Show the Compressor account and quota",
		Description: "Shows which Compressor account this computer is connected to, how much of the monthly quota is used and left, and the largest file the plan accepts. " +
			"Use it to check that Compressor is set up, or before a large batch.",
		InputSchema: accountSchema,
		Annotations: ToolAnnotations{ReadOnly: true, Idempotent: true, OpenWorld: true},
		Run:         toolGetAccount,
	},
}
