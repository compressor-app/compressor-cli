import { describe, expect, it } from "vitest";
import { kindOf, optionsBuilder } from "../src/options";

describe("optionsBuilder", () => {
    it("sends nothing when no option is given", () => {
        const builder = optionsBuilder({});

        expect(builder.build("a.jpg", false)).toEqual({});
        expect(builder.detached).toBe(false);
        expect(builder.transforms).toBe(false);
    });

    it("sends each flag to the kind of the file", () => {
        const builder = optionsBuilder({ level: "ultra", format: ["webp", "mp4"], codec: "av1", width: 1280 });

        expect(builder.build("a.jpg", false)).toEqual({
            image: { compression: "ultra", output: { format: "webp" }, resize: { width: 1280 } }
        });

        expect(builder.build("a.mov", false)).toEqual({
            video: { compression: "ultra", output: { format: "mp4", codec: "av1" }, resize: { width: 1280 } }
        });

        expect(builder.build("a.wav", false)).toEqual({ audio: { compression: "ultra" } });
        expect(builder.transforms).toBe(true);
    });

    it("covers every kind when the name does not tell", () => {
        const options = optionsBuilder({ level: "medium" }).build("download", true);

        expect(Object.keys(options)).toEqual(["image", "video", "audio", "document"]);
    });

    it("keeps image-only and video-only resize options apart", () => {
        const builder = optionsBuilder({ resize: "800x600", mode: "exact", gravity: "top", background: "blur", upscale: true });

        expect(builder.build("a.png", false)).toEqual({
            image: { resize: { width: 800, height: 600, background: "blur", gravity: "top" } }
        });

        expect(builder.build("a.mp4", false)).toEqual({
            video: { resize: { width: 800, height: 600, mode: "exact", upscale: true } }
        });
    });

    it("reads --resize in its short forms", () => {
        expect(optionsBuilder({ resize: "1600x" }).build("a.png", false)).toEqual({ image: { resize: { width: 1600 } } });
        expect(optionsBuilder({ resize: "x900" }).build("a.png", false)).toEqual({ image: { resize: { height: 900 } } });
        expect(() => optionsBuilder({ resize: "big" })).toThrow(/WIDTHxHEIGHT/);
        expect(() => optionsBuilder({ mode: "cover" })).toThrow(/need a size/);
    });

    it("builds the store, webhook and async options", () => {
        const builder = optionsBuilder({
            store: "abcdefghij",
            "store-bucket": "assets",
            "store-path": "img/",
            "store-header": ["Cache-Control=max-age=60"],
            webhook: "https://example.com/hook",
            header: ["Authorization=Bearer x"]
        });

        expect(builder.detached).toBe(true);
        expect(builder.stored).toBe(true);
        expect(builder.build("a.png", true)).toEqual({
            store: { id: "abcdefghij", bucket: "assets", path: "img/a.png", headers: { "Cache-Control": "max-age=60" } },
            webhook: { url: "https://example.com/hook" },
            headers: { Authorization: "Bearer x" }
        });

        expect(builder.build("a.png", false).headers).toBeUndefined();
        expect(() => optionsBuilder({ store: "abcdefghij" })).toThrow(/--store-bucket/);
        expect(() => optionsBuilder({ "store-bucket": "x" })).toThrow(/needs --store/);
    });

    it("lets --set and --options override", () => {
        const builder = optionsBuilder({
            level: "high",
            options: '{"image":{"resize":{"width":100}}}',
            set: ["image.resize.mode=cover", "image.resize.width=200", "async=true"]
        });

        expect(builder.build("a.png", false)).toEqual({
            image: { compression: "high", resize: { width: 200, mode: "cover" } },
            async: true
        });

        expect(builder.detached).toBe(true);
        expect(() => optionsBuilder({ options: "{nope" })).toThrow(/not valid JSON/);
        expect(() => optionsBuilder({ set: ["__proto__.x=1"] })).toThrow(/not a valid option path/);
    });

    it("rejects unknown and conflicting formats", () => {
        expect(() => optionsBuilder({ format: ["gif"] })).toThrow(/does not know "gif"/);
        expect(() => optionsBuilder({ format: ["webp", "avif"] })).toThrow(/two image formats/);
        expect(optionsBuilder({ format: ["jpg,webm"] }).build("a.png", false)).toEqual({ image: { output: { format: "jpeg" } } });
    });
});

describe("kindOf", () => {
    it("guesses from the extension", () => {
        expect(kindOf("A.JPG")).toBe("image");
        expect(kindOf("clip.mov")).toBe("video");
        expect(kindOf("notes.txt")).toBeNull();
    });
});
