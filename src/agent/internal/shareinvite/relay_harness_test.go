//go:build synccat_integration

package shareinvite

import (
	"bufio"
	"crypto/tls"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

// privateRelay starts a disposable official strelaysrv. Never join a public
// pool, request a NAT mapping, or expose a status or non-loopback listener.
func privateRelay(t *testing.T) string {
	t.Helper()
	binary := os.Getenv("SYNCCAT_TEST_RELAY")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_RELAY to a verified strelaysrv executable")
	}
	path, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal("invalid relay executable path")
	}
	// strelaysrv advertises the configured port, so it cannot use port 0.
	reserved, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	if err := reserved.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), path, "-listen="+address, "-protocol=tcp4",
		"-pools=", "-status-srv=", "-nat=false", "-keys=.")
	cmd.Dir = t.TempDir()
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal("could not start private strelaysrv")
	}
	drained := make(chan struct{})
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-drained
		_ = cmd.Wait()
	})

	// Consume both output streams without forwarding child logs to test output.
	// Only the loopback URI and public device ID are needed by the engines.
	announced := make(chan string, 1)
	go func() {
		defer close(drained)
		defer close(announced)
		lines := bufio.NewScanner(output)
		for lines.Scan() {
			_, raw, found := strings.Cut(lines.Text(), "URI: ")
			if !found {
				continue
			}
			u, err := url.Parse(strings.TrimSpace(raw))
			if err == nil && u.Scheme == "relay" && u.Host == address && u.User == nil {
				select {
				case announced <- u.Query().Get("id"):
				default:
				}
			}
		}
	}()
	var id string
	select {
	case id = <-announced:
		if id == "" {
			t.Fatal("private relay exited before announcing its identity")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("private relay startup timed out")
	}

	// The announcement precedes Listen. Check the actual listener's certificate
	// before handing out its address, including after a port allocation race.
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp4", address, &tls.Config{
			NextProtos: []string{"bep-relay"}, InsecureSkipVerify: true, // self-signed, pinned below
		})
		if err == nil {
			state := conn.ConnectionState()
			_ = conn.Close()
			if state.NegotiatedProtocol != "bep-relay" || len(state.PeerCertificates) != 1 ||
				!syncthing.CertificateMatchesDevice(state.PeerCertificates[0].Raw, id) {
				t.Fatal("unexpected loopback relay identity")
			}
			return "relay://" + address + "/?id=" + id
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("private relay did not start listening")
	return ""
}
