package cli

// cmpsr watch: compresses files as they appear in a folder.
//
// The folders are looked at twice a second instead of asking the operating
// system for events. That is the same on every system, also on network drives
// and in containers, and needs nothing outside the standard library.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var temporaryFile = regexp.MustCompile(`(?i)\.(part|tmp|crdownload|download|orig)$`)

const watchInterval = 500 * time.Millisecond

type fileState struct {
	size    int64
	modTime int64
}

func runWatch(positionals []string, flags Flags, ctx *Ctx) (int, error) {
	roots := positionals

	if len(roots) == 0 {
		roots = []string{"."}
	}

	for _, root := range roots {
		stats, err := os.Stat(root)

		if err != nil {
			return 0, usage(root + ": no such directory")
		}

		if !stats.IsDir() {
			return 0, usage(root+" is not a directory", "cmpsr watch takes folders. For single files use cmpsr compress.")
		}
	}

	if flags.True("stdout") || flags.True("dry-run") {
		return 0, usage("--stdout and --dry-run do not work with watch")
	}

	walk, err := readWalkOptions(flags, ctx)

	if err != nil {
		return 0, err
	}

	concurrency, err := readConcurrency(flags, ctx)

	if err != nil {
		return 0, err
	}

	client, err := ctx.DefaultClient()

	if err != nil {
		return 0, err
	}

	// More than one input, as far as the output options are concerned.
	runner, err := newRunner(flags, ctx, 2, client)

	if err != nil {
		return 0, err
	}

	outputRoot := ""

	if runner.Plan.Directory != "" {
		outputRoot, _ = filepath.Abs(runner.Plan.Directory)
	}

	var included, excluded func(string) bool

	if len(walk.Include) > 0 {
		included = matcher(walk.Include)
	}

	if len(walk.Exclude) > 0 {
		excluded = matcher(walk.Exclude)
	}

	eligible := func(path, relativePath string) bool {
		name := filepath.Base(path)
		parts := strings.Split(relativePath, "/")

		for _, part := range parts {
			if (!walk.Hidden && strings.HasPrefix(part, ".")) || part == "node_modules" {
				return false
			}
		}

		if temporaryFile.MatchString(name) {
			return false
		}

		if absolute, err := filepath.Abs(path); err == nil && outputRoot != "" && (absolute == outputRoot || strings.HasPrefix(absolute, outputRoot+string(filepath.Separator))) {
			return false
		}

		kind := kindOf(name)

		if (!walk.All && kind == "") || (len(walk.Kinds) > 0 && !contains(walk.Kinds, kind)) {
			return false
		}

		if walk.Suffix != "" && strings.HasSuffix(strings.TrimSuffix(name, extname(name)), walk.Suffix) {
			return false
		}

		if included != nil && !included(relativePath) {
			return false
		}

		return excluded == nil || !excluded(relativePath)
	}

	// scan lists the files below the roots that could be inputs.
	scan := func() map[string]fileState {
		found := map[string]fileState{}

		var visit func(directory, root string)

		visit = func(directory, root string) {
			entries, err := os.ReadDir(directory)

			if err != nil {
				return
			}

			for _, entry := range entries {
				path := filepath.Join(directory, entry.Name())

				if entry.IsDir() {
					if walk.Recursive && !skippedDirectories[entry.Name()] && (walk.Hidden || !strings.HasPrefix(entry.Name(), ".")) {
						visit(path, root)
					}

					continue
				}

				if !entry.Type().IsRegular() {
					continue
				}

				relativePath := entry.Name()

				if rel, err := filepath.Rel(root, path); err == nil {
					relativePath = filepath.ToSlash(rel)
				}

				if !eligible(path, relativePath) {
					continue
				}

				if info, err := entry.Info(); err == nil {
					found[root+"\x00"+path] = fileState{size: info.Size(), modTime: info.ModTime().UnixNano()}
				}
			}
		}

		for _, root := range roots {
			visit(root, root)
		}

		return found
	}

	var mu sync.Mutex
	var running sync.WaitGroup

	// What is already there when the watch starts is not new.
	known := scan()
	// Files that changed and are waiting to stop growing.
	pending := map[string]fileState{}
	// Files this process wrote, so a result is never taken for a new input.
	written := map[string]int64{}
	slots := make(chan struct{}, concurrency)
	processed := 0

	process := func(root, path string, size int64) {
		defer running.Done()

		select {
		case slots <- struct{}{}:
		case <-ctx.Context.Done():
			return
		}

		defer func() { <-slots }()

		relativePath := filepath.Base(path)

		if rel, err := filepath.Rel(root, path); err == nil {
			relativePath = filepath.ToSlash(rel)
		}

		input := &Input{Type: "file", Source: path, Label: path, Name: filepath.Base(path), Relative: relativePath, Size: size}
		result := runner.Run(input, min(44, utf8.RuneCountInString(input.Label)))

		mu.Lock()
		defer mu.Unlock()

		processed++

		if result.Path != "" {
			if info, err := os.Stat(result.Path); err == nil {
				if absolute, err := filepath.Abs(result.Path); err == nil {
					written[absolute] = info.ModTime().UnixNano()
				}
			}
		}

		// The source as it is now (replaced, when it was compressed in place) is known.
		if info, err := os.Stat(path); err == nil {
			known[root+"\x00"+path] = fileState{size: info.Size(), modTime: info.ModTime().UnixNano()}
		}
	}

	shown := make([]string, len(roots))

	for i, root := range roots {
		shown[i] = bold(root)
	}

	deeper := ""

	if walk.Recursive {
		deeper = " and subfolders"
	}

	note(fmt.Sprintf("%s Watching %s%s for new files. %s", symInfo(), strings.Join(shown, ", "), deeper, dim("Ctrl+C to stop.")))

	ticker := time.NewTicker(watchInterval)
	defer ticker.Stop()

watching:
	for {
		select {
		case <-ctx.Context.Done():
			break watching
		case <-ticker.C:
		}

		current := scan()

		mu.Lock()

		for key, state := range current {
			if before, ok := known[key]; ok && before == state {
				continue
			}

			root, path, _ := strings.Cut(key, "\x00")
			absolute, _ := filepath.Abs(path)

			// Our own result, unchanged since we wrote it.
			if stamp, ok := written[absolute]; ok && stamp == state.modTime {
				known[key] = state
				continue
			}

			// Wait until the file has stopped growing: the same size twice in a row.
			if waiting, ok := pending[key]; !ok || waiting != state || state.size == 0 {
				pending[key] = state
				continue
			}

			delete(pending, key)
			known[key] = state
			running.Add(1)

			go process(root, path, state.size)
		}

		// Forget files that went away, so they count as new when they come back.
		for key := range known {
			if _, ok := current[key]; !ok {
				delete(known, key)
				delete(pending, key)
			}
		}

		mu.Unlock()
	}

	running.Wait()
	live.stop()

	mu.Lock()
	count := processed
	mu.Unlock()

	note(fmt.Sprintf("\n%s Stopped. %d %s processed.", symOK(), count, plural(count, "file", "files")))

	return 0, nil
}
