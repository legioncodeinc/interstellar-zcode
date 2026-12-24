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
