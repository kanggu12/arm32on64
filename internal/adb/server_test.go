package adb

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
)

// silence is the error of a connection nobody answered.
type silence struct{}

func (silence) Error() string   { return "i/o timeout" }
func (silence) Timeout() bool   { return true }
func (silence) Temporary() bool { return true }

// TestNamedServer reads the variables as adb does: ADB_SERVER_SOCKET before the address and port, and a server adb would
// start itself, or reach by another socket than TCP, is none to try.
func TestNamedServer(t *testing.T) {
	for _, c := range []struct {
		env        map[string]string
		addr, from string
	}{
		{nil, "", ""},
		// The port alone names the server on this computer.
		{map[string]string{"ANDROID_ADB_SERVER_PORT": "5137"}, "", ""},
		{map[string]string{"ADB_SERVER_SOCKET": "tcp:host.docker.internal:5037"}, "host.docker.internal:5037", "ADB_SERVER_SOCKET"},
		// adb starts no server on 127.0.0.1 either: it is only localhost that it starts one for.
		{map[string]string{"ADB_SERVER_SOCKET": "tcp:127.0.0.1:5037"}, "127.0.0.1:5037", "ADB_SERVER_SOCKET"},
		{map[string]string{"ADB_SERVER_SOCKET": "tcp:[fd00::1]:5037"}, "[fd00::1]:5037", "ADB_SERVER_SOCKET"},
		{map[string]string{"ADB_SERVER_SOCKET": "tcp:localhost:5038"}, "", "ADB_SERVER_SOCKET"},
		{map[string]string{"ADB_SERVER_SOCKET": "tcp:5038"}, "", "ADB_SERVER_SOCKET"},
		{map[string]string{"ADB_SERVER_SOCKET": "localabstract:adb"}, "", "ADB_SERVER_SOCKET"},
		// The socket goes before the address, as adb takes it.
		{map[string]string{"ADB_SERVER_SOCKET": "tcp:adb:5037", "ANDROID_ADB_SERVER_ADDRESS": "phone-lab"}, "adb:5037", "ADB_SERVER_SOCKET"},
		{map[string]string{"ANDROID_ADB_SERVER_ADDRESS": "192.0.2.7"}, "192.0.2.7:5037", "ANDROID_ADB_SERVER_ADDRESS"},
		{map[string]string{"ANDROID_ADB_SERVER_ADDRESS": "192.0.2.7", "ANDROID_ADB_SERVER_PORT": "5137"}, "192.0.2.7:5137", "ANDROID_ADB_SERVER_ADDRESS"},
		{map[string]string{"ANDROID_ADB_SERVER_ADDRESS": "fd00::1"}, "[fd00::1]:5037", "ANDROID_ADB_SERVER_ADDRESS"},
		{map[string]string{"ANDROID_ADB_SERVER_ADDRESS": "localhost"}, "", "ANDROID_ADB_SERVER_ADDRESS"},
	} {
		addr, from := named(func(k string) string { return c.env[k] })
		if addr != c.addr || from != c.from {
			t.Errorf("%v: %q from %q, want %q from %q", c.env, addr, from, c.addr, c.from)
		}
	}
}

// TestNamedServerTried tries a server named elsewhere, without starting one, and says in a line why it could not be
// reached.
func TestNamedServerTried(t *testing.T) {
	// adb is a file that is not there: it must not be needed.
	c := &Client{Path: "no-adb-here"}
	env := map[string]string{"ADB_SERVER_SOCKET": "tcp:host.docker.internal:5037"}
	for _, k := range []struct {
		name string
		err  error
		want string
	}{
		{"it answers", nil, ""},
		{"its name has no address", &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "host.docker.internal", IsNotFound: true}},
			"ADB_SERVER_SOCKET names adb's server at host.docker.internal:5037, which has a name that no address was found for"},
		{"nothing listens", &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)},
			"ADB_SERVER_SOCKET names adb's server at host.docker.internal:5037, which refuses the connection"},
		// As Windows says it: WSAECONNREFUSED, from connectex.
		{"nothing listens, on Windows", &net.OpError{Op: "dial", Err: os.NewSyscallError("connectex", syscall.Errno(10061))},
			"ADB_SERVER_SOCKET names adb's server at host.docker.internal:5037, which refuses the connection"},
		{"it is silent", &net.OpError{Op: "dial", Err: silence{}},
			"ADB_SERVER_SOCKET names adb's server at host.docker.internal:5037, which does not answer within 5 seconds"},
		{"something else", &net.OpError{Op: "dial", Err: errors.New("network is unreachable")},
			"ADB_SERVER_SOCKET names adb's server at host.docker.internal:5037, which cannot be reached: network is unreachable"},
	} {
		t.Run(k.name, func(t *testing.T) {
			var tried []string
			err := c.ensure(context.Background(), func(v string) string { return env[v] }, func(_ context.Context, addr string) error {
				tried = append(tried, addr)
				return k.err
			})
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != k.want || strings.Join(tried, " ") != "host.docker.internal:5037" {
				t.Errorf("tried %v: %q, want %q", tried, got, k.want)
			}
		})
	}
}

// TestNamedServerLeftToADB leaves a server that adb starts itself, or reaches by another socket, to adb: nothing is tried.
func TestNamedServerLeftToADB(t *testing.T) {
	for _, spec := range []string{"tcp:localhost:5038", "localabstract:adb"} {
		err := (&Client{Path: "no-adb-here"}).ensure(context.Background(), func(v string) string {
			return map[string]string{"ADB_SERVER_SOCKET": spec}[v]
		}, func(context.Context, string) error {
			t.Errorf("%s: tried", spec)
			return nil
		})
		if err != nil {
			t.Errorf("%s: %v", spec, err)
		}
	}
}

// TestNamedServerStopped says that the person stopped it, not what the cut connection gave.
func TestNamedServerStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := (&Client{Path: "no-adb-here"}).ensure(ctx, func(v string) string {
		return map[string]string{"ANDROID_ADB_SERVER_ADDRESS": "192.0.2.7"}[v]
	}, func(ctx context.Context, _ string) error { return ctx.Err() })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
}
