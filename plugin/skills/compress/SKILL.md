---
name: compress
description: Compress, convert and resize files with Compressor (cmpsr). Use when the user wants files made smaller or web-ready, wants an image, video, audio file or PDF under a size limit, wants to convert between formats (to WebP, AVIF, JPEG, PNG, MP4, WebM, MP3, Opus or PDF), or wants images or video resized, for single files, whole folders or URLs.
---

# Compressing files with Compressor

Compressor makes images, video, audio and documents smaller, and converts and resizes them. The work is done by the Compressor API; you reach it either through the MCP tools or through the `cmpsr` command line. Both do the same thing and share one login.

## Which one to use

1. If the tools `compress`, `get_job` and `get_account` of the Compressor MCP server are available, use them. Pass absolute paths.
2. Otherwise run the CLI in a shell: `npx -y @compressor-app/cli <files> --json`. Always add `--json` and read the result from standard output; progress and errors go to standard error.

The flags of the CLI and the arguments of the `compress` tool have the same names (`--out-dir` is `out_dir`, `--in-place` is `in_place`).

## Before the first job

Check the login once: `get_account`, or `npx -y @compressor-app/cli account --json`.

If nobody is logged in (exit code 3, or the tool says so), ask the user to run `cmpsr login` in a terminal. It opens their browser to confirm. Do not ask for an API key in the chat and do not try to log in for them. In CI or on a server the key comes from the `COMPRESSOR_API_KEY` environment variable.

Every file counts against the account's monthly quota by its original size. Before a large batch, check what is left, and use `--dry-run` (`dry_run: true`) to see what would be sent.

## Rules that keep the user's files safe

- Originals are kept. By default each result is written next to its source as `<name>.min.<ext>`.
- Use `--in-place` only when the user asked to replace or overwrite the originals. Add `--backup` unless they said not to, or the files are under version control.
- For a whole folder, prefer `--out-dir <dir>` (keeps the folder structure) when the user wants the results separate.
- A file that cannot be made smaller is reported as `unchanged` and left alone. That is a success, not a failure.
- Files are uploaded to Compressor for processing. Do not send files the user has not pointed you at.

## Common requests

| The user wants | Command |
|---|---|
| A file made smaller | `cmpsr photo.jpg` |
| A folder of images web-ready | `cmpsr public/images -r --format webp --width 1920` |
| The same, replacing the originals | `cmpsr public/images -r --in-place --backup` |
| A different format | `cmpsr scan.png --format jpeg` (also `webp`, `avif`, `png`, `mp4`, `webm`, `mp3`, `opus`, `pdf`) |
| A thumbnail | `cmpsr hero.png --resize 400x400 --mode cover -o thumb.png` |
| A video for the web | `cmpsr clip.mov --format mp4 --width 1280` |
| The smallest possible file | add `--level ultra` (the default is `high`; `medium` is gentler) |
| A file from a URL | `cmpsr https://example.com/big.png -o small.png` |
| Only some files of a folder | `--type image`, `--include "*.png"`, `--exclude "drafts/**"` |

A folder of mixed files takes one format per kind: `--format webp --format mp4` converts the images to WebP and the videos to MP4 in one run.

### Under a size limit

There is no "target size" option. Work towards it and check `output_size` after each step:

1. Default settings.
2. `--level ultra`.
3. A more efficient format, if a different format is acceptable: `webp` or `avif` for images, `mp4` with `--codec av1` for video, `opus` for audio.
4. Smaller dimensions for images and video: `--width`, stepping down (for example 1920, 1600, 1280).

Run each step from the original file, not from the previous result, and write to a separate output (`-o`). Tell the user which step got them under the limit and what it cost in quality or size.

### Large files and video

A long video can take minutes. With the MCP tools, pass `async: true`, then call `get_job` with `wait: true` and `output` to save the result; call it again if it reports that the job is still running. The CLI waits by itself, so give the command a long timeout, or use `--async` and then `cmpsr jobs wait <id> -o <path>`.

### Options that have no flag

Any option of the API can be set by its path, as written in the API documentation: `--set image.resize.mode=cover`, or `options: {"image": {"resize": {"mode": "cover"}}}` in the tool. Read the page for the kind of file first; do not guess option names. The documentation is at https://compressor.app/docs/api/getting-started.md and the index of all pages at https://compressor.app/llms.txt

## Reading the result

`--json` and the `compress` tool return the same shape:

```json
{
  "results": [
    {
      "input": "public/images/hero.png",
      "status": "completed",
      "path": "public/images/hero.min.png",
      "input_size": 2410000,
      "output_size": 312000,
      "saved_percent": 87.1,
      "job_id": "…",
      "error": null
    }
  ],
  "summary": { "total": 1, "completed": 1, "unchanged": 0, "failed": 0, "saved_bytes": 2098000 }
}
```

`status` is `completed`, `unchanged`, `enqueued`, `skipped`, `planned` (dry run) or `failed`. A failed file carries `error.message`, `error.code`, sometimes `error.hint`, and a `request_id` to quote when asking for support.

Exit codes of the CLI: `0` everything succeeded, `1` at least one file failed, `2` the command was wrong, `3` not logged in or the key was rejected.

## Reporting back

Say what was done in the user's terms: how many files, the total size before and after, where the results are, and anything that was left unchanged or failed and why. If files were converted, remind the user that references to the old file names (in HTML, CSS, code) may need updating, and offer to update them.
