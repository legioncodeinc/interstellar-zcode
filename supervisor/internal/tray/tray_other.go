//go:build !darwin

package tray

import "errors"

// Run reports that native tray presentation is only available on macOS.
// Headless snapshot cloning and Present remain available on every platform.
func Run(<-chan Snapshot, Actions) error {
	return errors.New("tray: native presentation requires macOS")
}
