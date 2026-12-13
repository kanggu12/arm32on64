package adb

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// EnsureServer starts adb's server where adb would take minutes to do it. adb first tries
// to reach a running server, and starts one when the connection is refused. WSL with
// mirrored networking refuses nothing: a connection to a closed port waits until it times
// out, and the first adb command seems to hang for two minutes.
func (c *Client) EnsureServer(ctx context.Context) error {
	// A server elsewhere, or on a socket of another kind, is for adb to reach.
	if os.Getenv("ADB_SERVER_SOCKET") != "" || os.Getenv("ANDROID_ADB_SERVER_ADDRESS") != "" {
		return nil
	}
	port := os.Getenv("ANDROID_ADB_SERVER_PORT")
	if port == "" {
		port = "5037"
	}
	return c.ensureServer(ctx, port, func(wait time.Duration) error {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), wait)
		if err == nil {
			conn.Close()
		}
		return err
	})
}

// ensureServer is EnsureServer with the way to try the port given.
func (c *Client) ensureServer(ctx context.Context, port string, try func(time.Duration) error) error {
	// On one computer an answer takes far less than this, a yes as much as a no.
	const wait = time.Second
	silent := func(err error) bool {
		var ne net.Error
		return errors.As(err, &ne) && ne.Timeout()
	}
	// A server is there, or the refusal adb waits for comes: adb does the rest.
	if !silent(try(wait)) {
		return nil
	}
	// The server as adb runs it, without the first try: in a session of its own, so that
	// Ctrl-C here does not end it, and left running, as adb leaves the one it starts.
	cmd := exec.Command(c.Path, "-P", port, "nodaemon", "server")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting adb's server: %w", err)
	}
	// Its end, should it come while this program runs, is nobody's to wait for.
	go cmd.Wait()
	for range 10 {
		if try(wait) == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	// Still silent: the command that comes next says what is wrong, in adb's words.
	return nil
}
