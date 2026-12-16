# FiberHome 5G CPE Monitor (`fiberhome-cpe-monitor`)

[![Build & Publish](https://github.com/libo0118/fiberhome-cpe-monitor/actions/workflows/docker.yml/badge.svg)](https://github.com/libo0118/fiberhome-cpe-monitor/actions/workflows/docker.yml)
[![Release](https://img.shields.io/github/v/release/libo0118/fiberhome-cpe-monitor)](https://github.com/libo0118/fiberhome-cpe-monitor/releases/latest)
[![GHCR](https://img.shields.io/badge/ghcr.io-amd64%20%7C%20arm64-2496ED?logo=docker&logoColor=white)](https://github.com/libo0118/fiberhome-cpe-monitor/pkgs/container/fiberhome-cpe-monitor)
[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)

适用于 **烽火 5G CPE（实测型号 LG6851F / 固件 RP0112，`/fh_api/` 加密接口）** 的轻量级 Go 单二进制监控面板、多 SIM 卡流量管理、接入终端观测与短信验证码微信推送服务。

## 界面预览

### 日间模式（默认）
![日间模式主界面](docs/screenshots/dashboard-light.png)

### 夜间模式 · 流量校准与多卡账本 · 网页在线设置
<table>
  <tr>
    <td><img src="docs/screenshots/dashboard-dark.png" alt="夜间模式主界面" /></td>
    <td><img src="docs/screenshots/traffic-modal.png" alt="流量校准与多卡账本弹窗" /></td>
    <td><img src="docs/screenshots/settings-modal.png" alt="网页在线配置弹窗" /></td>
  </tr>
</table>

## 核心特性

- **极简轻量**：纯 Go 静态单二进制（`CGO_ENABLED=0`）内嵌前端页面与纯 Go SQLite，常驻内存约 **10–25 MB**，Docker / Podman 镜像约 **18 MB**（原生支持 `linux/amd64` 与 `linux/arm64`）。
- **网页在线配置、保存即热重载**：启动后打开浏览器点击 **「设置」**，即可在线配置 CPE 地址、账号密码、PushPlus Token、推送范围（仅验证码 / 全部短信）与轮询间隔，无需重启。
- **动态握手自适应 & 单端登录避让**：自动请求 `is_encrypt` 解密动态 AES 派生密钥，CPE 重启不失效；后台单一互斥会话池检测到浏览器打开原厂后台时自动避让（默认 10 分钟），亦支持手动避让与恢复，绝不互踢。
- **基于 ICCID 的多 SIM 卡独立流量账本（换卡不串账）**：
  - 按 SIM 卡唯一 `ICCID` 自动建档与切换（移动 / 电信 / 联通多卡混插互不串账），本地增量记账顺带解决原厂 CPE 断电重启丢增量统计的问题。
  - **1 GB 安全余量防超套**（每卡可独立调整）：实时展示 **扣余量后可用剩余、实际剩余、安全余量警戒刻度条、距下月清零剩余天数与日均可用流量**。
  - **运营商流量短信自动识别 & 一键校准**：自动解析 `10086` / `10001` / `10010` 月度余量短信（自动过滤 500MB/2GB 日包、小时包与订购提醒防误识别），一键填充并支持按「本月已用」或「当前剩余」校准。
  - **CPE 原厂日/月流量限制读写与动态自动适配**：支持读写 CPE 原厂日/月限额开关（`TodayThresholdSwitch` / `monthThresholdSwitch`）、限额阈值、超限告警与每月结算日；适配 CPE 月限额时直接按 **`⌊CPE 当前原始已用 + 当前卡可用剩余⌋`** 向下取整写入，不动原厂已用计数、不误报超限，并支持开启 **「自动适配」** 在换卡 / 校准 / 重启计数回退时自动重新对齐。
- **在线 / 离线接入终端观测**：完整展示直连 CPE 的有线（LAN）及 2.4G / 5G Wi-Fi 终端列表，支持「在线 / 离线」分段切换，查看终端名称、IPv4 / IPv6、MAC、接入方式、实时上下行速率与在线时长。
- **系统负载与硬件健康**：进度条直观展示 CPE 的 CPU 占用、内存使用率、5G 模组温度与 4G 模组温度，同时展示 5G 模组型号与基带版本、固件版本及定时重启计划。
- **5G 射频、WAN IPv6 与锁频面板**：展示 5G NR / LTE 频段、PCI、ARFCN、RSRP / SINR / RSRQ / RSSI / CQI、载波聚合（PCC/SCC）、周边邻区、外网出口 IP、WAN IPv6 `/64` 前缀、APN、完整 5G + 4G 锁频频段、锁小区状态、内置/外置天线模式以及 7 天本地信号趋势图（日/夜双模式）。
- **Wi-Fi 概览与脱敏 SIM 信息**：同步校验射频总开关（`WiFi.Radio.1/2.Enable`）与 SSID 状态，查看 2.4G / 5G 启停、频宽与双频合一状态（不暴露 Wi-Fi 密码）；SIM 卡槽、本机号码、IMEI / IMSI / ICCID 默认掩码隐藏，支持一键切换明文显示，`/api/debug/raw` 亦自动脱敏。
- **短信收发、本地归档 & PushPlus 微信推送**：
  - 支持网页直接发送短信（按当前在位 SIM 卡运营商自动优先展示 `10086` / `10001` / `10010` 查流量与查话费快捷指令），同步归档发件箱并在「已发」标签下回溯。
  - 本地 SQLite 永久存档，支持服务端分页（10 / 20 / 50 条/页）、分类筛选（全部 / 验证码 / 通知 / 已发）与搜索；首次启动自动归档历史短信，**不刷屏推送旧短信**。
  - 默认 **仅推送含验证码的短信**（普通通知/营销短信仅本地存档，可在设置中随时切为推送全部），微信推送标题直接展示验证码（如 `【验证码 482910】阿里云`）。
- **一键远程控制**：支持一键蜂窝重拨换 IP（飞行模式重拨，不影响锁频）以及二次确认防误触的一键重启 CPE（均受 `ALLOW_WEB_SETTINGS` 保护）。

---

## 方式一：Docker / Podman 部署（推荐）

预编译双架构镜像（`linux/amd64` / `linux/arm64`，约 18 MB），适用于飞牛 fnOS、群晖 DSM、极空间、软路由或任意 Linux 主机，**无需安装 Go，免本地编译**。

### Docker / Podman 一行启动
```bash
# 使用 Podman 时把开头的 docker 替换为 podman 即可
docker run -d \
  --name fiberhome-cpe-monitor \
  --restart unless-stopped \
  -p 8090:8090 \
  -v $(pwd)/data:/data \
  -e TZ=Asia/Shanghai \
  ghcr.io/libo0118/fiberhome-cpe-monitor:latest
```

### Docker Compose 启动与升级
```bash
git clone https://github.com/libo0118/fiberhome-cpe-monitor.git
cd fiberhome-cpe-monitor
docker compose up -d

# 后续更新到最新版本
docker compose pull && docker compose up -d
```

启动后浏览器打开 `http://<宿主机IP>:8090`，点击 **「立即配置」** 填入 CPE 密码与 PushPlus Token 即可使用。

> **网络说明**：容器需要能路由到 CPE 地址（默认 `http://192.168.8.1`）。默认 `bridge` 模式通常会通过宿主机默认路由正常访问；如果你的宿主机处于多网段或旁路由拓扑，可在 `docker-compose.yml` 中启用 `network_mode: host`。

---

## 方式二：Linux 静态二进制 + systemd 部署

适合 LXC / 极简 Linux 服务器裸跑（无容器引擎开销，常驻内存 ~20 MB）。

### 直接下载预编译二进制（推荐，免装 Go）

从 [GitHub Releases](https://github.com/libo0118/fiberhome-cpe-monitor/releases/latest) 下载对应架构文件（`amd64` 或 `arm64`）：

```bash
ARCH=amd64 # ARM64 设备改为 arm64
curl -fL "https://github.com/libo0118/fiberhome-cpe-monitor/releases/latest/download/cpe-monitor-linux-${ARCH}" -o /tmp/cpe-monitor
sudo install -m 0755 /tmp/cpe-monitor /usr/local/bin/cpe-monitor
rm -f /tmp/cpe-monitor

sudo curl -fL "https://raw.githubusercontent.com/libo0118/fiberhome-cpe-monitor/main/deploy/cpe-monitor.service" -o /etc/systemd/system/cpe-monitor.service
sudo mkdir -p /etc/cpe-monitor /var/lib/cpe-monitor
sudo chmod 700 /etc/cpe-monitor
sudo touch /etc/cpe-monitor/env && sudo chmod 600 /etc/cpe-monitor/env

sudo systemctl daemon-reload
sudo systemctl enable --now cpe-monitor.service
```

打开 `http://<服务器IP>:8090` 在线配置即可（也可选用 `scripts/init-cpe-monitor.sh` 通过终端录入）。

### 从源码自行编译（可选）
```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o cpe-monitor .
```

---

## 多卡换卡与 CPE 原厂限额联动说明

- 首次给当前卡校准时，点击 `10086` / `10001` / `10010` 短信提示条的 **「一键校准」**，确认套餐总量与安全余量（默认 `1 GB`），保持 **「同步适配 CPE 月限额」** 默认勾选并保存即可。
- 勾选 **「自动适配」** 后，后台按 `⌊CPE 当前原始已用 + 当前卡可用剩余⌋` 动态对齐 CPE 硬件月上限：日常上网两者之和恒定、零额外写入；一旦换上其他已知卡、重新校准或 CPE 重启计数回退（偏差 ≥ 2 GB），自动重新对齐，不破坏原厂上传/下载统计，也绝不因旧卡计数过大而误触发「已达上限」。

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
| `ALLOW_WEB_SETTINGS` | `true` | 是否允许通过网页修改配置、流量校准/限额、发短信、重拨及重启（只读锁定可设为 `false`） |

## 安全性说明

- `internal/cpe/rsa_key.b64` 为烽火 `LG6851F` 原厂 Web 前端 `/plugins/polyfill.min.js` 中公开下发的协议客户端解包密钥，非个人账号凭据。
- 所有用户凭据与 SIM 卡档案仅存放在宿主机 `0600` 权限的 SQLite 数据库或 `/etc/cpe-monitor/env` 中；`/api/settings` 仅返回是否已配置的布尔状态，绝不回显明文密码和 Token；`/api/debug/raw` 自动掩码 IMEI / IMSI / ICCID / 手机号。
- 本服务默认无鉴权，建议仅在局域网或内网组网（如 EasyTier / Tailscale）中使用；如需对外只读开放请设置 `ALLOW_WEB_SETTINGS=false`。

## License

MIT
