package cli

// Where the API key is kept: the system keychain when there is one (macOS
// Keychain, or the Secret Service on Linux through `secret-tool`), otherwise
// a file only the user can read.
//
// The key is never passed on a command line, where other processes could see
// it: both tools take it on standard input.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const keychainService = "cmpsr"

const (
	storageKeychain = "keychain"
	storageFile     = "file"
)

func runTool(command string, args []string, input string) (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, command, args...)

	var stdout bytes.Buffer

	cmd.Stdin = strings.NewReader(input)
	cmd.Stdout = &stdout

	return cmd.Run() == nil, stdout.String()
}

func keychainKind() string {
	if os.Getenv("CMPSR_NO_KEYCHAIN") != "" {
		return ""
	}

	if runtime.GOOS == "darwin" {
		if _, err := os.Stat("/usr/bin/security"); err == nil {
			return "macos"
		}

		return ""
	}

	if runtime.GOOS == "linux" && (os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" || os.Getenv("XDG_RUNTIME_DIR") != "") {
		if ok, _ := runTool("secret-tool", []string{"--version"}, ""); ok {
			return "secret-tool"
		}
	}

	return ""
}

// `security -i` reads commands from standard input; a quoted argument keeps
// its spaces. API keys are alphanumeric, but quotes and backslashes are
// escaped anyway.
func quoteForSecurity(value string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), `"`, `\"`) + `"`
}

// storeKey saves a key and reports where it went.
func storeKey(profile, key string) (string, error) {
	switch keychainKind() {
	case "macos":
		command := fmt.Sprintf("add-generic-password -U -s %s -a %s -l %s -w %s\n",
			quoteForSecurity(keychainService), quoteForSecurity(profile), quoteForSecurity(fmt.Sprintf("cmpsr (%s)", profile)), quoteForSecurity(key))

		if ok, _ := runTool("/usr/bin/security", []string{"-i"}, command); ok && readKey(profile, storageKeychain) == key {
			return storageKeychain, removeFromFile(profile)
		}

	case "secret-tool":
		ok, _ := runTool("secret-tool", []string{"store", fmt.Sprintf("--label=cmpsr (%s)", profile), "service", keychainService, "account", profile}, key)

		if ok && readKey(profile, storageKeychain) == key {
			return storageKeychain, removeFromFile(profile)
		}
	}

	file := map[string]string{}

	if _, err := readJSON(credentialsPath(), &file); err != nil {
		return "", err
	}

	file[profile] = key

	return storageFile, writeJSON(credentialsPath(), file, 0o600)
}

// readKey returns the saved key of a profile, or "".
func readKey(profile, storage string) string {
	if storage != storageFile {
		switch keychainKind() {
		case "macos":
			if ok, stdout := runTool("/usr/bin/security", []string{"find-generic-password", "-s", keychainService, "-a", profile, "-w"}, ""); ok && strings.TrimSpace(stdout) != "" {
				return strings.TrimSpace(stdout)
			}

		case "secret-tool":
			if ok, stdout := runTool("secret-tool", []string{"lookup", "service", keychainService, "account", profile}, ""); ok && strings.TrimSpace(stdout) != "" {
				return strings.TrimSpace(stdout)
			}
		}
	}

	if storage != storageKeychain {
		file := map[string]string{}

		if _, err := readJSON(credentialsPath(), &file); err == nil {
			return file[profile]
		}
	}

	return ""
}

func deleteKey(profile, storage string) error {
	if storage != storageFile {
		switch keychainKind() {
		case "macos":
			runTool("/usr/bin/security", []string{"delete-generic-password", "-s", keychainService, "-a", profile}, "")
		case "secret-tool":
			runTool("secret-tool", []string{"clear", "service", keychainService, "account", profile}, "")
		}
	}

	return removeFromFile(profile)
}

func removeFromFile(profile string) error {
	file := map[string]string{}

	found, err := readJSON(credentialsPath(), &file)

	if err != nil || !found {
		return nil
	}

	if _, ok := file[profile]; !ok {
		return nil
	}

	delete(file, profile)

	if len(file) == 0 {
		os.Remove(credentialsPath())

		return nil
	}

	return writeJSON(credentialsPath(), file, 0o600)
}

func storageLabel(storage string) string {
	if storage == storageFile {
		return credentialsPath()
	}

	if runtime.GOOS == "darwin" {
		return "the macOS Keychain"
	}

	return "the system keyring"
}
