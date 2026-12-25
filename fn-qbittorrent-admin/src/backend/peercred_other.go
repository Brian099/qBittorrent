//go:build !linux

package main

import (
	"context"
	"net"
)

func withPeerUID(ctx context.Context, _ net.Conn) context.Context {
	return ctx
}

func peerUIDFromContext(ctx context.Context) (uint32, bool) {
	return 0, false
}
