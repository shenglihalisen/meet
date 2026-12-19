//go:build !windows

package sysproxy

func windowsSystemProxies() []Candidate { return nil }
