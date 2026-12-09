//go:build windows

package cli

import "golang.org/x/sys/windows"

// consoleCodePage is the console's output code page, or 0 when there is no
// console to ask.
func consoleCodePage() uint32 {
	cp, err := windows.GetConsoleOutputCP()
	if err != nil {
		return 0
	}
	return cp
}
