# FiberHome 5G CPE Monitor (`fiberhome-cpe-monitor`)

适用于 **烽火 5G CPE（实测型号 LG6851F / 固件 RP0112，`/fh_api/` 加密接口）** 的轻量级 Go 单二进制监控面板与短信验证码推送服务。

- **零依赖单二进制**：纯 Go（`CGO_ENABLED=0`）内嵌前端页面与纯 Go SQLite，常驻内存约 **5–15 MB**。
- **动态握手自适应**：自动请求 `is_encrypt` 解密动态 AES 派生密钥（不写死易失效的静态盐），CPE 重启不失效。
- **单端登录避让**：后台单一互斥会话池，检测到你从浏览器登录 CPE 原厂后台时自动避让（默认 10 分钟），也支持一键手动暂停避让 / 立即恢复，绝不互踢。
- **5G 射频与基站面板**：展示 5G NR / LTE 频段、PCI、ARFCN、RSRP / SINR / RSRQ / RSSI / CQI、载波聚合（PCC/SCC）、周边邻区、5G 芯片温度、今日/本月流量、锁频状态、外网出口 IP 及 7 天本地信号趋势图（支持日/夜双模式）。
- **一键蜂窝重拨换 IP**：通过切换飞行模式快速重拨获取新出口 IP，不影响锁频配置。
- **短信归档与 PushPlus 微信推送**：
  - 本地 SQLite 永久存档，支持服务端分页（10 / 20 / 50 条/页）、分类筛选（全部 / 验证码 / 通知）和关键词搜索。
  - 首次启动自动归档历史短信，**不刷屏推送旧短信**。
  - 新短信智能提取中英文验证码，PushPlus 推送标题直接展示验证码（如 `【验证码 482910】阿里云`），通知栏即可抄写。

## 快速编译

需要 Go 1.22+：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o cpe-monitor .
```

## 部署到 Linux（systemd）

```bash
sudo install -m 0755 cpe-monitor /usr/local/bin/cpe-monitor
sudo install -m 0755 scripts/init-cpe-monitor.sh /usr/local/bin/init-cpe-monitor
sudo install -m 0644 deploy/cpe-monitor.service /etc/systemd/system/cpe-monitor.service
sudo mkdir -p /etc/cpe-monitor /var/lib/cpe-monitor
sudo chmod 700 /etc/cpe-monitor

# 交互录入 CPE 密码与 PushPlus Token（写入 0600 权限文件并启动服务）
sudo systemctl daemon-reload
sudo systemctl enable cpe-monitor.service
sudo /usr/local/bin/init-cpe-monitor
```

启动后访问 `http://<服务器IP>:8090`。

## 环境变量说明

详见 [`.env.example`](.env.example)：

| 变量 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `LISTEN_ADDR` | `:8090` | Web 面板监听地址 |
| `DB_PATH` | `/var/lib/cpe-monitor/cpe.db` | SQLite 存档路径 |
| `CPE_HOST` | `http://192.168.8.1` | 烽火 CPE 管理地址 |
| `CPE_USERNAME` | `admin` | CPE 登录用户名 |
| `CPE_PASSWORD` | _(空)_ | CPE 登录密码 |
| `PUSHPLUS_TOKEN` | _(空)_ | PushPlus 推送 Token（留空则仅归档不推送） |
| `SMS_INTERVAL_SEC` | `3` | 新短信检查间隔（秒） |
| `RF_INTERVAL_SEC` | `30` | 射频与设备信息采样间隔（秒） |
| `YIELD_MINUTES` | `10` | 检测到其他端登录后台时的自动避让时长（分钟） |
| `MARK_SMS_READ` | `true` | 收到新短信并处理后自动标记 CPE 端已读 |

## 安全性说明

- `internal/cpe/rsa_key.b64` 为烽火 `LG6851F` 原厂 Web 前端 `/plugins/polyfill.min.js` 中公开下发的协议解包公钥/客户端解包密钥，非个人账号凭据。
- 所有用户凭据（`CPE_PASSWORD`、`PUSHPLUS_TOKEN`）仅存放在宿主机的 `/etc/cpe-monitor/env`（`0600` 权限），不进入代码仓库。

## License

MIT
