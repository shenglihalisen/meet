package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/leyvanah/sozvon/diskwriter"
	"github.com/leyvanah/sozvon/frpembed"
	"github.com/leyvanah/sozvon/group"
	"github.com/leyvanah/sozvon/ice"
	"github.com/leyvanah/sozvon/limit"
	"github.com/leyvanah/sozvon/rtpconn"
	"github.com/leyvanah/sozvon/token"
	"github.com/leyvanah/sozvon/webserver"
)

// version is the build version, stamped at link time by the release
// workflow:
//
//	go build -ldflags "-X main.version=v1.2.3"
//
// An unstamped build (a plain "go build", or "go install") reports the
// module's own version information instead, so a binary can always say
// where it came from.  Deliberately not exposed over HTTP: /healthz stays
// dependency-free and unauthenticated, and a public version banner only
// helps somebody matching a deployment against a known bug.  (Sozvon)
var version = ""

func buildVersion() string {
	if version != "" {
		return version
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok || bi.Main.Version == "" {
		return "unknown"
	}
	return bi.Main.Version
}

func main() {
	var cpuprofile, memprofile, mutexprofile, httpAddr string
	var udpRange, trustedProxies string
	var bindStreamAddress bool
	var icePublicAddress string
	var udpLoopbackOnly bool
	var showVersion bool
	var frpConfig string
	var noFrp bool
	var frpStrict bool

	flag.StringVar(&httpAddr, "http", ":8443", "web server `address`")
	flag.StringVar(&webserver.StaticRoot, "static", "./static/",
		"web server root `directory`")
	flag.BoolVar(&webserver.Insecure, "insecure", false,
		"act as an HTTP server rather than HTTPS")
	flag.StringVar(&webserver.LetsEncrypt, "letsencrypt", "",
		"obtain TLS certificates from Let's Encrypt for the given "+
			"comma-separated `hostnames` (needs ports 443 and 80 "+
			"reachable; mutually exclusive with -insecure)")
	flag.BoolVar(&webserver.Dev, "dev", false,
		"development mode: disable caching of static files")
	flag.StringVar(&group.DataDirectory, "data", "./data/",
		"data `directory`")
	flag.StringVar(&group.Directory, "groups", "./groups/",
		"group description `directory`")
	flag.StringVar(&diskwriter.Directory, "recordings", "./recordings/",
		"recordings `directory`")
	flag.StringVar(&cpuprofile, "cpuprofile", "",
		"store CPU profile in `file`")
	flag.StringVar(&memprofile, "memprofile", "",
		"store memory profile in `file`")
	flag.StringVar(&mutexprofile, "mutexprofile", "",
		"store mutex profile in `file`")
	flag.StringVar(&udpRange, "udp-range", "",
		"UDP `port` (multiplexing) or port1-port2 (range)")
	// [Tunnel patch] Options for running behind a UDP tunnel that forwards
	// a public port to 127.0.0.1.
	flag.StringVar(&icePublicAddress, "ice-public-address", "",
		"advertise this external `IP` in host ICE candidates (NAT 1:1)")
	flag.BoolVar(&udpLoopbackOnly, "udp-loopback-only", false,
		"bind the UDP multiplexer on loopback only (for UDP tunnels)")
	flag.BoolVar(&group.UseMDNS, "mdns", false, "gather mDNS addresses")
	flag.BoolVar(&bindStreamAddress, "sse-bind-address", false,
		"accept an event-stream POST only from the address that opened it "+
			"(turn on when clients are seen by their real addresses)")
	flag.StringVar(&trustedProxies, "trusted-proxy", "",
		"comma-separated `addresses` or CIDR prefixes of reverse "+
			"proxies whose X-Forwarded-For header is trusted")
	flag.BoolVar(&rtpconn.LogConnections, "log-connections", false,
		"log connection events (sessions, ICE states), anonymised: "+
			"no addresses, names or groups")
	flag.BoolVar(&showVersion, "version", false,
		"print the version and exit")
	flag.StringVar(&frpConfig, "frp-config", "",
		"comma-separated frpc configuration file(s); enables embedded frp tunnels")
	flag.BoolVar(&noFrp, "no-frp", false,
		"disable the embedded frp tunnels even if a frpc.toml is present")
	flag.BoolVar(&frpStrict, "frp-strict", true,
		"strict frpc configuration parsing")
	flag.Parse()

	// [Sozvon] Embedded frp client: a frpc.toml next to the executable, or
	// -frp-config, enables the tunnel mode.  Everything below only fills
	// values that the user did not set explicitly.
	var frpLoaded *frpembed.Loaded
	if !showVersion && !noFrp {
		paths := frpConfigPaths(frpConfig)
		if len(paths) > 0 {
			loaded, err := frpembed.Load(paths, frpStrict)
			if err != nil {
				log.Fatalf("frp config: %v", err)
			}
			frpLoaded = loaded
			explicit := map[string]bool{}
			flag.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
			if !explicit["http"] {
				httpAddr = "127.0.0.1:" + strconv.Itoa(loaded.HTTPPort)
			}
			if !explicit["udp-range"] {
				udpRange = strconv.Itoa(loaded.UDPPort)
			}
			if !explicit["ice-public-address"] && loaded.PublicAddress != "" {
				icePublicAddress = loaded.PublicAddress
			}
			if !explicit["udp-loopback-only"] {
				udpLoopbackOnly = true
			}
			// Run from any directory (double-click): defaults as if the cwd
			// were the executable's directory.
			if dir := executableDir(); dir != "" {
				if !explicit["static"] {
					webserver.StaticRoot = filepath.Join(dir, "static") + string(os.PathSeparator)
				}
				if !explicit["data"] {
					group.DataDirectory = filepath.Join(dir, "data")
				}
				if !explicit["groups"] {
					group.Directory = filepath.Join(dir, "groups")
				}
				if !explicit["recordings"] {
					diskwriter.Directory = filepath.Join(dir, "recordings")
				}
			}
		}
	}

	// [Tunnel patch] These must be set before SetUDPMux and before any
	// peer connection is created (i.e. before the web server starts).
	group.ICEPublicAddress = icePublicAddress
	group.UDPLoopbackOnly = udpLoopbackOnly

	webserver.SetBindStreamToAddress(bindStreamAddress)
	if err := webserver.SetTrustedProxies(trustedProxies); err != nil {
		log.Fatalf("trusted-proxy: %v", err)
	}

	if showVersion {
		fmt.Printf("sozvon %v (%v %v/%v)\n", buildVersion(),
			runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return
	}

	log.Printf("Sozvon %v starting", buildVersion())

	if udpRange != "" {
		if strings.ContainsRune(udpRange, '-') {
			var min, max uint16
			n, err := fmt.Sscanf(udpRange, "%v-%v", &min, &max)
			if err != nil || n != 2 {
				log.Fatalf("UDP range: %v", err)
			}
			if min <= 0 || max <= 0 || min > max {
				log.Fatalf("UDP range: bad range")
			}
			group.UDPMin = min
			group.UDPMax = max
		} else {
			port, err := strconv.Atoi(udpRange)
			if err != nil {
				log.Fatalf("UDP: %v", err)
			}
			group.LogOversized = rtpconn.LogConnections
			err = group.SetUDPMux(port)
			if err != nil {
				log.Fatalf("UDP: %v", err)
			}
		}
	}

	if cpuprofile != "" {
		f, err := os.Create(cpuprofile)
		if err != nil {
			log.Printf("Create(cpuprofile): %v", err)
			return
		}
		pprof.StartCPUProfile(f)
		defer func() {
			pprof.StopCPUProfile()
			f.Close()
		}()
	}

	if memprofile != "" {
		defer func() {
			f, err := os.Create(memprofile)
			if err != nil {
				log.Printf("Create(memprofile): %v", err)
				return
			}
			pprof.WriteHeapProfile(f)
			f.Close()
		}()
	}

	if mutexprofile != "" {
		runtime.SetMutexProfileFraction(1)
		defer func() {
			f, err := os.Create(mutexprofile)
			if err != nil {
				log.Printf("Create(mutexprofile): %v", err)
				return
			}
			pprof.Lookup("mutex").WriteTo(f, 0)
			f.Close()
		}()
	}

	n, err := limit.Nofile()
	if err != nil {
		log.Printf("Couldn't get file descriptor limit: %v", err)
	} else if n < 0xFFFF {
		log.Printf("File descriptor limit is %v, please increase it!", n)
	}

	// zip files drop empty directories; the state file and recordings need them.
	_ = os.MkdirAll(filepath.Join(group.DataDirectory, "var"), 0700)
	_ = os.MkdirAll(diskwriter.Directory, 0700)

	ice.ICEFilename = filepath.Join(group.DataDirectory, "ice-servers.json")
	token.SetStatefulFilename(
		filepath.Join(
			filepath.Join(group.DataDirectory, "var"),
			"tokens.jsonl",
		),
	)

	// make sure the list of public groups is updated early
	go group.Update()

	// causes the built-in server to start if required
	ice.Update()

	err = webserver.Serve(httpAddr, group.DataDirectory)
	if err != nil {
		log.Fatalf("Server: %v", err)
	}

	var frpSvc *frpembed.Service
	if frpLoaded != nil {
		var err error
		frpSvc, err = frpembed.Start(context.Background(), frpLoaded)
		if err != nil {
			log.Fatalf("frp: %v", err)
		}
		log.Printf("frp: %s", frpLoaded.StringSummary())
		go func() {
			if e := <-frpSvc.Err(); e != nil {
				log.Printf("frp stopped: %v", e)
			}
		}()
	}

	terminate := make(chan os.Signal, 1)
	signal.Notify(terminate, syscall.SIGINT, syscall.SIGTERM)

	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			go func() {
				group.Update()
				token.Expire()
			}()
		case <-terminate:
			if frpSvc != nil {
				frpSvc.Close()
			}
			webserver.Shutdown()
			return
		}
	}
}

func executableDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

func frpConfigPaths(explicit string) []string {
	if strings.TrimSpace(explicit) != "" {
		var out []string
		for _, p := range strings.Split(explicit, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	dir := executableDir()
	candidates := []string{}
	if dir != "" {
		candidates = append(candidates, filepath.Join(dir, "frpc.toml"))
	}
	candidates = append(candidates, "frpc.toml")
	for _, p := range candidates {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return []string{p}
		}
	}
	// MEFrp panel exports are named mefrpc_config_<n>.toml; accept them as
	// exported (one file per tunnel) without renaming or merging.
	for _, d := range []string{dir, ""} {
		p := "mefrpc_config_*.toml"
		if d != "" {
			p = filepath.Join(d, p)
		}
		if matches, err := filepath.Glob(p); err == nil && len(matches) > 0 {
			return matches
		}
	}
	return nil
}
