package cli

// What every command needs: the settings, the profile, and an API client
// built from whichever key applies.

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
)

// AuthError means no API key could be found. Exit code 3.
type AuthError struct {
	Message string
}

func (e *AuthError) Error() string {
	return e.Message
}

// KeyInfo is an API key and where it came from: "flag", "env" or "profile".
type KeyInfo struct {
	Value  string
	Source string
}

type Ctx struct {
	Config      *Config
	ProfileName string
	Profile     Profile
	APIURL      string
	AppURL      string
	// Cancelled when the user presses Ctrl+C.
	Context context.Context

	flagKey string
	keyOnce sync.Once
	key     *KeyInfo
}

var profileNamePattern = regexp.MustCompile(`^[\w.-]{1,40}$`)

func trimURL(url string) string {
	return strings.TrimRight(url, "/")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}

	return ""
}

func newCtx(flags Flags, context context.Context) (*Ctx, error) {
	config, err := loadConfig()

	if err != nil {
		return nil, err
	}

	flagProfile, _ := flags.Str("profile")
	profileName := activeProfile(config, flagProfile)

	if flagProfile != "" && !profileNamePattern.MatchString(profileName) {
		return nil, usage("A profile name may contain letters, digits, dots, dashes and underscores.")
	}

	ctx := &Ctx{Config: config, ProfileName: profileName, Profile: config.Profiles[profileName], Context: context}

	ctx.flagKey, _ = flags.Str("api-key")

	flagAPI, _ := flags.Str("api-url")
	flagApp, _ := flags.Str("app-url")
	settingAPI, _ := ctx.Setting("api-url").(string)
	settingApp, _ := ctx.Setting("app-url").(string)

	ctx.APIURL = trimURL(firstNonEmpty(flagAPI, os.Getenv("COMPRESSOR_API_URL"), ctx.Profile.APIURL, settingAPI, DefaultAPIURL))
	ctx.AppURL = trimURL(firstNonEmpty(flagApp, os.Getenv("COMPRESSOR_APP_URL"), ctx.Profile.AppURL, settingApp, DefaultAppURL))

	return ctx, nil
}

// Setting returns a saved setting, or nil.
func (c *Ctx) Setting(key string) any {
	return c.Config.Settings[key]
}

// Key returns the key that applies and where it came from, or nil.
func (c *Ctx) Key() *KeyInfo {
	c.keyOnce.Do(func() {
		if c.flagKey != "" {
			c.key = &KeyInfo{Value: c.flagKey, Source: "flag"}
		} else if env := os.Getenv("COMPRESSOR_API_KEY"); env != "" {
			c.key = &KeyInfo{Value: env, Source: "env"}
		} else if c.Profile.Storage != "" {
			if stored := readKey(c.ProfileName, c.Profile.Storage); stored != "" {
				c.key = &KeyInfo{Value: stored, Source: "profile"}
			}
		}
	})

	return c.key
}

// Client builds an API client. A negative retries or a zero timeout keeps the default.
func (c *Ctx) Client(retries int, timeoutSeconds float64) (*Client, error) {
	found := c.Key()

	if found == nil {
		if c.ProfileName == "default" {
			return nil, &AuthError{Message: "You are not logged in."}
		}

		return nil, &AuthError{Message: fmt.Sprintf("You are not logged in to the profile %q.", c.ProfileName)}
	}

	return NewClient(ClientOptions{APIKey: found.Value, APIURL: c.APIURL, Context: c.Context, Retries: retries, Timeout: timeoutSeconds}), nil
}

// DefaultClient builds a client with the default retries and timeout.
func (c *Ctx) DefaultClient() (*Client, error) {
	return c.Client(-1, 0)
}
