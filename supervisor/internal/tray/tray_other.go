//go:build !darwin

package tray

import "errors"

// ShowDetails is unreachable when Run rejects an unsupported platform.
func ShowDetails(string, string) {}
func Quit()                      {}

// Run reports that native tray presentation is only available on macOS.
// Headless snapshot cloning and Present remain available on every platform.
func Run(<-chan Snapshot, Actions) error {
	return errors.New("tray: native presentation requires macOS")
}

func Choose(title, details, button string, choices []string) int { return -1 }
