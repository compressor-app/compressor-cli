//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableANSI switches the Windows console to understand colour and cursor
// codes. It reports false on consoles too old for that.
func enableANSI() bool {
	handle := windows.Handle(os.Stderr.Fd())

	var mode uint32

	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return false
	}

	if mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0 {
		return true
	}

	return windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
