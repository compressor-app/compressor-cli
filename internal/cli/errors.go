package cli

// Turning whatever went wrong into something a person can act on.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

type Explained struct {
	Message   string
	Code      string
	RequestID string
	// What the ID refers to: "request" or "job".
	RequestKind string
	// What to do about it.
	Hint string
	// One line per invalid option.
	Details []string
	// Nothing else in the batch can succeed either.
	Fatal    bool
	ExitCode int
}

func explain(err error, appURL string) *Explained {
	result := &Explained{Message: err.Error(), RequestKind: "request", Details: []string{}, ExitCode: 1}

	if appURL == "" {
		appURL = DefaultAppURL
	}

	var usageError *UsageError
	var authError *AuthError
	var jobFailed *JobFailedError
	var apiError *APIError
	var networkError *NetworkError
	var pathError *fs.PathError

	switch {
	case errors.As(err, &usageError):
		result.Hint = usageError.Hint
		result.ExitCode = 2

	case errors.As(err, &authError):
		result.Hint = "Run `cmpsr login`, or set COMPRESSOR_API_KEY."
		result.Fatal = true
		result.ExitCode = 3

	case errors.As(err, &jobFailed):
		result.Code = "processing_failed"

		if jobFailed.Job.Error != nil && jobFailed.Job.Error.Code != "" {
			result.Code = jobFailed.Job.Error.Code
		}

		result.RequestID = jobFailed.Job.ID
		result.RequestKind = "job"

	case errors.As(err, &apiError):
		result.Code = apiError.Code
		result.RequestID = apiError.RequestID

		for _, entry := range apiError.Errors {
			if entry.Field != "" {
				result.Details = append(result.Details, entry.Field+": "+entry.Message)
			} else {
				result.Details = append(result.Details, entry.Message)
			}
		}

		switch {
		case apiError.Status == 401:
			result.Message = "The API key was not accepted."
			result.Hint = "Run `cmpsr login` to connect again, or check COMPRESSOR_API_KEY."
			result.Fatal = true
			result.ExitCode = 3
		case apiError.Status == 402:
			result.Hint = fmt.Sprintf("See your usage with `cmpsr account`, or change plans at %s/billing/plans", appURL)
			result.Fatal = true
		case apiError.Status == 403:
			result.Hint = fmt.Sprintf("API access depends on your plan: %s/billing/plans", appURL)
			result.Fatal = true
		case apiError.Status == 429:
			if apiError.RetryAfter > 0 {
				result.Hint = fmt.Sprintf("Try again in %s seconds, or lower --concurrency.", formatNumber(apiError.RetryAfter))
			} else {
				result.Hint = "Try again shortly, or lower --concurrency."
			}
		case apiError.Status >= 500 && apiError.Code != "job_timeout":
			result.Hint = "This is on our side. Try again; if it keeps happening, send us the request ID."
		}

	case errors.As(err, &networkError):
		result.Message = "Could not reach Compressor: " + networkError.Message
		result.Code = "network_error"

	case errors.Is(err, syscall.ENOSPC):
		result.Code = "ENOSPC"
		result.Message = "The disk is full."
		result.Fatal = true

	case errors.As(err, &pathError):
		// File system errors.
		path := pathError.Path

		switch {
		case errors.Is(err, fs.ErrNotExist):
			result.Code = "ENOENT"
			result.Message = firstNonEmpty(path, "The file") + " does not exist."
		case errors.Is(err, fs.ErrPermission):
			result.Code = "EACCES"
			result.Message = "No permission to access " + firstNonEmpty(path, "the file") + "."
		}
	}

	return result
}

// reference is the dim line under an error: its code and the ID to quote to support.
func reference(explained *Explained) string {
	parts := []string{}

	if explained.Code != "" {
		parts = append(parts, explained.Code)
	}

	if explained.RequestID != "" {
		parts = append(parts, explained.RequestKind+" "+explained.RequestID)
	}

	return strings.Join(parts, " · ")
}

// report prints an error that ends the command and returns the exit code.
func report(err error, ctx *Ctx) int {
	appURL := ""

	if ctx != nil {
		appURL = ctx.AppURL
	}

	explained := explain(err, appURL)
	lines := []string{symFail() + " " + explained.Message}

	for _, detail := range explained.Details {
		lines = append(lines, "  "+dim("-")+" "+detail)
	}

	var usageError *UsageError

	if ref := reference(explained); ref != "" && !errors.As(err, &usageError) {
		lines = append(lines, "  "+dim(ref))
	}

	if explained.Hint != "" {
		lines = append(lines, "  "+explained.Hint)
	}

	// Errors are always printed.
	live.above(strings.Join(lines, "\n"), os.Stderr)

	return explained.ExitCode
}
