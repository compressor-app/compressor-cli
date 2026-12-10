package cli

// Where settings live.
//
//   ~/.config/cmpsr/config.json        settings and profiles (no secrets)
//   ~/.config/cmpsr/credentials.json   API keys, only when no system keychain
//                                      is available (mode 0600)
//   .cmpsrrc.json                      per-project defaults and presets, found
//                                      by walking up from the working directory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

const (
	DefaultAPIURL = "https://api.compressor.app"
	DefaultAppURL = "https://app.compressor.app"
	DocsURL       = "https://compressor.app/docs/api/cli"
)

// Profile is one saved login. The key itself is in the keychain or the credentials file.
type Profile struct {
	// Where the key is kept: "keychain" or "file".
	Storage   string `json:"storage,omitempty"`
	KeyName   string `json:"keyName,omitempty"`
	KeyPrefix string `json:"keyPrefix,omitempty"`
	Email     string `json:"email,omitempty"`
	AccountID string `json:"accountId,omitempty"`
	// The key was created by `cmpsr login` and is revoked by `cmpsr logout`.
	Managed    bool   `json:"managed"`
	LoggedInAt string `json:"loggedInAt,omitempty"`
	APIURL     string `json:"apiUrl,omitempty"`
	AppURL     string `json:"appUrl,omitempty"`
}

type Config struct {
	Profile  string             `json:"profile,omitempty"`
	Settings map[string]any     `json:"settings,omitempty"`
	Profiles map[string]Profile `json:"profiles,omitempty"`
}

func configDir() string {
	if dir := os.Getenv("CMPSR_CONFIG_DIR"); dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			return abs
		}

		return dir
	}

	if appData := os.Getenv("APPDATA"); runtime.GOOS == "windows" && appData != "" {
		return filepath.Join(appData, "cmpsr")
	}

	base := os.Getenv("XDG_CONFIG_HOME")

	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}

	return filepath.Join(base, "cmpsr")
}

func configPath() string      { return filepath.Join(configDir(), "config.json") }
func credentialsPath() string { return filepath.Join(configDir(), "credentials.json") }

// readJSON fills target from a file. It reports false when the file is not there.
func readJSON(path string, target any) (bool, error) {
	data, err := os.ReadFile(path)

	if err != nil {
		return false, nil
	}

	if err := json.Unmarshal(data, target); err != nil {
		return false, usage(fmt.Sprintf("%s is not valid JSON: %s", path, err))
	}

	return true, nil
}

// writeJSON writes through a temporary file, so a crash never leaves half a file.
func writeJSON(path string, data any, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	temporary := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())

	if err := os.WriteFile(temporary, []byte(prettyJSON(data)+"\n"), mode); err != nil {
		return err
	}

	if err := os.Rename(temporary, path); err != nil {
		os.Remove(temporary)

		return err
	}

	if runtime.GOOS != "windows" {
		return os.Chmod(path, mode)
	}

	return nil
}

func loadConfig() (*Config, error) {
	config := &Config{}

	if _, err := readJSON(configPath(), config); err != nil {
		return nil, err
	}

	return config, nil
}

func saveConfig(config *Config) error {
	return writeJSON(configPath(), config, 0o644)
}

func activeProfile(config *Config, flag string) string {
	for _, name := range []string{flag, os.Getenv("CMPSR_PROFILE"), config.Profile} {
		if name != "" {
			return name
		}
	}

	return "default"
}

// --- Settings ---------------------------------------------------------------

type Setting struct {
	Name    string
	Type    string
	Desc    string
	Choices []string
}

// Settings is what `cmpsr config set` accepts. Each one is the default of the flag of the same name.
var Settings = []Setting{
	{Name: "concurrency", Type: Number, Desc: "Files processed at the same time (default 4)"},
	{Name: "suffix", Type: String, Desc: `Added before the extension of a result (default ".min")`},
	{Name: "level", Type: String, Desc: "Default compression level", Choices: []string{"medium", "high", "ultra"}},
	{Name: "out-dir", Type: String, Desc: "Default directory for results"},
	{Name: "color", Type: Boolean, Desc: "Use colour in the output"},
	{Name: "progress", Type: Boolean, Desc: "Show spinners and progress bars"},
	{Name: "api-url", Type: String, Desc: "Address of the API"},
	{Name: "app-url", Type: String, Desc: "Address of the dashboard"},
}

func settingNames() []string {
	names := make([]string, len(Settings))

	for i, setting := range Settings {
		names[i] = setting.Name
	}

	return names
}

func findSetting(key string) *Setting {
	for i := range Settings {
		if Settings[i].Name == key {
			return &Settings[i]
		}
	}

	return nil
}

func parseSetting(key, raw string) (any, error) {
	setting := findSetting(key)

	if setting == nil {
		return nil, usage(fmt.Sprintf("Unknown setting %q", key), "Settings: "+strings.Join(settingNames(), ", "))
	}

	switch setting.Type {
	case Number:
		value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)

		if err != nil {
			return nil, usage(key + " must be a number")
		}

		return value, nil

	case Boolean:
		if contains([]string{"true", "on", "yes", "1"}, raw) {
			return true, nil
		}

		if contains([]string{"false", "off", "no", "0"}, raw) {
			return false, nil
		}

		return nil, usage(key + " must be true or false")
	}

	if len(setting.Choices) > 0 && !contains(setting.Choices, raw) {
		return nil, usage(fmt.Sprintf("%s must be one of: %s", key, strings.Join(setting.Choices, ", ")))
	}

	return raw, nil
}

// --- Project file -----------------------------------------------------------

// ProjectFile is .cmpsrrc.json: flags for every run in a project, and named bundles of them.
type ProjectFile struct {
	Path string
	// Flags applied to every `cmpsr compress` in this project.
	Defaults *OM
	// Named bundles of flags, used with --preset <name>.
	Presets *OM
}

var projectFiles = []string{".cmpsrrc.json", ".cmpsrrc", "cmpsr.json"}

// findProjectFile walks up from a directory. nil when there is none.
func findProjectFile(from string) (*ProjectFile, error) {
	directory, err := filepath.Abs(from)

	if err != nil {
		return nil, nil
	}

	for {
		for _, name := range projectFiles {
			path := filepath.Join(directory, name)
			data, err := os.ReadFile(path)

			if err != nil {
				continue
			}

			value, err := decodeOrdered(data)

			if err != nil {
				return nil, usage(fmt.Sprintf("%s is not valid JSON: %s", path, err))
			}

			if object, ok := value.(*OM); ok {
				return &ProjectFile{Path: path, Defaults: object.Obj("defaults"), Presets: object.Obj("presets")}, nil
			}
		}

		parent := filepath.Dir(directory)

		if parent == directory {
			return nil, nil
		}

		directory = parent
	}
}

var upperCase = regexp.MustCompile(`[A-Z]`)

// bundleToArgv turns {"format": "webp", "in-place": true} into --format=webp --in-place.
func bundleToArgv(bundle *OM, where string) ([]string, error) {
	argv := []string{}

	for _, key := range bundle.Keys() {
		value, _ := bundle.Get(key)
		name := upperCase.ReplaceAllStringFunc(strings.TrimPrefix(key, "--"), func(letter string) string {
			return "-" + strings.ToLower(letter)
		})

		switch v := value.(type) {
		case bool:
			if v {
				argv = append(argv, "--"+name)
			} else {
				argv = append(argv, "--no-"+name)
			}
		case []any:
			for _, item := range v {
				argv = append(argv, fmt.Sprintf("--%s=%s", name, show(item)))
			}
		case []string:
			for _, item := range v {
				argv = append(argv, fmt.Sprintf("--%s=%s", name, item))
			}
		case string, float64:
			argv = append(argv, fmt.Sprintf("--%s=%s", name, show(v)))
		default:
			return nil, usage(fmt.Sprintf("%s: %q must be a string, a number, true/false or a list", where, key))
		}
	}

	return argv, nil
}
