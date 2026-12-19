package sysproxy

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"
)

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"127.0.0.1:7890":        "http://127.0.0.1:7890",
		"http://127.0.0.1:7890": "http://127.0.0.1:7890",
		"  socks5://h:1080 ":   "socks5://h:1080",
		"":                      "",
	} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q)=%q want %q", in, got, want)
		}
	}
}

// 一个只会说 CONNECT 200 的假 HTTP 代理，验证 Probe 的成功路径。
func TestProbeHTTPConnect(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		bufio.NewReader(c).ReadString('\n')
		c.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	}()
	u := "http://" + l.Addr().String()
	if !Probe(u, "example.com:443", time.Second) {
		t.Errorf("Probe(%q) = false, want true", u)
	}
	if Probe("http://127.0.0.1:1", "example.com:443", 200*time.Millisecond) {
		t.Error("Probe on closed port = true")
	}
	if !strings.HasPrefix(u, "http://") {
		t.Fatal("unreachable")
	}
}
