//go:build !unix

package idleconn

import "net"

// Quiet cannot look at a socket here. The driver still asks a connection that
// waited more than a second whether it works.
func Quiet(net.Conn) bool { return true }
