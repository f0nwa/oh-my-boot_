package peercred

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os/user"
	"strconv"
)

// ResolveAllowedUIDs looks up system usernames and returns their numeric UIDs.
// It fails closed if any username cannot be resolved or the list is empty.
func ResolveAllowedUIDs(usernames ...string) ([]uint32, error) {
	if len(usernames) == 0 {
		return nil, errors.New("peercred: at least one allowed username is required")
	}
	seen := make(map[uint32]struct{}, len(usernames))
	uids := make([]uint32, 0, len(usernames))
	for _, name := range usernames {
		u, err := user.Lookup(name)
		if err != nil {
			return nil, fmt.Errorf("peercred: lookup user %q: %w", name, err)
		}
		parsed, err := strconv.ParseUint(u.Uid, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("peercred: parse uid %q for user %q: %w", u.Uid, name, err)
		}
		uid := uint32(parsed)
		if _, ok := seen[uid]; ok {
			continue
		}
		seen[uid] = struct{}{}
		uids = append(uids, uid)
	}
	return uids, nil
}

// RestrictListener wraps a Unix domain socket listener so that only connections
// from processes whose kernel-verified effective UID is in allowedUIDs are accepted.
// Connections from other UIDs or with unreadable peer credentials are closed immediately.
func RestrictListener(ln net.Listener, allowedUIDs ...uint32) net.Listener {
	return restrictListener(ln, peerUID, allowedUIDs...)
}

func restrictListener(ln net.Listener, lookup func(net.Conn) (uint32, error), allowedUIDs ...uint32) net.Listener {
	allowed := make(map[uint32]struct{}, len(allowedUIDs))
	for _, uid := range allowedUIDs {
		allowed[uid] = struct{}{}
	}
	return &restrictedListener{
		Listener: ln,
		allowed:  allowed,
		peerUID:  lookup,
	}
}

type restrictedListener struct {
	net.Listener
	allowed map[uint32]struct{}
	peerUID func(net.Conn) (uint32, error)
}

func (l *restrictedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		uid, err := l.peerUID(conn)
		if err != nil {
			log.Printf("peercred: rejected unix connection on %s: %v", l.Listener.Addr(), err)
			_ = conn.Close()
			continue
		}
		if _, ok := l.allowed[uid]; !ok {
			log.Printf("peercred: rejected unix connection on %s from unauthorized uid %d", l.Listener.Addr(), uid)
			_ = conn.Close()
			continue
		}
		return conn, nil
	}
}
