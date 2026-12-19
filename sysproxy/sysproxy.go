// Package sysproxy finds the machine's system proxy and decides whether it is
// usable: "if there is one, use it; otherwise go direct".
package sysproxy

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"
)

// Candidate is one possible proxy setting found on this machine.
type Candidate struct {
	URL    string // fully-qualified, e.g. http://127.0.0.1:7890
	Source string // "env" or "system"
}

// FromEnvironment returns proxy URLs set in the process environment.
func FromEnvironment() []Candidate {
	var out []Candidate
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			if u := Normalize(v); u != "" {
				out = append(out, Candidate{URL: u, Source: "env:" + k})
			}
		}
	}
	return out
}

// Normalize turns a loose proxy setting ("127.0.0.1:7890") into a URL.
func Normalize(s string) string {
	s = strings.TrimSpace(strings.Trim(s, `"'`))
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	if u.Scheme == "" {
		u.Scheme = "http"
	}
	return u.String()
}

// All returns every candidate, environment first and then the Windows
// "Internet Settings" system proxy, de-duplicated by URL.
func All() []Candidate {
	seen := map[string]bool{}
	var out []Candidate
	for _, c := range FromEnvironment() {
		key := strings.ToLower(c.URL)
		if !seen[key] {
			seen[key] = true
			out = append(out, c)
		}
	}
	for _, c := range windowsSystemProxies() {
		key := strings.ToLower(c.URL)
		if c.URL != "" && !seen[key] {
			seen[key] = true
			out = append(out, c)
		}
	}
	return out
}

// Probe reports whether a proxy at raw can carry a TCP connection to
// targetHostPort.  It does not rely on DNS or HTTP response bodies: an HTTP
// proxy is checked with a CONNECT request, a SOCKS5 proxy by dialling through
// it.  Any error is a "not usable" result, so the caller can fall back to
// direct.
func Probe(raw, targetHostPort string, timeout time.Duration) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	deadline := time.Now().Add(timeout)

	hostPort := u.Host
	if _, _, err := net.SplitHostPort(hostPort); err != nil {
		port := "80"
		if u.Scheme == "https" {
			port = "443"
		}
		hostPort = net.JoinHostPort(hostPort, port)
	}

	switch strings.ToLower(u.Scheme) {
	case "socks5", "socks5h":
		d, err := dialSOCKS5(u, timeout)
		if err != nil {
			return false
		}
		c, err := dialWithTimeout(d, targetHostPort, timeout)
		if err != nil {
			return false
		}
		c.Close()
		return true
	default:
		conn, err := net.DialTimeout("tcp", hostPort, timeout)
		if err != nil {
			return false
		}
		defer conn.Close()
		_ = conn.SetDeadline(deadline)
		hd := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", targetHostPort, targetHostPort)
		if u.User != nil {
			pw, _ := u.User.Password()
			a := base64.StdEncoding.EncodeToString([]byte(u.User.Username() + ":" + pw))
			hd += "Proxy-Authorization: Basic " + a + "\r\n"
		}
		hd += "\r\n"
		if _, err := conn.Write([]byte(hd)); err != nil {
			return false
		}
		br := bufio.NewReader(conn)
		line, err := br.ReadString('\n')
		if err != nil {
			return false
		}
		// e.g. "HTTP/1.1 200 Connection established\r\n"
		if !strings.Contains(line, " 200") {
			return false
		}
		return true
	}
}

// Pick returns the first system proxy that can actually reach targetHostPort.
// ok=false means: no usable system proxy -> callers should go direct.
func Pick(targetHostPort string) (Candidate, bool) {
	for _, c := range All() {
		if Probe(c.URL, targetHostPort, 1500*time.Millisecond) {
			return c, true
		}
	}
	return Candidate{}, false
}

// SafeDisplay masks credentials in a proxy URL for log lines.
func SafeDisplay(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	if u.User != nil {
		u.User = nil
	}
	return u.String()
}
