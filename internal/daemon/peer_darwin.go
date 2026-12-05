//go:build darwin

package daemon

import (
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// peerAllowed reports whether the connecting process runs as the same user.
func peerAllowed(c net.Conn) bool {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return false
	}
	var cred *unix.Xucred
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return false
	}
	return sockErr == nil && cred != nil && cred.Uid == uint32(os.Getuid())
}
