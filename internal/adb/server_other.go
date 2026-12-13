//go:build !linux

package adb

import "context"

// EnsureServer has nothing to do here: adb starts its own server at once.
func (c *Client) EnsureServer(context.Context) error { return nil }
