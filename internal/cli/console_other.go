//go:build !windows

package cli

// consoleCodePage is 0: only the Windows console has code pages that
// change how wide a character is drawn.
func consoleCodePage() uint32 { return 0 }
