//go:build !darwin

package daemon

import "net"

// Tailgate ships for macOS only. Non-darwin builds exist for tooling and tests;
// there is no AF_UNIX credential check to apply here.
func peerAllowed(net.Conn) bool { return true }
