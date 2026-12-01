//go:build linux

package peercred

import (
	"errors"
	"net"
	"syscall"
)

func peerUID(conn net.Conn) (uint32, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, errors.New("connection is not a Unix domain socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var (
		ucred  *syscall.Ucred
		ctlErr error
	)
	if err := raw.Control(func(fd uintptr) {
		ucred, ctlErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if ctlErr != nil {
		return 0, ctlErr
	}
	if ucred == nil {
		return 0, errors.New("empty peer credentials")
	}
	return ucred.Uid, nil
}
