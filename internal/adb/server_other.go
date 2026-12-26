//go:build !linux

package adb

import "context"

// ensureLocal has nothing to do here: adb starts its own server at once.
func (c *Client) ensureLocal(context.Context) error { return nil }
