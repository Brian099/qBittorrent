//go:build linux

package main

import (
	"context"
	"net"
	"syscall"
)

type peerUIDContextKey struct{}

func withPeerUID(ctx context.Context, conn net.Conn) context.Context {
	uid := ^uint32(0)
	uc, ok := conn.(*net.UnixConn)
	if ok {
		if raw, err := uc.SyscallConn(); err == nil {
			_ = raw.Control(func(fd uintptr) {
				cred, credErr := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
				if credErr == nil && cred != nil {
					uid = cred.Uid
				}
			})
		}
	}
	return context.WithValue(ctx, peerUIDContextKey{}, uid)
}

func peerUIDFromContext(ctx context.Context) (uint32, bool) {
	uid, ok := ctx.Value(peerUIDContextKey{}).(uint32)
	return uid, ok
}
