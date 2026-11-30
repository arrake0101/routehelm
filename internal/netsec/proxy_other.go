//go:build !windows

package netsec

import "net/url"

func resolveSystemProxy(_ *url.URL) (*url.URL, error) {
	return nil, nil
}
