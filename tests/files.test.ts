import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { collectInputs, globToRegExp, outputPath, urlName, withFormat } from "../src/files";
import type { Input, OutputPlan, WalkOptions } from "../src/files";

const walk: WalkOptions = { recursive: false, all: false, include: [], exclude: [], kinds: [], suffix: ".min", hidden: false };

let root: string;

beforeAll(() => {
    root = mkdtempSync(join(tmpdir(), "cmpsr-files-"));
    mkdirSync(join(root, "sub/deep"), { recursive: true });
    mkdirSync(join(root, "node_modules/x"), { recursive: true });

    for (const name of ["a.png", "b.jpg", "b.min.jpg", "notes.txt", ".hidden.png", "sub/c.mp4", "sub/deep/d.pdf", "node_modules/x/e.png"]) {
        writeFileSync(join(root, name), "x");
    }
});

afterAll(() => rmSync(root, { recursive: true, force: true }));

const names = (inputs: Input[]): string[] => inputs.map((input) => input.relative);

describe("collectInputs", () => {
    it("takes known kinds from the top of a folder and skips earlier results", () => {
        const { inputs, ignored } = collectInputs([root], walk);

        expect(names(inputs)).toEqual(["a.png", "b.jpg"]);
        expect(ignored).toBe(2);
    });

    it("goes deeper with recursive, but not into node_modules", () => {
        expect(names(collectInputs([root], { ...walk, recursive: true }).inputs)).toEqual(["a.png", "b.jpg", "sub/c.mp4", "sub/deep/d.pdf"]);
    });

    it("filters by kind, include and exclude", () => {
        const recursive = { ...walk, recursive: true };

        expect(names(collectInputs([root], { ...recursive, kinds: ["video", "document"] }).inputs)).toEqual(["sub/c.mp4", "sub/deep/d.pdf"]);
        expect(names(collectInputs([root], { ...recursive, include: ["*.png"] }).inputs)).toEqual(["a.png"]);
        expect(names(collectInputs([root], { ...recursive, exclude: ["sub/**"] }).inputs)).toEqual(["a.png", "b.jpg"]);
        expect(names(collectInputs([root], { ...walk, all: true, hidden: true }).inputs)).toEqual([".hidden.png", "a.png", "b.jpg", "notes.txt"]);
    });

    it("always takes a file that is named, and URLs and stdin", () => {
        const { inputs } = collectInputs([join(root, "notes.txt"), join(root, "b.min.jpg"), "https://example.com/img/hero.png?sig=secret", "-"], walk);

        expect(inputs.map((input) => input.type)).toEqual(["file", "file", "url", "stdin"]);
        expect(inputs[2]?.name).toBe("hero.png");
        expect(inputs[2]?.label).toBe("example.com/img/hero.png");
    });

    it("expands a pattern the shell left alone", () => {
        expect(names(collectInputs([`${root}/**/*.{mp4,pdf}`], walk).inputs)).toEqual(["sub/c.mp4", "sub/deep/d.pdf"]);
        expect(() => collectInputs([`${root}/*.gif`], walk)).toThrow(/No files match/);
    });

    it("explains a missing file", () => {
        expect(() => collectInputs([join(root, "nope.png")], walk)).toThrow(/no such file/);
    });
});

describe("output paths", () => {
    const file: Input = { type: "file", source: "photos/a.jpg", label: "photos/a.jpg", name: "a.jpg", relative: "sub/a.jpg", size: 1, explicit: true };
    const url: Input = { ...file, type: "url", source: "https://example.com/a.jpg" };
    const plan: OutputPlan = { inPlace: false, suffix: ".min", stdout: false };

    it("adds the suffix next to the source", () => {
        expect(outputPath(file, plan, "jpeg", "jpeg")).toBe(join("photos", "a.min.jpg"));
    });

    it("uses the new extension after a conversion", () => {
        expect(outputPath(file, plan, "jpeg", "webp")).toBe(join("photos", "a.webp"));
        expect(outputPath(file, { ...plan, inPlace: true }, "jpeg", "webp")).toBe(join("photos", "a.webp"));
    });

    it("replaces in place, mirrors into a folder, or takes an exact path", () => {
        expect(outputPath(file, { ...plan, inPlace: true }, "jpeg", "jpeg")).toBe(join("photos", "a.jpg"));
        expect(outputPath(file, { ...plan, directory: "out" }, "jpeg", "avif")).toBe(join("out", "sub", "a.avif"));
        expect(outputPath(file, { ...plan, file: "x/y.bin" }, "jpeg", "avif")).toBe("x/y.bin");
    });

    it("writes a URL result to the working directory", () => {
        expect(outputPath(url, plan, "jpeg", "jpeg")).toBe("a.jpg");
    });

    it("keeps .jpeg for jpeg", () => {
        expect(withFormat("a.jpeg", "png", "jpeg")).toBe("a.jpeg");
        expect(withFormat("a", null, "pdf")).toBe("a.pdf");
    });
});

describe("globs and URLs", () => {
    it("translates globs", () => {
        expect(globToRegExp("*.png").test("a.png")).toBe(true);
        expect(globToRegExp("*.png").test("sub/a.png")).toBe(false);
        expect(globToRegExp("**/*.png").test("a.png")).toBe(true);
        expect(globToRegExp("**/*.png").test("x/y/a.PNG")).toBe(true);
        expect(globToRegExp("img?.{jpg,png}").test("img1.jpg")).toBe(true);
    });

    it("names a URL safely", () => {
        expect(urlName("https://x.test/a/b%20c.png?x=1")).toBe("b c.png");
        expect(urlName("https://x.test/")).toBe("download");
        expect(urlName("https://x.test/..")).toBe("download");
    });
});
