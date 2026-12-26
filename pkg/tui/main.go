// Package tui contains the ccdview terminal UI components.
package tui

import (
	"fmt"
	"os"

	"github.com/adivyoseph/ccd_htop/pkg/htop"
)

// Main is the entry point of the TUI application.
func Main() {
	if !htop.Init() {
		fmt.Fprintln(os.Stderr, "ccdview: htop init failed")
		os.Exit(1)
	}
	if err := newApp().Run(); err != nil {
		fmt.Fprintln(os.Stderr, "ccdview:", err)
		os.Exit(1)
	}
}
