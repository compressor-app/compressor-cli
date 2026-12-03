import { describe, expect, it } from "vitest";
import { UsageError, pairs, parse, suggestion } from "../src/args";
import type { Flag } from "../src/args";

const spec: Flag[] = [
    { name: "output", short: "o", type: "string", desc: "" },
    { name: "recursive", short: "r", type: "boolean", desc: "" },
    { name: "in-place", short: "i", type: "boolean", desc: "", aliases: ["overwrite"] },
    { name: "concurrency", short: "c", type: "number", desc: "" },
    { name: "format", short: "f", type: "list", desc: "" },
    { name: "level", type: "string", desc: "", choices: ["medium", "high", "ultra"] },
    { name: "no-download", type: "boolean", desc: "" },
    { name: "color", type: "boolean", desc: "" }
];

describe("parse", () => {
    it("reads long, short, grouped and inline forms", () => {
        const { flags, positionals } = parse(["a.jpg", "-ri", "-o", "out", "--concurrency=8", "-c4", "b.jpg"], spec);

        expect(positionals).toEqual(["a.jpg", "b.jpg"]);
        expect(flags).toEqual({ recursive: true, "in-place": true, output: "out", concurrency: 4 });
    });

    it("collects repeated flags and understands --no-", () => {
        const { flags } = parse(["-f", "webp", "--format", "mp4", "--no-color", "--no-download"], spec);

        expect(flags.format).toEqual(["webp", "mp4"]);
        expect(flags.color).toBe(false);
        expect(flags["no-download"]).toBe(true);
    });

    it("treats - as an input and stops at --", () => {
        expect(parse(["-", "--", "-r", "--x"], spec).positionals).toEqual(["-", "-r", "--x"]);
        expect(parse(["-o", "-"], spec).flags.output).toBe("-");
    });

    it("accepts aliases", () => {
        expect(parse(["--overwrite"], spec).flags["in-place"]).toBe(true);
    });

    it("rejects unknown flags with a suggestion", () => {
        try {
            parse(["--fromat", "webp"], spec);
            expect.unreachable();
        } catch (err) {
            expect(err).toBeInstanceOf(UsageError);
            expect((err as UsageError).hint).toBe("Did you mean --format?");
        }
    });

    it("rejects missing values, bad numbers and bad choices", () => {
        expect(() => parse(["--output"], spec)).toThrow(/needs a value/);
        expect(() => parse(["--output", "--recursive"], spec)).toThrow(/needs a value/);
        expect(() => parse(["-c", "many"], spec)).toThrow(/must be a number/);
        expect(() => parse(["--level", "max"], spec)).toThrow(/one of: medium, high, ultra/);
    });
});

describe("helpers", () => {
    it("suggests the closest word only when it is close", () => {
        expect(suggestion("logn", ["login", "logout"])).toBe("Did you mean login?");
        expect(suggestion("zzzzzz", ["login", "logout"])).toBeUndefined();
    });

    it("splits key=value pairs", () => {
        expect(pairs(["Cache-Control=max-age=60", "a:b"], "--x")).toEqual({ "Cache-Control": "max-age=60", a: "b" });
        expect(() => pairs(["nope"], "--x")).toThrow(UsageError);
        expect(pairs(undefined, "--x")).toBeUndefined();
    });
});
