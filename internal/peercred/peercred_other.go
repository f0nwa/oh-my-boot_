//go:build !linux

package peercred

import (
	"errors"
	"net"
)

func peerUID(net.Conn) (uint32, error) {
	return 0, errors.New("SO_PEERCRED is only supported on Linux")
}
