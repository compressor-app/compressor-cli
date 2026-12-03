// From command-line flags to the options object of the API.
//
// The API takes one object per kind of file (image, video, audio, document)
// and uses the one that matches what it detects. The CLI has one set of
// flags for all kinds, so `--format webp --format mp4 --width 1280` does the
// right thing in a folder of mixed files: each flag goes to the kinds it is
// valid for.

import { readFileSync } from "node:fs";
import { extname } from "node:path";
import { UsageError, pairs } from "./args";
import type { Flag, Flags } from "./args";

export type Kind = "image" | "video" | "audio" | "document";

const EXTENSIONS: Record<Kind, string[]> = {
    image: ["jpg", "jpeg", "png", "gif", "webp", "avif", "heic", "heif", "tif", "tiff", "bmp", "svg", "ico", "jxl", "psd"],
    video: ["mp4", "mov", "webm", "mkv", "avi", "m4v", "wmv", "flv", "mpg", "mpeg", "3gp", "ogv", "ts", "mts"],
    audio: ["mp3", "wav", "flac", "aac", "m4a", "ogg", "opus", "wma", "aiff", "aif"],
    document: ["pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "odt", "ods", "odp", "rtf", "pages", "numbers", "key"]
};

const KIND_BY_EXTENSION = new Map<string, Kind>(
    (Object.entries(EXTENSIONS) as Array<[Kind, string[]]>).flatMap(([kind, list]) =>
        list.map((extension) => [extension, kind] as [string, Kind])
    )
);

/** The kind of a file, guessed from its name. The API decides from the content. */
export function kindOf(name: string): Kind | null {
    return KIND_BY_EXTENSION.get(extname(name).slice(1).toLowerCase()) ?? null;
}

const FORMATS: Record<string, { kind: Kind; format: string }> = {
    jpeg: { kind: "image", format: "jpeg" },
    jpg: { kind: "image", format: "jpeg" },
    png: { kind: "image", format: "png" },
    webp: { kind: "image", format: "webp" },
    avif: { kind: "image", format: "avif" },
    mp4: { kind: "video", format: "mp4" },
    webm: { kind: "video", format: "webm" },
    mp3: { kind: "audio", format: "mp3" },
    opus: { kind: "audio", format: "opus" },
    pdf: { kind: "document", format: "pdf" }
};

/** The file extension of an output format. */
export function extensionOf(format: string): string {
    return format === "jpeg" ? "jpg" : format;
}

const LEVELS = ["medium", "high", "ultra"] as const;
const MODES = ["auto", "cover", "contain", "exact"] as const;
const GRAVITIES = ["center", "top-left", "top", "top-right", "right", "bottom-right", "bottom", "bottom-left", "left"] as const;
const CODECS = ["h264", "av1", "vp8", "vp9"] as const;

const STORAGE_CLASSES = [
    "standard",
    "reduced-redundancy",
    "standard-ia",
    "onezone-ia",
    "intelligent-tiering",
    "glacier",
    "deep-archive"
] as const;

export const PROCESSING_FLAGS: Flag[] = [
    { name: "level", short: "l", type: "string", value: "<level>", group: "Compression", choices: LEVELS, aliases: ["compression"], desc: "How hard to compress: medium, high (default) or ultra" },
    { name: "format", short: "f", type: "list", value: "<format>", group: "Compression", desc: "Convert to jpeg, png, webp, avif, mp4, webm, mp3, opus or pdf. Repeat for mixed folders" },
    { name: "codec", type: "string", value: "<codec>", group: "Compression", choices: CODECS, desc: "Video codec: h264 or av1 (mp4), vp8 or vp9 (webm)" },

    { name: "resize", type: "string", value: "<WxH>", group: "Resizing", desc: "Resize images and video: 1600x900, 1600x (width only) or x900" },
    { name: "width", short: "w", type: "number", value: "<px>", group: "Resizing", desc: "Target width in pixels" },
    { name: "height", short: "H", type: "number", value: "<px>", group: "Resizing", desc: "Target height in pixels" },
    { name: "mode", type: "string", value: "<mode>", group: "Resizing", choices: MODES, desc: "auto fits inside (default), cover crops, contain pads, exact stretches (video)" },
    { name: "gravity", type: "string", value: "<side>", group: "Resizing", choices: GRAVITIES, desc: "Part of the image kept by --mode cover, such as top or bottom-right" },
    { name: "background", type: "string", value: "<color>", group: "Resizing", desc: "Padding for --mode contain: a hex colour, auto or blur" },
    { name: "upscale", type: "boolean", group: "Resizing", desc: "Allow video to be enlarged beyond its source size" },

    { name: "store", type: "string", value: "<id>", group: "Your own storage", aliases: ["store-id"], desc: "Write the result through this storage connector" },
    { name: "store-bucket", type: "string", value: "<name>", group: "Your own storage", aliases: ["bucket"], desc: "Target bucket, or container on Azure" },
    { name: "store-path", type: "string", value: "<path>", group: "Your own storage", desc: "Object path. Ends with / to keep each file's own name" },
    { name: "store-region", type: "string", value: "<region>", group: "Your own storage", desc: "Region of the bucket" },
    { name: "store-acl", type: "string", value: "<acl>", group: "Your own storage", desc: "Access permissions of the object" },
    { name: "store-class", type: "string", value: "<class>", group: "Your own storage", choices: STORAGE_CLASSES, desc: "Storage class (Amazon S3)" },
    { name: "store-header", type: "list", value: "<k=v>", group: "Your own storage", desc: "HTTP header stored with the object, such as Cache-Control=max-age=31536000" },
    { name: "store-metadata", type: "list", value: "<k=v>", group: "Your own storage", desc: "Custom metadata stored with the object" },
    { name: "store-tag", type: "list", value: "<k=v>", group: "Your own storage", desc: "Object tag (Amazon S3)" },

    { name: "async", type: "boolean", group: "Delivery", desc: "Queue the job and return its ID at once" },
    { name: "webhook", type: "string", value: "<url>", group: "Delivery", desc: "Send the result to this URL when the job is done" },
    { name: "header", type: "list", value: "<k=v>", group: "Delivery", desc: "HTTP header the API sends when it fetches a URL input" },

    { name: "set", type: "list", value: "<path=value>", group: "Advanced", desc: "Set any API option by path, such as image.resize.mode=cover" },
    { name: "options", type: "string", value: "<json|@file>", group: "Advanced", desc: "API options as JSON, or @file.json to read them from a file" }
];

type Json = Record<string, unknown>;

interface Shared {
    level?: string;
    formats: Partial<Record<Kind, string>>;
    codec?: string;
    resize: { width?: number; height?: number; mode?: string; gravity?: string; background?: string; upscale?: boolean };
    store?: Json;
    storePathIsDirectory: boolean;
    webhook?: string;
    async: boolean;
    headers?: Record<string, string>;
    overrides: Json;
}

/** Checks the flags once and returns a function that builds the options of each input. */
export function optionsBuilder(flags: Flags): {
    /** Whether results are expected back (not --async, not --webhook). */
    detached: boolean;
    /** Whether results go to the user's own storage. */
    stored: boolean;
    /** Whether the result may differ in more than size, so a larger file is still wanted. */
    transforms: boolean;
    build(name: string, isUrl: boolean): Json;
} {
    const shared = read(flags);

    return {
        detached: shared.async || shared.webhook !== undefined || shared.overrides.async === true || shared.overrides.webhook !== undefined,
        stored: shared.store !== undefined || shared.overrides.store !== undefined,
        transforms:
            Object.keys(shared.formats).length > 0 ||
            Object.keys(shared.resize).length > 0 ||
            shared.codec !== undefined ||
            ["image", "video", "audio", "document"].some((kind) => {
                const value = shared.overrides[kind] as Json | undefined;

                return value !== undefined && (value.resize !== undefined || value.output !== undefined);
            }),
        build: (name, isUrl) => build(shared, name, isUrl)
    };
}

function read(flags: Flags): Shared {
    const formats: Shared["formats"] = {};

    for (const raw of (flags.format as string[] | undefined) ?? []) {
        for (const value of raw.split(",")) {
            const known = FORMATS[value.trim().toLowerCase().replace(/^\./, "")];

            if (!known) {
                throw new UsageError(
                    `--format does not know "${value}"`,
                    "Formats: jpeg, png, webp, avif (images), mp4, webm (video), mp3, opus (audio), pdf (documents)"
                );
            }

            if (formats[known.kind] && formats[known.kind] !== known.format) {
                throw new UsageError(
                    `--format was given two ${known.kind} formats: ${formats[known.kind]} and ${known.format}`
                );
            }

            formats[known.kind] = known.format;
        }
    }

    const resize: Shared["resize"] = {};

    if (typeof flags.resize === "string") {
        const match = /^(\d+)?\s*[x×]\s*(\d+)?$/i.exec(flags.resize.trim()) ?? /^(\d+)$/.exec(flags.resize.trim());

        if (!match || (!match[1] && !match[2])) {
            throw new UsageError(`--resize takes WIDTHxHEIGHT, such as 1600x900, 1600x or x900. Got "${flags.resize}"`);
        }

        if (match[1]) {
            resize.width = Number(match[1]);
        }

        if (match[2]) {
            resize.height = Number(match[2]);
        }
    }

    if (flags.width !== undefined) {
        resize.width = flags.width as number;
    }

    if (flags.height !== undefined) {
        resize.height = flags.height as number;
    }

    for (const side of ["width", "height"] as const) {
        const value = resize[side];

        if (value !== undefined && (!Number.isInteger(value) || value < 1)) {
            throw new UsageError(`--${side} must be a whole number of pixels, 1 or more`);
        }
    }

    if (typeof flags.mode === "string") {
        resize.mode = flags.mode;
    }

    if (typeof flags.gravity === "string") {
        resize.gravity = flags.gravity;
    }

    if (typeof flags.background === "string") {
        resize.background = flags.background;
    }

    if (flags.upscale !== undefined) {
        resize.upscale = flags.upscale as boolean;
    }

    const hasSize = resize.width !== undefined || resize.height !== undefined;

    if (!hasSize && Object.keys(resize).length > 0) {
        throw new UsageError("--mode, --gravity, --background and --upscale need a size: add --resize, --width or --height");
    }

    let store: Json | undefined;
    const storeFlags = Object.keys(flags).filter((name) => name.startsWith("store-"));

    if (typeof flags.store === "string") {
        if (typeof flags["store-bucket"] !== "string") {
            throw new UsageError("--store needs --store-bucket <name>");
        }

        store = clean({
            id: flags.store,
            bucket: flags["store-bucket"],
            path: flags["store-path"],
            region: flags["store-region"],
            acl: flags["store-acl"],
            class: flags["store-class"],
            headers: pairs(flags["store-header"] as string[] | undefined, "--store-header"),
            metadata: pairs(flags["store-metadata"] as string[] | undefined, "--store-metadata"),
            tags: pairs(flags["store-tag"] as string[] | undefined, "--store-tag")
        });
    } else if (storeFlags.length > 0) {
        throw new UsageError(`--${storeFlags[0]} needs --store <connector id>`);
    }

    let overrides: Json = {};

    if (typeof flags.options === "string") {
        const source = flags.options.startsWith("@") ? readOptionsFile(flags.options.slice(1)) : flags.options;

        try {
            overrides = JSON.parse(source) as Json;
        } catch (err) {
            throw new UsageError(`--options is not valid JSON: ${(err as Error).message}`);
        }

        if (typeof overrides !== "object" || overrides === null || Array.isArray(overrides)) {
            throw new UsageError("--options must be a JSON object");
        }
    }

    for (const entry of (flags.set as string[] | undefined) ?? []) {
        const separator = entry.indexOf("=");

        if (separator < 1) {
            throw new UsageError(`--set takes path=value, such as image.resize.mode=cover. Got "${entry}"`);
        }

        setPath(overrides, entry.slice(0, separator).trim(), parseValue(entry.slice(separator + 1)));
    }

    return {
        level: flags.level as string | undefined,
        formats,
        codec: flags.codec as string | undefined,
        resize,
        store,
        storePathIsDirectory: typeof flags["store-path"] === "string" && flags["store-path"].endsWith("/"),
        webhook: flags.webhook as string | undefined,
        async: flags.async === true,
        headers: pairs(flags.header as string[] | undefined, "--header"),
        overrides
    };
}

function build(shared: Shared, name: string, isUrl: boolean): Json {
    const guessed = kindOf(name);
    const options: Json = {};

    // Each flag goes to every kind it is valid for. When the name tells the
    // kind of the file, only that kind is sent.
    const kinds = (["image", "video", "audio", "document"] as Kind[]).filter((kind) => !guessed || kind === guessed);

    for (const kind of kinds) {
        const section: Json = {};

        if (shared.level) {
            section.compression = shared.level;
        }

        const output: Json = {};

        if (shared.formats[kind]) {
            output.format = shared.formats[kind];
        }

        if (kind === "video" && shared.codec) {
            output.codec = shared.codec;
        }

        if (Object.keys(output).length > 0) {
            section.output = output;
        }

        const { width, height, mode, gravity, background, upscale } = shared.resize;

        if ((kind === "image" || kind === "video") && (width !== undefined || height !== undefined)) {
            const resize: Json = clean({ width, height, mode, background });

            if (kind === "image") {
                // `exact` is a video mode; an image is fitted inside instead.
                if (mode === "exact") {
                    delete resize.mode;
                }

                if (gravity !== undefined) {
                    resize.gravity = gravity;
                }
            } else {
                // Video padding is a colour: `auto` and `blur` are for images.
                if (background !== undefined && !/^#?[0-9a-f]{3,8}$/i.test(background)) {
                    delete resize.background;
                }

                if (upscale !== undefined) {
                    resize.upscale = upscale;
                }
            }

            section.resize = resize;
        }

        if (Object.keys(section).length > 0) {
            options[kind] = section;
        }
    }

    if (shared.store) {
        const store = { ...shared.store };

        if (shared.storePathIsDirectory) {
            store.path = `${String(store.path).replace(/^\/+/, "")}${name}`;
        }

        options.store = store;
    }

    if (shared.webhook) {
        options.webhook = { url: shared.webhook };
    }

    if (shared.async) {
        options.async = true;
    }

    if (isUrl && shared.headers) {
        options.headers = shared.headers;
    }

    return merge(options, shared.overrides);
}

function readOptionsFile(path: string): string {
    try {
        return readFileSync(path, "utf8");
    } catch {
        throw new UsageError(`--options: cannot read ${path}`);
    }
}

function clean(object: Json): Json {
    return Object.fromEntries(Object.entries(object).filter(([, value]) => value !== undefined));
}

/** `true`, `12` and `{"a":1}` become JSON values; anything else stays text. */
function parseValue(raw: string): unknown {
    const text = raw.trim();

    if (/^(true|false|null|-?\d+(\.\d+)?|\[.*\]|\{.*\}|".*")$/s.test(text)) {
        try {
            return JSON.parse(text);
        } catch {
            return text;
        }
    }

    return text;
}

function setPath(target: Json, path: string, value: unknown): void {
    const keys = path.split(".").filter(Boolean);

    if (keys.length === 0 || keys.some((key) => key === "__proto__" || key === "constructor" || key === "prototype")) {
        throw new UsageError(`--set: "${path}" is not a valid option path`);
    }

    let node = target;

    for (const key of keys.slice(0, -1)) {
        if (typeof node[key] !== "object" || node[key] === null || Array.isArray(node[key])) {
            node[key] = {};
        }

        node = node[key] as Json;
    }

    node[keys[keys.length - 1] as string] = value;
}

function merge(base: Json, extra: Json): Json {
    const result: Json = { ...base };

    for (const [key, value] of Object.entries(extra)) {
        const current = result[key];

        if (
            typeof value === "object" && value !== null && !Array.isArray(value) &&
            typeof current === "object" && current !== null && !Array.isArray(current)
        ) {
            result[key] = merge(current as Json, value as Json);
        } else {
            result[key] = value;
        }
    }

    return result;
}
