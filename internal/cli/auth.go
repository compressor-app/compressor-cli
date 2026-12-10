package cli

// cmpsr login, logout and account.

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// openBrowser opens a URL in the default browser. It reports false when that is not possible.
func openBrowser(address string) bool {
	if !isURL(address) {
		return false
	}

	var cmd *exec.Cmd

	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", address)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	default:
		cmd = exec.Command("xdg-open", address)
	}

	if err := cmd.Start(); err != nil {
		return false
	}

	// Let it go; we do not wait for the browser.
	go cmd.Wait()

	return true
}

// copyToClipboard puts text on the clipboard. It reports false when no clipboard tool is there.
func copyToClipboard(text string) bool {
	var tools [][]string

	switch runtime.GOOS {
	case "darwin":
		tools = [][]string{{"pbcopy"}}
	case "windows":
		tools = [][]string{{"clip"}}
	default:
		tools = [][]string{{"wl-copy"}, {"xclip", "-selection", "clipboard"}, {"xsel", "--clipboard", "--input"}}
	}

	for _, tool := range tools {
		cmd := exec.Command(tool[0], tool[1:]...)
		cmd.Stdin = strings.NewReader(text)

		if err := cmd.Start(); err != nil {
			continue
		}

		finished := make(chan error, 1)

		go func() { finished <- cmd.Wait() }()

		select {
		case err := <-finished:
			if err == nil {
				return true
			}
		case <-time.After(3 * time.Second):
			cmd.Process.Kill()
		}
	}

	return false
}

func saveProfile(ctx *Ctx, profile Profile) error {
	if ctx.Config.Profiles == nil {
		ctx.Config.Profiles = map[string]Profile{}
	}

	// Custom addresses are remembered with the profile, so later commands use them too.
	if ctx.APIURL != DefaultAPIURL {
		profile.APIURL = ctx.APIURL
	}

	if ctx.AppURL != DefaultAppURL {
		profile.AppURL = ctx.AppURL
	}

	profile.LoggedInAt = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	ctx.Config.Profiles[ctx.ProfileName] = profile

	return saveConfig(ctx.Config)
}

func runLogin(_ []string, flags Flags, ctx *Ctx) (int, error) {
	// With a key in hand: check it and store it.
	if _, given := flags.Str("api-key"); flags.True("with-key") || given {
		key, _ := flags.Str("api-key")

		if flags.True("with-key") {
			data, _ := io.ReadAll(stdin)
			key = strings.TrimSpace(string(data))
		}

		if key == "" {
			return 0, usage("No API key on standard input", "Usage: echo $KEY | cmpsr login --with-key")
		}

		wait := spinner("Checking the API key")
		account, err := NewClient(ClientOptions{APIKey: key, APIURL: ctx.APIURL, Context: ctx.Context, Retries: -1}).Account()

		if err != nil {
			wait.stop()

			return 0, err
		}

		storage, err := storeKey(ctx.ProfileName, key)

		if err == nil {
			err = saveProfile(ctx, Profile{Storage: storage, KeyName: account.Key.Name, KeyPrefix: account.Key.Prefix, AccountID: account.Account.ID, Managed: false})
		}

		if err != nil {
			wait.stop()

			return 0, err
		}

		wait.succeed(fmt.Sprintf("Logged in with the key %s %s", bold(account.Key.Name), dim("("+account.Key.Prefix+"…)")))
		note(dim(fmt.Sprintf("  Saved to %s.", storageLabel(storage))))

		return 0, nil
	}

	if key := ctx.Key(); ctx.Profile.Storage != "" && key != nil && key.Source == "profile" && !flags.True("force") {
		as := ""

		if ctx.Profile.Email != "" {
			as = " as " + bold(ctx.Profile.Email)
		}

		note(fmt.Sprintf("%s Already logged in%s. Use %s to connect again.", symInfo(), as, bold("cmpsr login --force")))

		return 0, nil
	}

	start := spinner("Contacting Compressor")
	request, err := startDeviceLogin(ctx.Context, ctx.AppURL)

	start.stop()

	if err != nil {
		return 0, err
	}

	interactive := isTerminal(os.Stdin) && isTerminal(os.Stderr) && !tty.JSON
	copied := !flags.False("copy") && copyToClipboard(request.UserCode)
	address := request.VerificationURI

	hint := ""

	if copied {
		hint = dim("  (copied to your clipboard)")
	}

	note("")
	note(fmt.Sprintf("  Your one-time code: %s%s", bold(orange(request.UserCode)), hint))
	note("")

	opened := false

	if !flags.False("browser") && interactive {
		live.write(fmt.Sprintf("  Press %s to open %s in your browser ", bold("Enter"), underline(address)), os.Stderr)

		if err := waitForEnter(ctx.Context); err != nil {
			return 0, err
		}

		opened = openBrowser(address)
	}

	if !opened {
		note(fmt.Sprintf("  Open %s and enter the code.", underline(address)))
	}

	note("")

	wait := spinner("Waiting for you to confirm in the browser")
	deadline := time.Now().Add(time.Duration(request.ExpiresIn * float64(time.Second)))
	interval := time.Duration(math.Max(1, firstNumber(request.Interval, 2)) * float64(time.Second))
	expired := usage("The code expired before it was confirmed.", "Run `cmpsr login` again.")

	var token *DeviceToken

	for token == nil {
		if err := sleep(ctx.Context, interval); err != nil {
			wait.stop()

			return 0, err
		}

		if time.Now().After(deadline) {
			wait.stop()

			return 0, expired
		}

		token, err = pollDeviceLogin(ctx.Context, ctx.AppURL, request.DeviceCode)

		var apiError *APIError

		// A dropped connection while waiting is not the end; an answer that says no is.
		if errors.As(err, &apiError) {
			wait.stop()

			switch apiError.Code {
			case "access_denied":
				return 0, usage("The request was cancelled in the browser.")
			case "expired_token":
				return 0, expired
			}

			return 0, err
		}
	}

	// A key from an earlier login on this profile is no longer needed.
	var previous *KeyInfo

	if ctx.Profile.Managed {
		previous = ctx.Key()
	}

	storage, err := storeKey(ctx.ProfileName, token.APIKey)

	if err == nil {
		err = saveProfile(ctx, Profile{Storage: storage, KeyName: token.Key.Name, KeyPrefix: token.Key.Prefix, Email: token.User.Email, AccountID: token.Account.ID, Managed: true})
	}

	if err != nil {
		wait.stop()

		return 0, err
	}

	if previous != nil && previous.Source == "profile" && previous.Value != token.APIKey {
		revokeKey(ctx.Context, ctx.AppURL, previous.Value)
	}

	wait.succeed("Logged in as " + bold(token.User.Email))
	note(dim(fmt.Sprintf("  API key %q saved to %s.", token.Key.Name, storageLabel(storage))))
	note(dim("  Try it: cmpsr photo.jpg"))

	return 0, nil
}

func firstNumber(values ...float64) float64 {
	for _, value := range values {
		if value != 0 {
			return value
		}
	}

	return 0
}

func runLogout(_ []string, flags Flags, ctx *Ctx) (int, error) {
	profile := ctx.Profile

	if profile.Storage == "" {
		where := ""

		if ctx.ProfileName != "default" {
			where = fmt.Sprintf(" to the profile %q", ctx.ProfileName)
		}

		note(fmt.Sprintf("%s Not logged in%s.", symInfo(), where))

		if os.Getenv("COMPRESSOR_API_KEY") != "" {
			note(dim("  COMPRESSOR_API_KEY is set in your environment and is still used."))
		}

		return 0, nil
	}

	// A key made by `cmpsr login` belongs to this computer: delete it for good.
	revoked := false

	if profile.Managed && !flags.True("keep-key") {
		// The saved key, even when COMPRESSOR_API_KEY is set for this run.
		if stored := readKey(ctx.ProfileName, profile.Storage); stored != "" {
			err := revokeKey(ctx.Context, ctx.AppURL, stored)

			var apiError *APIError

			if err == nil {
				revoked = true
			} else if !(errors.As(err, &apiError) && apiError.Status == 401) {
				warn(fmt.Sprintf("The API key could not be deleted from your account. Delete %q at %s/api/keys", profile.KeyName, ctx.AppURL))
			}
		}
	}

	if err := deleteKey(ctx.ProfileName, profile.Storage); err != nil {
		return 0, err
	}

	delete(ctx.Config.Profiles, ctx.ProfileName)

	if err := saveConfig(ctx.Config); err != nil {
		return 0, err
	}

	what := ""

	if revoked {
		what = fmt.Sprintf(" and deleted the API key %q", profile.KeyName)
	}

	note(fmt.Sprintf("%s Logged out%s.", symOK(), what))

	return 0, nil
}

func runAccount(_ []string, _ Flags, ctx *Ctx) (int, error) {
	key := ctx.Key()
	wait := spinner("Loading your account")
	client, err := ctx.DefaultClient()

	var data *Account

	if err == nil {
		data, err = client.Account()
	}

	wait.stop()

	if err != nil {
		return 0, err
	}

	if tty.JSON {
		output := NewOM("profile", ctx.ProfileName, "email", nullable(ctx.Profile.Email), "key_source", key.Source, "api_url", ctx.APIURL)

		for _, name := range data.Raw.Keys() {
			if name != "id" {
				value, _ := data.Raw.Get(name)
				output.Set(name, value)
			}
		}

		fmt.Fprintln(os.Stdout, prettyJSON(output))

		return 0, nil
	}

	source := ""

	switch key.Source {
	case "env":
		source = "COMPRESSOR_API_KEY"
	case "flag":
		source = "--api-key"
	default:
		source = "profile"

		if ctx.Profile.Storage != "" {
			source = storageLabel(ctx.Profile.Storage)
		}

		if ctx.ProfileName != "default" {
			source += fmt.Sprintf(", profile %q", ctx.ProfileName)
		}
	}

	rows := [][2]string{}

	if ctx.Profile.Email != "" && key.Source == "profile" {
		rows = append(rows, [2]string{"Logged in as", bold(ctx.Profile.Email)})
	}

	rows = append(rows, [2]string{"Account", data.Account.ID})
	rows = append(rows, [2]string{"API key", fmt.Sprintf("%s %s", data.Key.Name, dim(fmt.Sprintf("(%s…) from %s", data.Key.Prefix, source)))})

	if data.Account.MaxFileSize != nil && *data.Account.MaxFileSize > 0 {
		rows = append(rows, [2]string{"Largest file", bytesText(*data.Account.MaxFileSize)})
	}

	if quota := data.Quota; quota != nil {
		used := 0.0

		if quota.Limit > 0 {
			used = quota.Used / quota.Limit
		}

		rows = append(rows, [2]string{"Quota", fmt.Sprintf("%s  %s of %s %s", bar(used, 20), bytesText(quota.Used), bytesText(quota.Limit), dim(fmt.Sprintf("(%.1f%%)", used*100)))})
		rows = append(rows, [2]string{"Remaining", bytesText(quota.Remaining)})

		if quota.ResetsAt != nil && *quota.ResetsAt > 0 {
			date := time.Unix(int64(*quota.ResetsAt), 0).UTC()
			days := int(math.Max(0, math.Ceil(time.Until(date).Hours()/24)))

			rows = append(rows, [2]string{"Resets", fmt.Sprintf("%s %s", date.Format("2006-01-02"), dim(fmt.Sprintf("(in %d %s)", days, plural(days, "day", "days"))))})
		}
	} else {
		rows = append(rows, [2]string{"Quota", dim("billed by usage")})
	}

	if ctx.APIURL != DefaultAPIURL {
		rows = append(rows, [2]string{"API", ctx.APIURL})
	}

	for _, line := range fields(rows) {
		out(line)
	}

	return 0, nil
}
