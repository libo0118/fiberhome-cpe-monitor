# FiberHome 5G CPE Monitor (`fiberhome-cpe-monitor`)

适用于 **烽火 5G CPE（实测型号 LG6851F / 固件 RP0112，`/fh_api/` 加密接口）** 的轻量级 Go 单二进制监控面板与短信验证码推送服务。

- **零依赖单二进制**：纯 Go（`CGO_ENABLED=0`）内嵌前端页面与纯 Go SQLite，常驻内存约 **5–15 MB**。
- **网页在线配置、保存即热重载**：启动后直接打开网页点击「设置」，即可在线填写/修改 CPE 地址、账号密码、PushPlus Token 及轮询间隔，无需重启服务。
- **动态握手自适应**：自动请求 `is_encrypt` 解密动态 AES 派生密钥（不写死易失效的静态盐），CPE 重启不失效。
- **单端登录避让**：后台单一互斥会话池，检测到你从浏览器登录 CPE 原厂后台时自动避让（默认 10 分钟），也支持一键手动暂停避让 / 立即恢复，绝不互踢。
- **5G 射频与基站面板**：展示 5G NR / LTE 频段、PCI、ARFCN、RSRP / SINR / RSRQ / RSSI / CQI、载波聚合（PCC/SCC）、周边邻区、5G 芯片温度、今日/本月流量、锁频状态、外网出口 IP 及 7 天本地信号趋势图（支持日/夜双模式）。
- **一键蜂窝重拨换 IP**：通过切换飞行模式快速重拨获取新出口 IP，不影响锁频配置。
- **短信归档与 PushPlus 微信推送**：
  - 本地 SQLite 永久存档，支持服务端分页（10 / 20 / 50 条/页）、分类筛选（全部 / 验证码 / 通知）和关键词搜索。
  - 首次启动自动归档历史短信，**不刷屏推送旧短信**。
  - 新短信智能提取中英文验证码，PushPlus 推送标题直接展示验证码（如 `【验证码 482910】阿里云`），通知栏即可抄写。

## 快速开始

需要 Go 1.22+：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o cpe-monitor .
./cpe-monitor
```

直接浏览器打开 `http://<服务器IP>:8090`，点击页面上的 **「立即配置」** 或右上角 **「设置」**，填入 CPE 账号密码与 PushPlus Token，保存即生效。

## 部署为 Linux systemd 服务

```bash
sudo install -m 0755 cpe-monitor /usr/local/bin/cpe-monitor
sudo install -m 0644 deploy/cpe-monitor.service /etc/systemd/system/cpe-monitor.service
sudo mkdir -p /etc/cpe-monitor /var/lib/cpe-monitor
sudo chmod 700 /etc/cpe-monitor
sudo touch /etc/cpe-monitor/env && sudo chmod 600 /etc/cpe-monitor/env

sudo systemctl daemon-reload
sudo systemctl enable --now cpe-monitor.service
```

也可选择运行交互脚本 `scripts/init-cpe-monitor.sh` 通过终端录入凭据。

## 环境变量说明

网页保存的配置会持久化至 `0600` 权限的本地 SQLite 数据库并优先于环境变量生效；详见 [`.env.example`](.env.example)：

| 变量 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `LISTEN_ADDR` | `:8090` | Web 面板监听地址 |
| `DB_PATH` | `/var/lib/cpe-monitor/cpe.db` | SQLite 存档与配置路径（自动设为 `0600`） |
| `CPE_HOST` | `http://192.168.8.1` | 烽火 CPE 管理地址 |
| `CPE_USERNAME` | `admin` | CPE 登录用户名 |
| `CPE_PASSWORD` | _(空)_ | CPE 登录密码 |
| `PUSHPLUS_TOKEN` | _(空)_ | PushPlus 推送 Token（留空则仅归档不推送） |
| `PUSH_MODE` | `otp` | 微信推送范围：`otp`（默认，仅推送验证码）或 `all`（推送全部新短信） |
| `SMS_INTERVAL_SEC` | `3` | 新短信检查间隔（秒） |
| `RF_INTERVAL_SEC` | `30` | 射频与设备信息采样间隔（秒） |
| `YIELD_MINUTES` | `10` | 检测到其他端登录后台时的自动避让时长（分钟） |
| `MARK_SMS_READ` | `true` | 收到新短信并处理后自动标记 CPE 端已读 |
| `ALLOW_WEB_SETTINGS` | `true` | 是否允许通过网页修改配置（如需公网只读展示可设为 `false`） |

## 安全性说明

- `internal/cpe/rsa_key.b64` 为烽火 `LG6851F` 原厂 Web 前端 `/plugins/polyfill.min.js` 中公开下发的协议客户端解包密钥，非个人账号凭据。
- 所有用户凭据仅存放在宿主机 `0600` 权限的 SQLite 数据库或 `/etc/cpe-monitor/env` 中；`/api/settings` 仅返回是否已配置的布尔状态，不回显明文密码和 Token。
- 本服务默认无鉴权，建议仅在局域网或内网组网（如 EasyTier / Tailscale）中使用；如需对外只读开放请设置 `ALLOW_WEB_SETTINGS=false`。

## License

MIT
