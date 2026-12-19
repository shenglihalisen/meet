//go:build windows

package sysproxy

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// windowsSystemProxies reads the per-user Windows "Internet Settings" proxy
// (the same setting the Settings app and WinINet clients use).
func windowsSystemProxies() []Candidate {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()

	enabled, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return nil
	}
	server, _, err := k.GetStringValue("ProxyServer")
	if err != nil || strings.TrimSpace(server) == "" {
		return nil
	}
	var out []Candidate
	for _, part := range strings.Split(server, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if i := strings.IndexByte(part, '='); i >= 0 {
			// "http=host:port;https=host:port"
			name := strings.ToLower(strings.TrimSpace(part[:i]))
			if name != "http" && name != "https" {
				continue
			}
			part = part[i+1:]
		}
		if u := Normalize(part); u != "" {
			out = append(out, Candidate{URL: u, Source: "system"})
		}
	}
	return out
}
