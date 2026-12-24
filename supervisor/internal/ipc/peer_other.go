//go:build !darwin

package ipc

import "net"

// Non-macOS transports are intentionally not activated by this release.
func sameUser(conn *net.UnixConn) bool { return false }

func peerAlive(*net.UnixConn) bool { return false }
