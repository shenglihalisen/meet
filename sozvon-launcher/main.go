// sozvon-launcher: a tiny console meeting-link generator for SOZVON.
//
// Double-click the .bat (or run this exe): it reads the local frpc.toml and
// data/config.json, checks the server, asks the server for a fresh personal
// invitation link in an operator-room child room, prints the link and opens
// it in the default browser.
package main

import (
	"bufio"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/leyvanah/sozvon/frpembed"
	"github.com/leyvanah/sozvon/sysproxy"
)

type launcherConfig struct {
	AdminUser     string `json:"adminUser"`
	AdminPassword string `json:"adminPassword"`
	OperatorUser  string `json:"operatorUser"`
	OperatorPass  string `json:"operatorPassword"`
}

func main() {
	fmt.Println("=== SOZVON 会议链接生成器 ===")

	origin := os.Getenv("SOZVON_LAUNCHER_ORIGIN")
	if origin == "" && len(os.Args) > 1 {
		origin = normalizeOrigin(os.Args[1])
	}
	if origin == "" {
		origin = originFromFrpc()
	}
	if origin == "" {
		fmt.Println("没找到 frpc.toml，无法确定服务器地址。请把 frpc.toml 放在本目录。")
		pause()
		return
	}
	fmt.Printf("服务器: %s\n", origin)

	client := clientForOrigin(origin)

	// 1) liveness (retry while the frp tunnel is coming up: a socket error
	//    right after start is usually just not settled yet)
	if !retry(func() bool {
		body, ok := get(client, origin+"/healthz")
		if !ok {
			fmt.Println("  等待服务器就绪（socket 未就绪，重试中…）")
			return false
		}
		return strings.TrimSpace(body) == "ok"
	}, 10, time.Second) {
		fmt.Println("检查失败：服务器无响应。请确认 sozvon.exe 和 frp 隧道在运行。")
		pause()
		return
	}
	fmt.Println("检查通过：/healthz = ok")

	st, ok := status(client, origin+"/.status")
	if !ok {
		fmt.Println("这台服务器不是 operator-room 主持台，用不了邀请链接。")
		pause()
		return
	}
	hub, _ := st["name"].(string)
	if hub == "" {
		hub = "hub"
	}

	cfg := readLauncherConfig()
	if cfg.AdminUser == "" {
		cfg.AdminUser = "admin"
		cfg.AdminPassword = "sozvon2026"
	}

	link, err := createInviteLink(client, origin, hub, cfg)
	if err != nil {
		fmt.Printf("生成会议链接失败：%v\n", err)
		pause()
		return
	}

	// Wait until the signalling endpoint port is reachable before the browser
	// is sent there (this is the other common source of "socket error").
	if st2, ok := status(client, link); ok {
		_ = st2
	}
	if ep, ok := st["endpoint"].(string); ok && ep != "" {
		if eu, e := url.Parse(ep); e == nil && eu.Host != "" {
			retry(func() bool {
				c, e := net.DialTimeout("tcp", eu.Host, 3*time.Second)
				if e != nil {
					return false
				}
				c.Close()
				return true
			}, 10, time.Second)
		}
	}

	fmt.Println()
	fmt.Println("会议链接： " + link)
	fmt.Println("正在打开浏览器…")
	if os.Getenv("SOZVON_LAUNCHER_NO_OPEN") == "" {
		openBrowser(link)
	}
	fmt.Println("把这个链接发给参会者即可（对方打开后输入名字，等你批准）。")
	pause()
}

// originFromFrpc reads frpc.toml (next to the exe or cwd) through frpembed
// and builds https://<public address>:<tcp tunnel remote port>.
func originFromFrpc() string {
	exe, _ := os.Executable()
	dir := filepath.Dir(exe)
	try := func(paths []string) string {
		if len(paths) == 0 {
			return ""
		}
		l, err := frpembed.Load(paths, true)
		if err != nil {
			return ""
		}
		host := l.PublicAddress
		if host == "" {
			host = l.ServerAddr
		}
		if host == "" {
			return ""
		}
		port := l.TCPRemotePort
		if port == 0 {
			port = 28724
		}
		return "https://" + net.JoinHostPort(host, strconv.Itoa(port))
	}

	// 1) a single merged frpc.toml
	for _, p := range []string{filepath.Join(dir, "frpc.toml"), "frpc.toml"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			if o := try([]string{p}); o != "" {
				return o
			}
		}
	}
	// 2) the MEFrp panel exports as they are: mefrpc_config_<n>.toml (one per tunnel)
	for _, d := range []string{dir, "."} {
		if m, err := filepath.Glob(filepath.Join(d, "mefrpc_config_*.toml")); err == nil && len(m) > 0 {
			if o := try(m); o != "" {
				return o
			}
		}
	}
	return ""
}

func normalizeOrigin(s string) string {
	s = strings.TrimSpace(strings.Trim(s, `"'`))
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func readLauncherConfig() launcherConfig {
	var c launcherConfig
	exe, _ := os.Executable()
	for _, p := range []string{filepath.Join(filepath.Dir(exe), "sozvon-launcher.json"), "sozvon-launcher.json"} {
		b, err := os.ReadFile(p)
		if err == nil {
			_ = json.Unmarshal(b, &c)
			return c
		}
	}
	return c
}

func createInviteLink(client *http.Client, origin, hub string, cfg launcherConfig) (string, error) {
	rb := make([]byte, 3)
	_, _ = rand.Read(rb)
	slug := "m" + hex.EncodeToString(rb)

	expires := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	body := fmt.Sprintf(`{"permissions":["present"],"expires":%q}`, expires)
	u := origin + "/galene-api/v0/.groups/" + hub + "/" + slug + "/.tokens/"
	req, err := http.NewRequest("POST", u, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(cfg.AdminUser, cfg.AdminPassword)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return "", fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	token := resp.Header.Get("Location")
	if token == "" {
		return "", fmt.Errorf("服务器没有返回 token")
	}
	return origin + "/" + slug + "/?token=" + token, nil
}

// clientForOrigin builds the HTTP client for this run: automatically check
// the machine's system proxy (environment or Windows Internet Settings); use
// it if it can reach the server, else go direct.
func clientForOrigin(origin string) *http.Client {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	if u, err := url.Parse(origin); err == nil && u.Host != "" {
		if c, ok := sysproxy.Pick(u.Host); ok {
			if pu, e := url.Parse(c.URL); e == nil {
				tr.Proxy = http.ProxyURL(pu)
			}
			fmt.Printf("系统代理: %s (%s) -> 使用\n", sysproxy.SafeDisplay(c.URL), c.Source)
		} else {
			fmt.Println("系统代理: 无可用 -> 直连")
		}
	}
	return &http.Client{Timeout: 5 * time.Second, Transport: tr}
}

func get(c *http.Client, u string) (string, bool) {
	resp, err := c.Get(u)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return string(b), true
}

func status(c *http.Client, u string) (map[string]any, bool) {
	body, ok := get(c, u)
	if !ok {
		return nil, false
	}
	var m map[string]any
	if json.Unmarshal([]byte(body), &m) != nil {
		return nil, false
	}
	return m, true
}

func retry(f func() bool, n int, d time.Duration) bool {
	for i := 0; i < n; i++ {
		if f() {
			return true
		}
		time.Sleep(d)
	}
	return false
}

func openBrowser(link string) {
	if err := exec.Command("rundll32", "url.dll,FileProtocolHandler", link).Start(); err == nil {
		return
	}
	_ = exec.Command("cmd", "/c", "start", "", link).Start()
}

func pause() {
	fmt.Print("按回车关闭…")
	bufio.NewReader(os.Stdin).ReadString('\n')
}
