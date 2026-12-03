// cmpsr jobs get | wait | download

import { mkdir } from "node:fs/promises";
import { dirname, join } from "node:path";
import { existsSync, statSync } from "node:fs";
import { UsageError } from "../args";
import type { Flags } from "../args";
import { JobFailedError, download, pipeBody } from "../api";
import type { Job } from "../api";
import type { Context } from "../context";
import { withFormat } from "../files";
import { bytes, c, fields, out, percent, spinner, term } from "../ui";

function show(job: Job): void {
    if (term.json) {
        process.stdout.write(`${JSON.stringify(job, null, 2)}\n`);
        return;
    }

    const status =
        job.status === "completed" ? c.green(job.status) : job.status === "failed" ? c.red(job.status) : c.yellow(job.status);

    const rows: Array<[string, string]> = [
        ["Job", job.id],
        ["Status", status]
    ];

    if (job.input) {
        rows.push(["Input", `${job.input.name} ${c.dim(`${job.input.format}, ${bytes(job.input.size)}`)}`]);
    }

    if (job.output) {
        rows.push(["Output", `${job.output.name} ${c.dim(`${job.output.format}, ${bytes(job.output.size)}`)}`]);
    }

    if (job.input && job.output) {
        rows.push(["Change", percent(job.input.size, job.output.size)]);
    }

    if (job.error) {
        rows.push(["Error", `${c.red(job.error.message)} ${c.dim(job.error.code)}`]);
    }

    if (job.url) {
        rows.push(["URL", job.url]);
    }

    for (const line of fields(rows)) {
        out(line);
    }
}

async function save(job: Job, flags: Flags, ctx: Context): Promise<void> {
    if (!job.url) {
        throw new UsageError(`Job ${job.id} has no file to download.`, "Results that went to your own storage are not kept by Compressor.");
    }

    const output = flags.output as string | undefined;

    if (output === "-" || flags.stdout === true) {
        await pipeBody(job.url, process.stdout, undefined, ctx.signal);
        return;
    }

    const name = withFormat(job.output?.name || job.input?.name || job.id, job.input?.format ?? null, job.output?.format ?? null);
    const isDirectory = output !== undefined && (/[\\/]$/.test(output) || (existsSync(output) && statSync(output).isDirectory()));
    const target = output === undefined ? name : isDirectory ? join(output, name) : output;
    const wait = spinner(`Downloading ${name}`);

    try {
        await mkdir(dirname(target), { recursive: true });
        await download(job.url, target, undefined, ctx.signal);
    } catch (err) {
        wait.stop();
        throw err;
    }

    wait.succeed(`Saved ${c.bold(target)}${job.output ? c.dim(` (${bytes(job.output.size)})`) : ""}`);
}

export async function jobs(positionals: string[], flags: Flags, ctx: Context): Promise<number> {
    const [action, id] = positionals;

    if (!action || !["get", "wait", "download"].includes(action)) {
        throw new UsageError("Usage: cmpsr jobs <get|wait|download> <job id>");
    }

    if (!id) {
        throw new UsageError(`Usage: cmpsr jobs ${action} <job id>`);
    }

    const client = ctx.client();

    if (action === "get") {
        const job = await client.job(id);

        show(job);

        return job.status === "failed" ? 1 : 0;
    }

    let job = await client.job(id);

    if (job.status === "enqueued" || job.status === "processing") {
        const wait = spinner(`Job ${id} is ${job.status}`);

        try {
            job = await client.wait(id, (current) => wait.update(`Job ${id} is ${current.status}`), ((flags.timeout as number | undefined) ?? 900) * 1000);
        } catch (err) {
            wait.stop();

            if (err instanceof JobFailedError) {
                show(err.job);

                return 1;
            }

            throw err;
        }

        wait.stop();
    }

    if (job.status === "failed") {
        show(job);

        return 1;
    }

    if (action === "download" || flags.output !== undefined || flags.stdout === true) {
        await save(job, flags, ctx);

        if (term.json && flags.stdout !== true && flags.output !== "-") {
            process.stdout.write(`${JSON.stringify(job, null, 2)}\n`);
        }
    } else {
        show(job);
    }

    return 0;
}
