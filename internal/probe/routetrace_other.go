//go:build !windows

package probe

import (
	"context"
	"errors"
	"net"
)

func runPlatformPhysicalTraceroute(
	_ context.Context,
	_ string,
	_ net.IP,
	_ int,
	_ func([]RouteHop),
) ([]RouteHop, string, error) {
	return nil, "", errors.New("not supported on this platform")
}
