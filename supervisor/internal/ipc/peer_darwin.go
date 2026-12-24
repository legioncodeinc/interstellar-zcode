//go:build darwin

package ipc

/*
#include <sys/types.h>
#include <unistd.h>
*/
import "C"

import (
	"net"
	"os"
	"syscall"
)

func sameUser(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	valid := false
	controlErr := raw.Control(func(fd uintptr) {
		var uid C.uid_t
		var gid C.gid_t
		valid = C.getpeereid(C.int(fd), &uid, &gid) == 0 && int(uid) == os.Geteuid()
	})
	return controlErr == nil && valid
}

func peerAlive(c *net.UnixConn) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	alive := false
	err = raw.Control(func(fd uintptr) {
		var b [1]byte
		n, _, e := syscall.Recvfrom(int(fd), b[:], syscall.MSG_DONTWAIT|syscall.MSG_PEEK)
		alive = n > 0 || e == syscall.EAGAIN
	})
	return err == nil && alive
}
