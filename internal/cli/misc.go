package cli

// The small commands: status, open, config, init, doctor, webhooks verify.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type pingResult struct {
	ok     bool
	ms     int64
	detail string
}

func ping(ctx context.Context, address string) pingResult {
	started := time.Now()
	response, err := request(ctx, address, requestOptions{Timeout: 10 * time.Second})
	ms := time.Since(started).Milliseconds()

	if err != nil {
		return pingResult{ok: false, ms: ms, detail: err.Error()}
	}

	if response.Status >= 500 {
		return pingResult{ok: false, ms: ms, detail: fmt.Sprintf("HTTP %d", response.Status)}
	}

	return pingResult{ok: true, ms: ms, detail: durationText(float64(ms))}
}

func runStatus(_ []string, _ Flags, ctx *Ctx) (int, error) {
	wait := spinner("Checking Compressor")
	api := ping(ctx.Context, ctx.APIURL+"/v1/status")

	wait.stop()

	switch {
	case tty.JSON:
		fmt.Fprintln(os.Stdout, prettyJSON(NewOM("api", NewOM("url", ctx.APIURL, "ok", api.ok, "latency_ms", api.ms))))
	case api.ok:
		out(fmt.Sprintf("%s The API is up %s", symOK(), dim(fmt.Sprintf("(%s, %s)", ctx.APIURL, api.detail))))
	default:
		out(fmt.Sprintf("%s The API cannot be reached %s", symFail(), dim(fmt.Sprintf("(%s: %s)", ctx.APIURL, api.detail))))
	}

	if api.ok {
		return 0, nil
	}

	return 1, nil
}

func runOpen(positionals []string, flags Flags, ctx *Ctx) (int, error) {
	names := []string{"dashboard", "keys", "webhooks", "storage", "billing", "docs", "sdks"}
	pages := map[string]string{
		"dashboard": ctx.AppURL,
		"keys":      ctx.AppURL + "/api/keys",
		"webhooks":  ctx.AppURL + "/api/webhooks",
		"storage":   ctx.AppURL + "/api/storage",
		"billing":   ctx.AppURL + "/billing/plans",
		"docs":      DocsURL,
		"sdks":      "https://compressor.app/docs/api/sdks",
	}

	page := "dashboard"

	if len(positionals) > 0 {
		page = positionals[0]
	}

	address, ok := pages[page]

	if !ok {
		hint := suggestion(page, names, "")

		if hint == "" {
			hint = "Pages: " + strings.Join(names, ", ")
		}

		return 0, usage(fmt.Sprintf("Unknown page %q", page), hint)
	}

	if flags.True("print") || tty.JSON || !openBrowser(address) {
		out(address)
	} else {
		note(fmt.Sprintf("%s Opened %s", symOK(), underline(address)))
	}

	return 0, nil
}

func runConfig(positionals []string, _ Flags, ctx *Ctx) (int, error) {
	action, key := "list", ""

	if len(positionals) > 0 {
		action = positionals[0]
	}

	if len(positionals) > 1 {
		key = positionals[1]
	}

	settings := map[string]any{}

	for name, value := range ctx.Config.Settings {
		settings[name] = value
	}

	unknown := func() error {
		return usage(fmt.Sprintf("Unknown setting %q", key), suggestion(key, settingNames(), ""))
	}

	switch action {
	case "path":
		out(configPath())

		return 0, nil

	case "list":
		if tty.JSON {
			fmt.Fprintln(os.Stdout, prettyJSON(settings))

			return 0, nil
		}

		rows := [][2]string{}

		for _, setting := range Settings {
			value := dim("not set")

			if saved, ok := settings[setting.Name]; ok {
				value = bold(show(saved))
			}

			rows = append(rows, [2]string{setting.Name, value + "  " + dim(setting.Desc)})
		}

		for _, line := range fields(rows) {
			out(line)
		}

		note(dim("\n" + configPath()))

		return 0, nil

	case "get":
		if key == "" {
			return 0, usage("Usage: cmpsr config get <setting>")
		}

		if findSetting(key) == nil {
			return 0, unknown()
		}

		saved, ok := settings[key]

		if !ok {
			return 1, nil
		}

		out(show(saved))

		return 0, nil

	case "set":
		if key == "" || len(positionals) < 3 {
			return 0, usage("Usage: cmpsr config set <setting> <value>", "Settings: "+strings.Join(settingNames(), ", "))
		}

		if findSetting(key) == nil {
			return 0, unknown()
		}

		value, err := parseSetting(key, strings.Join(positionals[2:], " "))

		if err != nil {
			return 0, err
		}

		settings[key] = value
		ctx.Config.Settings = settings

		if err := saveConfig(ctx.Config); err != nil {
			return 0, err
		}

		note(fmt.Sprintf("%s %s = %s", symOK(), key, bold(show(value))))

		return 0, nil

	case "unset":
		if key == "" {
			return 0, usage("Usage: cmpsr config unset <setting>")
		}

		delete(settings, key)
		ctx.Config.Settings = settings

		if err := saveConfig(ctx.Config); err != nil {
			return 0, err
		}

		note(fmt.Sprintf("%s %s is back to its default", symOK(), key))

		return 0, nil
	}

	return 0, usage(fmt.Sprintf("Unknown action %q", action), "Usage: cmpsr config <list|get|set|unset|path>")
}

const projectTemplate = `{
  "defaults": {
    "level": "high"
  },
  "presets": {
    "web": {
      "format": [
        "webp",
        "mp4"
      ],
      "width": 1920
    },
    "thumbnail": {
      "format": [
        "webp"
      ],
      "resize": "400x400",
      "mode": "cover"
    },
    "archive": {
      "level": "ultra",
      "in-place": true,
      "backup": true
    }
  }
}
`

func runInit(_ []string, flags Flags, _ *Ctx) (int, error) {
	path := ".cmpsrrc.json"

	if exists(path) && !flags.True("force") {
		return 0, usage(path+" already exists", "Use --force to replace it.")
	}

	if err := os.WriteFile(path, []byte(projectTemplate), 0o644); err != nil {
		return 0, err
	}

	note(fmt.Sprintf("%s Created %s", symOK(), bold(path)))
	note(dim("  defaults apply to every run in this folder; presets are used with --preset <name>:"))
	note(dim("  cmpsr images/ -r --preset web"))

	return 0, nil
}

type check struct {
	// nil is a warning.
	ok     *bool
	label  string
	detail string
}

func (c check) MarshalJSON() ([]byte, error) {
	return encodeJSON(NewOM("ok", c.ok, "label", c.label, "detail", c.detail))
}

func runDoctor(_ []string, _ Flags, ctx *Ctx) (int, error) {
	yes, no := true, false
	checks := []check{{ok: &yes, label: "cmpsr", detail: fmt.Sprintf("%s on %s-%s", Version, runtime.GOOS, runtime.GOARCH)}}

	wait := spinner("Running checks")
	api := ping(ctx.Context, ctx.APIURL+"/v1/status")

	if api.ok {
		checks = append(checks, check{ok: &yes, label: "API", detail: fmt.Sprintf("%s answered in %s", ctx.APIURL, api.detail)})
	} else {
		checks = append(checks, check{ok: &no, label: "API", detail: fmt.Sprintf("%s - %s", ctx.APIURL, api.detail)})
	}

	if key := ctx.Key(); key == nil {
		checks = append(checks, check{ok: &no, label: "API key", detail: "none found. Run `cmpsr login`."})
	} else {
		where := storageLabel(firstNonEmpty(ctx.Profile.Storage, storageFile))

		switch key.Source {
		case "env":
			where = "COMPRESSOR_API_KEY"
		case "flag":
			where = "--api-key"
		}

		client, err := ctx.Client(0, 0)

		var data *Account

		if err == nil {
			data, err = client.Account()
		}

		if err != nil {
			checks = append(checks, check{ok: &no, label: "API key", detail: fmt.Sprintf("from %s: %s", where, explain(err, ctx.AppURL).Message)})
		} else {
			checks = append(checks, check{ok: &yes, label: "API key", detail: fmt.Sprintf("%q from %s is valid", data.Key.Name, where)})

			if data.Quota != nil {
				left := 0.0

				if data.Quota.Limit > 0 {
					left = data.Quota.Remaining / data.Quota.Limit
				}

				state := &yes

				if left <= 0 {
					state = &no
				} else if left <= 0.05 {
					state = nil
				}

				checks = append(checks, check{ok: state, label: "Quota", detail: fmt.Sprintf("%.1f%% left this period", left*100)})
			}
		}
	}

	projectDetail := "none (create one with `cmpsr init`)"

	if project, err := findProjectFile("."); err != nil {
		checks = append(checks, check{ok: &no, label: "Project file", detail: err.Error()})
	} else {
		if project != nil {
			projectDetail = project.Path
		}

		checks = append(checks, check{ok: &yes, label: "Project file", detail: projectDetail})
	}

	checks = append(checks, check{ok: &yes, label: "Settings", detail: configPath()})
	wait.stop()

	failed := false

	for _, entry := range checks {
		failed = failed || (entry.ok != nil && !*entry.ok)
	}

	if tty.JSON {
		fmt.Fprintln(os.Stdout, prettyJSON(checks))
	} else {
		size := 0

		for _, entry := range checks {
			size = max(size, len(entry.label))
		}

		for _, entry := range checks {
			symbol := symWarn()

			if entry.ok != nil && *entry.ok {
				symbol = symOK()
			} else if entry.ok != nil {
				symbol = symFail()
			}

			out(fmt.Sprintf("%s %s  %s", symbol, pad(entry.label, size), dim(entry.detail)))
		}
	}

	if failed {
		return 1, nil
	}

	return 0, nil
}

// runWebhooks checks the signature of a webhook the way a receiver should.
func runWebhooks(positionals []string, flags Flags, _ *Ctx) (int, error) {
	if len(positionals) == 0 || positionals[0] != "verify" {
		return 0, usage("Usage: cmpsr webhooks verify --secret <whsec_…> --signature <header> [file]")
	}

	secret, _ := flags.Str("secret")

	if secret == "" {
		secret = os.Getenv("COMPRESSOR_WEBHOOK_SECRET")
	}

	signature, _ := flags.Str("signature")

	if secret == "" || signature == "" {
		return 0, usage("--secret and --signature are needed", "The signature is the value of the Compressor-Signature header. The secret can also come from COMPRESSOR_WEBHOOK_SECRET.")
	}

	var body []byte
	var err error

	if len(positionals) > 1 && positionals[1] != "-" {
		body, err = os.ReadFile(positionals[1])
	} else {
		body, err = io.ReadAll(stdin)
	}

	if err != nil {
		return 0, err
	}

	parts := map[string][]string{}

	for _, item := range strings.Split(signature, ",") {
		if separator := strings.Index(item, "="); separator > 0 {
			name := strings.TrimSpace(item[:separator])

			parts[name] = append(parts[name], strings.TrimSpace(item[separator+1:]))
		}
	}

	malformed := usage("The signature is malformed", "Expected t=<unix seconds>,v1=<hex signature>")

	if len(parts["t"]) == 0 || len(parts["v1"]) == 0 {
		return 0, malformed
	}

	timestamp, err := strconv.ParseFloat(parts["t"][0], 64)

	if err != nil || math.IsInf(timestamp, 0) || math.IsNaN(timestamp) {
		return 0, malformed
	}

	mac := hmac.New(sha256.New, []byte(secret))

	mac.Write([]byte(formatNumber(timestamp) + "."))
	mac.Write(body)

	expected := mac.Sum(nil)
	matches := false

	for _, value := range parts["v1"] {
		if given, err := hex.DecodeString(value); err == nil && hmac.Equal(given, expected) {
			matches = true
		}
	}

	tolerance := 300.0

	if value, ok := flags.Num("tolerance"); ok {
		tolerance = value
	}

	age := math.Round(float64(time.Now().UnixMilli())/1000 - timestamp)
	fresh := tolerance == 0 || math.Abs(age) <= tolerance

	switch {
	case tty.JSON:
		fmt.Fprintln(os.Stdout, prettyJSON(NewOM("valid", matches && fresh, "signature_matches", matches, "age_seconds", age)))
	case !matches:
		out(symFail() + " The signature does not match this payload and secret.")
	case !fresh:
		out(fmt.Sprintf("%s The signature matches, but it is %.0f seconds old %s", symFail(), age, dim(fmt.Sprintf("(tolerance %ss; --tolerance 0 turns the check off)", formatNumber(tolerance)))))
	default:
		out(fmt.Sprintf("%s The signature is valid %s", symOK(), dim(fmt.Sprintf("(signed %.0f seconds ago)", age))))
	}

	if matches && fresh {
		return 0, nil
	}

	return 1, nil
}

// isCancelled reports whether an error only says that the user pressed Ctrl+C.
func isCancelled(err error) bool {
	return errors.Is(err, context.Canceled)
}
