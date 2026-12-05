# 部署指南 / Deployment Guide

> 本项目是 `leyvanah/sozvon` 的 fork，服务端代码与上游同源。部署复用上游维护的一键安装脚本，避免维护两份安装逻辑。
> This project is a fork of `leyvanah/sozvon`. The server code is identical to upstream, so deployment reuses the upstream-maintained installer instead of maintaining a second copy.

---

## 中文

### 前置条件

- 一台干净的 Debian 12 / Ubuntu 24.04 服务器，**4 核以上**（50 人全员开摄像头约需 4 核）
- 一个指向该服务器的域名，**或**使用 `sslip.io` 自动域名（无需自有域名）
- 服务器开放 **80 / 443 / UDP 8443** 端口；内置 TURN 另需 UDP 49152–65535（可在安装时用 `--udp-port` 调整）

### 一键部署（推荐）

```sh
curl -fsSL https://raw.githubusercontent.com/shenglihalisen/meet/main/contrib/install.sh | sudo sh \
  --tls letsencrypt-sslip \
  --group meet \
  --e2ee yes \
  --require-e2ee no \
  --operator-room yes
```

若无自有域名，`letsencrypt-sslip` 会从服务器 IP 自动派生一个 `sslip.io` 域名并申请真实证书。若有自己的域名：

```sh
curl -fsSL https://raw.githubusercontent.com/shenglihalisen/meet/main/contrib/install.sh | sudo sh \
  --tls letsencrypt-domain \
  --domain meet.example.com \
  --group meet \
  --e2ee yes
```

安装完成后脚本会输出访问地址和生成的 operator 密码，**务必保存**。

### 关键参数

| 参数 | 值 | 说明 |
|------|-----|------|
| `--e2ee` | `yes` | 默认开启端到端加密（2 人会话有效） |
| `--require-e2ee` | `no` | 不强制；3 人及以上会话自动退化为明文并提示 |
| `--operator-room` | `yes` | 操作员房间：只有拿到邀请链接的人能入会 |
| `--tls` | `letsencrypt-sslip` | 无域名时自动证书；有域名用 `letsencrypt-domain` |
| `--apk` | `yes\|no` | 是否在登录页提供 Android 客户端下载（约 20 MB） |

### 防火墙

```sh
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
sudo ufw allow 8443/udp
```

若 TURN 使用 UDP 端口范围，按实际配置放行（默认脚本会自动处理）。

### 健康检查

```sh
curl -s https://<your-domain>/healthz
# 预期输出: ok
```

### 故障排查

- **证书申请失败**：确认 80/443 端口可从公网访问，域名 A 记录已生效
- **视频连不上**：检查 UDP 8443 是否放行；严格 NAT 环境下 TURN 会接管，确认 UDP 中继端口范围开放
- **E2EE 提示消失**：3 人及以上会话 E2EE 自动退化，这是协议限制（当前实现仅覆盖 2 人）

---

## English

### Prerequisites

- A clean Debian 12 / Ubuntu 24.04 server, **4+ CPU cores** (50 participants with cameras on needs ~4 cores)
- A domain pointing at the server, **or** use `sslip.io` auto-domain (no own domain needed)
- Open ports **80 / 443 / UDP 8443**; the built-in TURN server additionally needs UDP 49152–65535 (adjustable via `--udp-port`)

### One-command deployment (recommended)

```sh
curl -fsSL https://raw.githubusercontent.com/shenglihalisen/meet/main/contrib/install.sh | sudo sh \
  --tls letsencrypt-sslip \
  --group meet \
  --e2ee yes \
  --require-e2ee no \
  --operator-room yes
```

Without your own domain, `letsencrypt-sslip` derives one from the server IP and obtains a real certificate. With a domain:

```sh
curl -fsSL https://raw.githubusercontent.com/shenglihalisen/meet/main/contrib/install.sh | sudo sh \
  --tls letsencrypt-domain \
  --domain meet.example.com \
  --group meet \
  --e2ee yes
```

The script prints the access URL and the generated operator password at the end — **save both**.

### Key options

| Option | Value | Meaning |
|--------|-------|---------|
| `--e2ee` | `yes` | End-to-end encryption on by default (effective for 2-party calls) |
| `--require-e2ee` | `no` | Not enforced; 3+ participant calls fall back to cleartext with a notice |
| `--operator-room` | `yes` | Operator hub: only invite-link holders can join |
| `--tls` | `letsencrypt-sslip` | Auto certificate without a domain; use `letsencrypt-domain` with one |
| `--apk` | `yes\|no` | Serve the Android client from the login page (~20 MB) |

### Firewall

```sh
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
sudo ufw allow 8443/udp
```

If TURN uses a UDP port range, allow it according to your configuration (the default script handles this).

### Health check

```sh
curl -s https://<your-domain>/healthz
# Expected: ok
```

### Troubleshooting

- **Certificate failure**: verify ports 80/443 are publicly reachable and the DNS A record has propagated
- **Video fails to connect**: check UDP 8443; behind strict NAT, TURN takes over — ensure the UDP relay range is open
- **E2EE notice disappears**: E2EE auto-degrades for 3+ participants — a protocol limit (current implementation covers exactly 2)

---

## 推流接入 / Streaming ingestion

### 中文

**WHIP（推荐，OBS 30+ 原生支持）**

1. 创建一个允许 H.264 + Opus 的房间（见 `groups/whip.json`）
2. 从服务端生成 token：`galenectl create-token -group whip`
3. OBS 设置 → 推流 → 服务选 WHIP → 服务器填 `https://<host>:8443/group/whip/.whip` → Bearer Token 填上一步生成的 token
4. 开始推流后，OBS 画面会作为虚拟参会者出现在房间中

**RTMP（可选，需网关）**

RTMP 不是原生协议，需要 `nginx-rtmp` + `erdnaxe/galene-stream` 网关转码为 WebRTC。该网关作者标注**非生产级**（可能掉帧/崩溃）。部署到 Linux 后：

```sh
galene-stream --input "rtmp://127.0.0.1:1935/live/test" \
  --output "https://<host>:8443/group/whip/" --username bot
```

**注意**：推流房间不能开 E2EE — 外部推流源无法在浏览器内加密。这是协议层限制。

### English

**WHIP (recommended, native in OBS 30+)**

1. Create a room allowing H.264 + Opus (see `groups/whip.json`)
2. Generate a token: `galenectl create-token -group whip`
3. OBS → Settings → Stream → Service: WHIP → Server: `https://<host>:8443/group/whip/.whip` → Bearer Token: the token from step 2
4. Once streaming starts, the OBS feed appears as a virtual participant

**RTMP (optional, gateway required)**

RTMP is not native; it needs `nginx-rtmp` + `erdnaxe/galene-stream` to transcode into WebRTC. The gateway author marks it **not production-ready** (frame drops/crashes possible). On Linux:

```sh
galene-stream --input "rtmp://127.0.0.1:1935/live/test" \
  --output "https://<host>:8443/group/whip/" --username bot
```

**Note**: streaming rooms cannot use E2EE — external publishers cannot encrypt in-browser. This is a protocol-level constraint.
