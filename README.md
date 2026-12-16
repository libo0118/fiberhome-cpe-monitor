# FiberHome 5G CPE Monitor (`fiberhome-cpe-monitor`)

适用于 **烽火 5G CPE（实测型号 LG6851F / 固件 RP0112，`/fh_api/` 加密接口）** 的轻量级 Go 单二进制监控面板与短信验证码微信推送服务。

## 界面预览

### 日间模式（默认）
![日间模式主界面](docs/screenshots/dashboard-light.png)

### 夜间模式 & 网页在线设置
<table>
  <tr>
    <td><img src="docs/screenshots/dashboard-dark.png" alt="夜间模式主界面" /></td>
    <td><img src="docs/screenshots/settings-modal.png" alt="网页在线配置弹窗" /></td>
  </tr>
</table>

## 核心特性

- **极简轻量**：纯 Go 静态单二进制（`CGO_ENABLED=0`）内嵌前端页面与纯 Go SQLite，常驻内存约 **5–15 MB**，Docker 镜像约 **18 MB**（支持 `linux/amd64` 与 `linux/arm64`）。
- **网页在线配置、保存即热重载**：启动后打开浏览器点击 **「设置」**，即可在线配置 CPE 地址、账号密码、PushPlus Token、推送范围（仅验证码 / 全部短信）与轮询间隔，无需重启。
- **动态握手自适应**：自动请求 `is_encrypt` 解密动态 AES 派生密钥，CPE 重启不失效。
- **单端登录避让**：后台单一互斥会话池，检测到你从浏览器打开原厂后台时自动避让（默认 10 分钟），也支持一键手动暂停避让 / 立即恢复，绝不互踢。
- **5G 射频与基站面板**：展示 5G NR / LTE 频段、PCI、ARFCN、RSRP / SINR / RSRQ / RSSI / CQI、载波聚合（PCC/SCC）、周边邻区、5G 芯片温度、今日/本月流量、锁频状态、外网出口 IP 及 7 天本地信号趋势图（支持日/夜双模式）。
- **一键蜂窝重拨换 IP**：通过切换飞行模式快速重拨获取新出口 IP，不影响锁频配置。
- **短信本地归档 & PushPlus 微信推送**：
  - 本地 SQLite 永久存档，支持服务端分页（10 / 20 / 50 条/页）、分类筛选（全部 / 验证码 / 通知）与搜索。
  - 首次启动自动归档历史短信，**不刷屏推送旧短信**。
  - 默认 **仅推送含验证码的短信**（普通通知/营销短信仅本地存档，可在设置中随时切为推送全部），微信推送标题直接展示验证码（如 `【验证码 482910】阿里云`）。

---

## 方式一：Docker Compose 部署（推荐）

适用于群晖 DSM、飞牛 fnOS、极空间、软路由（x86_64 / ARM64）或任意 Linux 主机：

```bash
git clone https://github.com/libo0118/fiberhome-cpe-monitor.git
cd fiberhome-cpe-monitor
docker compose up -d --build
```

启动后浏览器打开 `http://<宿主机IP>:8090`，点击 **「立即配置」** 填入 CPE 密码与 PushPlus Token 即可使用。

> **网络说明**：容器需要能路由到 CPE 地址（默认 `http://192.168.8.1`）。默认 `bridge` 模式通常会通过宿主机默认路由正常访问；如果你的宿主机处于特殊多网段拓扑，可在 `docker-compose.yml` 中启用 `network_mode: host`。

---

## 方式二：Go 单二进制 + Linux systemd 部署

需要 Go 1.24+：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o cpe-monitor .
sudo install -m 0755 cpe-monitor /usr/local/bin/cpe-monitor
sudo install -m 0644 deploy/cpe-monitor.service /etc/systemd/system/cpe-monitor.service
sudo mkdir -p /etc/cpe-monitor /var/lib/cpe-monitor
sudo chmod 700 /etc/cpe-monitor
sudo touch /etc/cpe-monitor/env && sudo chmod 600 /etc/cpe-monitor/env

sudo systemctl daemon-reload
sudo systemctl enable --now cpe-monitor.service
```

打开 `http://<服务器IP>:8090` 在线配置即可（也可选用 `scripts/init-cpe-monitor.sh` 通过终端录入）。

---

## 环境变量说明

网页保存的配置会持久化至 `0600` 权限的 SQLite 数据库并优先于环境变量生效；详见 [`.env.example`](.env.example)：

| 变量 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `LISTEN_ADDR` | `:8090` | Web 面板监听地址 |
| `DB_PATH` | `/var/lib/cpe-monitor/cpe.db` | SQLite 存档与配置路径（Docker 镜像默认为 `/data/cpe.db`，自动设 `0600`） |
| `CPE_HOST` | `http://192.168.8.1` | 烽火 CPE 管理地址 |
| `CPE_USERNAME` | `admin` | CPE 登录用户名 |
| `CPE_PASSWORD` | _(空)_ | CPE 登录密码（推荐在网页「设置」中填写） |
| `PUSHPLUS_TOKEN` | _(空)_ | PushPlus 推送 Token（留空则仅归档不推送） |
| `PUSH_MODE` | `otp` | 微信推送范围：`otp`（默认，仅推送验证码）或 `all`（推送全部新短信） |
| `SMS_INTERVAL_SEC` | `3` | 新短信检查间隔（秒） |
| `RF_INTERVAL_SEC` | `30` | 射频与设备信息采样间隔（秒） |
| `YIELD_MINUTES` | `10` | 检测到其他端登录后台时的自动避让时长（分钟） |
| `MARK_SMS_READ` | `true` | 收到新短信并处理后自动标记 CPE 端已读 |
| `ALLOW_WEB_SETTINGS` | `true` | 是否允许通过网页修改配置（如需只读锁定可设为 `false`） |

## 安全性说明

- `internal/cpe/rsa_key.b64` 为烽火 `LG6851F` 原厂 Web 前端 `/plugins/polyfill.min.js` 中公开下发的协议客户端解包密钥，非个人账号凭据。
- 所有用户凭据仅存放在宿主机 `0600` 权限的 SQLite 数据库或 `/etc/cpe-monitor/env` 中；`/api/settings` 仅返回是否已配置的布尔状态，绝不回显明文密码和 Token。
- 本服务默认无鉴权，建议仅在局域网或内网组网（如 EasyTier / Tailscale）中使用；如需对外只读开放请设置 `ALLOW_WEB_SETTINGS=false`。

## License

MIT
