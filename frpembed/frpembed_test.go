package frpembed

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTemp(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const tcpCfg = `
serverAddr = "16.176.193.163"
serverPort = 2333
user = "user-id"
[auth]
method = "token"
token = "token-value"
[[proxies]]
name = "tcp"
type = "tcp"
localIP = "127.0.0.1"
localPort = 8080
remotePort = 28724
`

const udpCfg = `
serverAddr = "16.176.193.163"
serverPort = 2333
user = "user-id"
[auth]
method = "token"
token = "token-value"
[[proxies]]
name = "udpchuanhsu"
type = "udp"
localIP = "127.0.0.1"
localPort = 37824
remotePort = 37824
`

func TestLoadMergesTwoFiles(t *testing.T) {
	l, err := Load([]string{
		writeTemp(t, "tcp.toml", tcpCfg),
		writeTemp(t, "udp.toml", udpCfg),
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if l.HTTPPort != 8080 || l.UDPPort != 37824 || l.PublicAddress != "16.176.193.163" {
		t.Fatalf("derived = http %d udp %d public %q", l.HTTPPort, l.UDPPort, l.PublicAddress)
	}
	if len(l.Proxies) != 2 {
		t.Fatalf("proxies = %d, want 2", len(l.Proxies))
	}
}

func TestLoadRejectsUDPPortMismatch(t *testing.T) {
	cfg := `
serverAddr = "16.176.193.163"
serverPort = 2333
user = "user-id"
[auth]
method = "token"
token = "token-value"
[[proxies]]
name = "udpchuanhsu"
type = "udp"
localPort = 37824
remotePort = 37825
`
	if _, err := Load([]string{writeTemp(t, "bad.toml", cfg)}, true); err == nil {
		t.Fatal("expected an error for localPort != remotePort")
	}
}

func TestLoadRejectsDifferentServers(t *testing.T) {
	other := `
serverAddr = "10.0.0.1"
serverPort = 2333
user = "user-id"
[auth]
method = "token"
token = "token-value"
[[proxies]]
name = "tcp2"
type = "tcp"
localPort = 8080
remotePort = 28724
`
	if _, err := Load([]string{writeTemp(t, "tcp.toml", tcpCfg), writeTemp(t, "other.toml", other)}, true); err == nil {
		t.Fatal("expected an error for different server settings")
	}
}
