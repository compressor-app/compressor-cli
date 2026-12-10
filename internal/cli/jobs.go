package cli

// cmpsr jobs get | wait | download

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func showJob(job *Job) {
	if tty.JSON {
		fmt.Fprintln(os.Stdout, prettyJSON(job))
		return
	}

	status := yellow(job.Status)

	switch job.Status {
	case "completed":
		status = green(job.Status)
	case "failed":
		status = red(job.Status)
	}

	rows := [][2]string{{"Job", job.ID}, {"Status", status}}

	if job.Input != nil {
		rows = append(rows, [2]string{"Input", fmt.Sprintf("%s %s", job.Input.Name, dim(fmt.Sprintf("%s, %s", job.Input.Format, bytesText(job.Input.Size))))})
	}

	if job.Output != nil {
		rows = append(rows, [2]string{"Output", fmt.Sprintf("%s %s", job.Output.Name, dim(fmt.Sprintf("%s, %s", job.Output.Format, bytesText(job.Output.Size))))})
	}

	if job.Input != nil && job.Output != nil {
		rows = append(rows, [2]string{"Change", percentText(job.Input.Size, job.Output.Size)})
	}

	if job.Error != nil {
		rows = append(rows, [2]string{"Error", fmt.Sprintf("%s %s", red(job.Error.Message), dim(job.Error.Code))})
	}

	if job.URL != nil && *job.URL != "" {
		rows = append(rows, [2]string{"URL", *job.URL})
	}

	for _, line := range fields(rows) {
		out(line)
	}
}

// resultName is the file name a job's result is saved under.
func resultName(job *Job) string {
	name, inputFormat, outputFormat := job.ID, "", ""

	if job.Input != nil {
		inputFormat = job.Input.Format

		if job.Input.Name != "" {
			name = job.Input.Name
		}
	}

	if job.Output != nil {
		outputFormat = job.Output.Format

		if job.Output.Name != "" {
			name = job.Output.Name
		}
	}

	return withFormat(name, inputFormat, outputFormat)
}

func saveJob(job *Job, flags Flags, ctx *Ctx) error {
	if job.URL == nil || *job.URL == "" {
		return usage(fmt.Sprintf("Job %s has no file to download.", job.ID), "Results that went to your own storage are not kept by Compressor.")
	}

	output, hasOutput := flags.Str("output")

	if output == "-" || flags.True("stdout") {
		_, err := pipeBody(ctx.Context, *job.URL, os.Stdout, nil)

		return err
	}

	name := resultName(job)
	target := name

	if hasOutput {
		target = output

		if endsWithSlash.MatchString(output) || isDirectory(output) {
			target = filepath.Join(output, name)
		}
	}

	wait := spinner("Downloading " + name)

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		wait.stop()

		return err
	}

	if _, err := download(ctx.Context, *job.URL, target, nil); err != nil {
		wait.stop()

		return err
	}

	size := ""

	if job.Output != nil {
		size = dim(fmt.Sprintf(" (%s)", bytesText(job.Output.Size)))
	}

	wait.succeed(fmt.Sprintf("Saved %s%s", bold(target), size))

	return nil
}

func runJobs(positionals []string, flags Flags, ctx *Ctx) (int, error) {
	action, id := "", ""

	if len(positionals) > 0 {
		action = positionals[0]
	}

	if len(positionals) > 1 {
		id = positionals[1]
	}

	if !contains([]string{"get", "wait", "download"}, action) {
		return 0, usage("Usage: cmpsr jobs <get|wait|download> <job id>")
	}

	if id == "" {
		return 0, usage(fmt.Sprintf("Usage: cmpsr jobs %s <job id>", action))
	}

	client, err := ctx.DefaultClient()

	if err != nil {
		return 0, err
	}

	job, err := client.Job(id)

	if err != nil {
		return 0, err
	}

	if action == "get" {
		showJob(job)

		if job.Status == "failed" {
			return 1, nil
		}

		return 0, nil
	}

	if job.Status == "enqueued" || job.Status == "processing" {
		timeout := 900.0

		if value, ok := flags.Num("timeout"); ok {
			timeout = value
		}

		wait := spinner(fmt.Sprintf("Job %s is %s", id, job.Status))

		job, err = client.Wait(id, func(current *Job) {
			wait.update(fmt.Sprintf("Job %s is %s", id, current.Status))
		}, time.Duration(timeout*float64(time.Second)))

		wait.stop()

		if err != nil {
			var failed *JobFailedError

			if errors.As(err, &failed) {
				showJob(failed.Job)

				return 1, nil
			}

			return 0, err
		}
	}

	if job.Status == "failed" {
		showJob(job)

		return 1, nil
	}

	output, hasOutput := flags.Str("output")

	if action == "download" || hasOutput || flags.True("stdout") {
		if err := saveJob(job, flags, ctx); err != nil {
			return 0, err
		}

		if tty.JSON && !flags.True("stdout") && output != "-" {
			fmt.Fprintln(os.Stdout, prettyJSON(job))
		}
	} else {
		showJob(job)
	}

	return 0, nil
}
