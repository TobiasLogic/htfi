//go:build !tunnels

package main

import (
	"context"
	"errors"
	"flag"
)

// hasTunnels is false in a build without the tunnels tag, which leaves out the tunnel client.
const hasTunnels = false

type tunnelFlags struct{}

func (*tunnelFlags) register(*flag.FlagSet) {}

func (a *app) tunnel(context.Context) error {
	return errors.New("HTFI Cloud doesn't have tunnels yet. Cloudflare's cloudflared can share a local port without an account: cloudflared tunnel --url http://localhost:3000")
}
