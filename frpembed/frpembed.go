// Package frpembed runs a frp client (frpc) inside the sozvon process.
//
// It loads one or more frp TOML configuration files (the "配置文件启动"
// format exported by the MEFrp panel), derives the tunnel settings sozvon
// needs (UDP port, public address, HTTP listen address) and starts the frp
// client service from the same process.  No frpc executable is involved.
package frpembed

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/fatedier/frp/client"
	"github.com/fatedier/frp/pkg/config"
	"github.com/fatedier/frp/pkg/config/source"
	v1 "github.com/fatedier/frp/pkg/config/v1"
	"github.com/fatedier/frp/pkg/config/v1/validation"
	"github.com/fatedier/frp/pkg/policy/security"
	"github.com/fatedier/frp/pkg/util/log"

	"github.com/leyvanah/sozvon/sysproxy"
)

// Loaded is a merged view of one or more frp client configuration files.
type Loaded struct {
	Common   *v1.ClientCommonConfig
	Proxies  []v1.ProxyConfigurer
	Visitors []v1.VisitorConfigurer

	// Derived settings for sozvon.
	HTTPPort      int    // localPort of the first TCP proxy, 0 if none
	UDPPort       int    // localPort of the first UDP proxy, 0 if none
	TCPRemotePort int
	UDPRemotePort int
	PublicAddress string // serverAddr when it is an IP literal, else ""
	ServerAddr    string
	ServerPort    int
	ProxyURL      string // the proxy chosen by auto-detection, if any
}

// Load reads and merges the given frpc TOML configuration files.
//
// A single MEFrp panel export has one proxy per file (one for the TCP tunnel
// and one for the UDP tunnel), so the usual call is with two paths.  All
// files must share the same server and authentication settings.
func Load(paths []string, strict bool) (*Loaded, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("frp: no configuration file")
	}

	var common *v1.ClientCommonConfig
	var proxies []v1.ProxyConfigurer
	var visitors []v1.VisitorConfigurer
	explicitProxyURL := false

	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("frp: read %s: %w", path, err)
		}
		var cfg v1.ClientConfig
		if err := config.LoadConfigure(data, &cfg, strict, "toml"); err != nil {
			return nil, fmt.Errorf("frp: parse %s: %w", path, err)
		}
		if common == nil {
			common = &cfg.ClientCommonConfig
			explicitProxyURL = cfg.ClientCommonConfig.Transport.ProxyURL != ""
		} else {
			if cfg.ServerAddr != common.ServerAddr ||
				cfg.ServerPort != common.ServerPort ||
				cfg.User != common.User ||
				cfg.Auth.Method != common.Auth.Method ||
				cfg.Auth.Token != common.Auth.Token {
				return nil, fmt.Errorf("frp: %s has different server/auth settings from the first file", path)
			}
		}
		for i := range cfg.Proxies {
			proxies = append(proxies, cfg.Proxies[i].ProxyConfigurer)
		}
		for i := range cfg.Visitors {
			visitors = append(visitors, cfg.Visitors[i].VisitorConfigurer)
		}
	}

	// If the file names a proxy, that wins.  Otherwise automatically check
	// the machine's system proxy (environment + Windows Internet Settings):
	// probe each candidate against the frp server and use the first that
	// really works; if none works, go direct.  Complete() also fills
	// ProxyURL from the environment's http_proxy on its own (and NewService
	// calls Complete again), so blank the environment after the probe —
	// its blind env pick is not a check and can be a dead proxy.
	var autoProxy string
	if !explicitProxyURL {
		target := net.JoinHostPort(common.ServerAddr, strconv.Itoa(common.ServerPort))
		if c, ok := sysproxy.Pick(target); ok {
			autoProxy = c.URL
			fmt.Fprintf(os.Stderr, "frp: system proxy %s (%s) -> using it\n", sysproxy.SafeDisplay(c.URL), c.Source)
		} else {
			fmt.Fprintln(os.Stderr, "frp: no usable system proxy -> direct")
		}
		for _, k := range []string{"http_proxy", "https_proxy", "all_proxy", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
			_ = os.Setenv(k, "")
		}
		if autoProxy != "" {
			common.Transport.ProxyURL = autoProxy
		}
	}
	if err := common.Complete(); err != nil {
		return nil, fmt.Errorf("frp: complete config: %w", err)
	}
	if !explicitProxyURL && autoProxy == "" {
		common.Transport.ProxyURL = ""
	}
	// A tunnel should keep retrying when the server is not reachable yet
	// (the local service starts regardless), instead of exiting the process.
	f := false
	common.LoginFailExit = &f

	proxies, visitors = config.FilterClientConfigurers(common, proxies, visitors)
	proxies = config.CompleteProxyConfigurers(proxies)
	visitors = config.CompleteVisitorConfigurers(visitors)
	uf := security.NewUnsafeFeatures(nil)
	if warning, err := validation.ValidateAllClientConfig(common, proxies, visitors, uf); err != nil {
		return nil, fmt.Errorf("frp: invalid config: %w", err)
	} else if warning != nil {
		fmt.Fprintf(os.Stderr, "frp: warning: %v\n", warning)
	}

	l := &Loaded{
		Common:       common,
		Proxies:      proxies,
		Visitors:     visitors,
		ServerAddr:   common.ServerAddr,
		ServerPort:   common.ServerPort,
		PublicAddress: "",
		ProxyURL:     autoProxy,
	}
	return finishDerived(l)
}

func finishDerived(l *Loaded) (*Loaded, error) {
	for _, p := range l.Proxies {
		base := p.GetBaseConfig()
		switch c := p.(type) {
		case *v1.TCPProxyConfig:
			if l.HTTPPort == 0 {
				l.HTTPPort = base.LocalPort
				l.TCPRemotePort = c.RemotePort
			}
		case *v1.UDPProxyConfig:
			if l.UDPPort == 0 {
				if base.LocalPort != c.RemotePort {
					return nil, fmt.Errorf("frp: UDP proxy %q localPort %d != remotePort %d (the NAT1To1 address rewrite cannot change the port)", base.Name, base.LocalPort, c.RemotePort)
				}
				l.UDPPort = base.LocalPort
				l.UDPRemotePort = c.RemotePort
			}
		}
	}

	if ip := net.ParseIP(l.ServerAddr); ip != nil {
		l.PublicAddress = l.ServerAddr
	}
	if l.UDPPort == 0 {
		return nil, fmt.Errorf("frp: no UDP proxy in config")
	}
	if l.HTTPPort == 0 {
		return nil, fmt.Errorf("frp: no TCP proxy in config")
	}
	return l, nil
}

// Service is a running frp client service.
type Service struct {
	svc    *client.Service
	cancel context.CancelFunc
	errCh  chan error
}

// Start runs the frp client service in a goroutine.  The context controls
// its lifetime; Close also stops it gracefully.
func Start(ctx context.Context, l *Loaded) (*Service, error) {
	cs := source.NewConfigSource()
	if err := cs.ReplaceAll(l.Proxies, l.Visitors); err != nil {
		return nil, fmt.Errorf("frp: config source: %w", err)
	}
	agg := source.NewAggregator(cs)
	uf := security.NewUnsafeFeatures(nil)

	log.InitLogger("console", "info", 3, true)
	svc, err := client.NewService(client.ServiceOptions{
		Common:                 l.Common,
		ConfigSourceAggregator: agg,
		UnsafeFeatures:         uf,
	})
	if err != nil {
		return nil, fmt.Errorf("frp: new service: %w", err)
	}

	cctx, cancel := context.WithCancel(ctx)
	s := &Service{svc: svc, cancel: cancel, errCh: make(chan error, 1)}
	go func() {
		s.errCh <- svc.Run(cctx)
	}()
	return s, nil
}

// Err returns the channel on which the service reports its final error.
func (s *Service) Err() <-chan error { return s.errCh }

// Close stops the service gracefully.
func (s *Service) Close() {
	s.cancel()
	s.svc.GracefulClose(500 * time.Millisecond)
}

// StringSummary returns a token-free summary of the tunnel routing, for logs.
func (l *Loaded) StringSummary() string {
	return fmt.Sprintf("server=%s:%s tcp=127.0.0.1:%s->%s udp=%s->%s public=%s",
		l.ServerAddr, strconv.Itoa(l.ServerPort),
		strconv.Itoa(l.HTTPPort), strconv.Itoa(l.TCPRemotePort),
		strconv.Itoa(l.UDPPort), strconv.Itoa(l.UDPRemotePort),
		orDash(l.PublicAddress))
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
