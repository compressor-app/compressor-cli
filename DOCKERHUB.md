# cmpsr

> **Try Compressor free.** Every account starts with 200 MB of compression and full API access. No credit card needed. [Create a free account](https://app.compressor.app/signup?utm_source=github&utm_medium=readme&utm_campaign=compressor-cli)

The command line for [Compressor](https://compressor.app): compress, convert and resize images, video, audio and PDFs from a terminal, a script or a pipeline.

The image holds one small static binary on Alpine and is built for `amd64` and `arm64`.

## Use it

Mount the folder to work on at `/work`. Everything after the image name is passed to `cmpsr`:

```bash
docker run --rm -e COMPRESSOR_API_KEY -v "$PWD:/work" DOCKERHUB_IMAGE photo.jpg
```

That writes `photo.min.jpg` next to the original. A whole folder, replacing the originals:

```bash
docker run --rm -e COMPRESSOR_API_KEY -v "$PWD:/work" DOCKERHUB_IMAGE images/ -r --in-place
```

Convert to WebP and limit the width:

```bash
docker run --rm -e COMPRESSOR_API_KEY -v "$PWD:/work" DOCKERHUB_IMAGE images/ -r --format webp --width 1600
```

On Linux, add `--user "$(id -u):$(id -g)"` so that the results belong to you and not to root.

## API key

`cmpsr` reads the key from `COMPRESSOR_API_KEY`. Create one at [app.compressor.app/api-keys](https://app.compressor.app/api-keys). Every account includes API access, starting with 200 MB free.

## In a pipeline

The image has a shell, so it works as a job image when the entrypoint is cleared:

```yaml
compress:
  image:
    name: DOCKERHUB_IMAGE:1
    entrypoint: [""]
  script:
    - cmpsr public -r --in-place
  artifacts:
    paths: [public]
```

For GitHub there is a ready-made action: [compressor-app/compress-action](https://github.com/compressor-app/compress-action).

## Tags

| Tag | What you get |
|---|---|
| `1.2.3` | Exactly that version |
| `1.2`, `1` | The latest release of that line |
| `latest` | The latest release |

The same image is published as `ghcr.io/compressor-app/cmpsr`.

## Links

- [Command line reference](https://compressor.app/docs/api/cli)
- [Source](https://github.com/compressor-app/compressor-cli), MIT licence
