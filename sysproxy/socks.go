package sysproxy

import (
	"net"
	"net/url"
	"time"

	xproxy "golang.org/x/net/proxy"
)

type dialResult struct {
	conn net.Conn
	err  error
}

func dialSOCKS5(u *url.URL, timeout time.Duration) (xproxy.Dialer, error) {
	var auth *xproxy.Auth
	if u.User != nil {
		pw, _ := u.User.Password()
		auth = &xproxy.Auth{User: u.User.Username(), Password: pw}
	}
	return xproxy.SOCKS5("tcp", u.Host, auth, xproxy.Direct)
}

// dialWithTimeout is used for SOCKS dialling from Probe.
func dialWithTimeout(d xproxy.Dialer, target string, timeout time.Duration) (net.Conn, error) {
	ch := make(chan dialResult, 1)
	go func() {
		c, err := d.Dial("tcp", target)
		ch <- dialResult{c, err}
	}()
	select {
	case r := <-ch:
		return r.conn, r.err
	case <-time.After(timeout):
		return nil, errTimeout
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "proxy dial timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

var errTimeout error = timeoutError{}
