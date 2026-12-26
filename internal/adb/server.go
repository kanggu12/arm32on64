package adb

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"time"
)

// reachWithin is how long a server named elsewhere has to take a connection. One on another computer of the network, or
// on the computer a container runs on, takes it in far less; adb itself would wait two minutes before it said so.
var reachWithin = 5 * time.Second

// EnsureServer makes sure adb's server is there before the first command that needs it. A server the environment names on
// another computer, or on the one a container runs on, is only tried, and never started: adb starts none there either.
// One on this computer is adb's to start, with help where adb would take minutes to do it (ensureLocal).
func (c *Client) EnsureServer(ctx context.Context) error {
	return c.ensure(ctx, os.Getenv, func(ctx context.Context, addr string) error {
		// A connection that is made says enough: what answers is for adb to talk to.
		conn, err := (&net.Dialer{Timeout: reachWithin}).DialContext(ctx, "tcp", addr)
		if err == nil {
			conn.Close()
		}
		return err
	})
}

// ensure is EnsureServer with the environment and the way to try an address given.
func (c *Client) ensure(ctx context.Context, getenv func(string) string, dial func(context.Context, string) error) error {
	addr, from := named(getenv)
	switch {
	case from == "":
		// None named: the server on this computer, at the port adb takes.
		return c.ensureLocal(ctx)
	case addr == "":
		// Named, but one adb starts itself or reaches another way than TCP: adb's to do.
		return nil
	}
	err := dial(ctx, addr)
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		// Stopped by the person: say that, not what the cut connection gave.
		return ctx.Err()
	}
	return fmt.Errorf("%s names adb's server at %s, which %s", from, addr, unreached(err))
}

// wsaeConnRefused is Windows' own number for a refused connection, WSAECONNREFUSED, which is what a connection there
// fails with: syscall.ECONNREFUSED is a number Go makes up on Windows, which no connection gives.
const wsaeConnRefused = syscall.Errno(10061)

// unreached says why a server could not be reached, in words for a person.
func unreached(err error) string {
	var name *net.DNSError
	var ne net.Error
	switch {
	case errors.As(err, &name):
		// The host's name has no address here: in a container on Linux, host.docker.internal without host-gateway.
		return "has a name that no address was found for"
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, wsaeConnRefused):
		// Nothing listens there for other computers, as a server started without -a does not.
		return "refuses the connection"
	case errors.As(err, &ne) && ne.Timeout():
		// Dropped on the way, as a firewall does.
		return fmt.Sprintf("does not answer within %d seconds", int(reachWithin/time.Second))
	}
	// The innermost cause, without the address the message has already.
	for next := errors.Unwrap(err); next != nil; next = errors.Unwrap(err) {
		err = next
	}
	return "cannot be reached: " + err.Error()
}

// named finds the server the environment names, as adb reads it: ADB_SERVER_SOCKET first, then
// ANDROID_ADB_SERVER_ADDRESS with the port of ANDROID_ADB_SERVER_PORT, 5037 without one. from is the variable that names
// it, "" for none. addr is the server's HOST:PORT when adb only reaches it and never starts it, and "" for a server adb
// starts itself (on localhost) or reaches by a socket of another kind.
func named(getenv func(string) string) (addr, from string) {
	if spec := getenv("ADB_SERVER_SOCKET"); spec != "" {
		return elsewhere(spec), "ADB_SERVER_SOCKET"
	}
	if host := getenv("ANDROID_ADB_SERVER_ADDRESS"); host != "" {
		port := getenv("ANDROID_ADB_SERVER_PORT")
		if port == "" {
			// adb's own default.
			port = "5037"
		}
		// The socket adb makes of the two.
		return elsewhere("tcp:" + host + ":" + port), "ANDROID_ADB_SERVER_ADDRESS"
	}
	return "", ""
}

// elsewhere is the HOST:PORT of a socket "tcp:HOST:PORT" whose host is not localhost, the one name that adb starts a
// server for when nothing answers; "" for any other socket.
func elsewhere(spec string) string {
	rest, ok := strings.CutPrefix(spec, "tcp:")
	if !ok {
		// localabstract:, localfilesystem:, vsock: and the like: adb's to reach.
		return ""
	}
	// The port is after the last colon: a host may be an IPv6 address, in brackets or not.
	at := strings.LastIndex(rest, ":")
	if at < 0 {
		// tcp:PORT, a server on this computer.
		return ""
	}
	host, port := strings.TrimSuffix(strings.TrimPrefix(rest[:at], "["), "]"), rest[at+1:]
	if host == "" || host == "localhost" || port == "" {
		return ""
	}
	return net.JoinHostPort(host, port)
}
