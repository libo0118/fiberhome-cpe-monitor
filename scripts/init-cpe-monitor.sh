#!/usr/bin/env bash
set -euo pipefail

ENV_DIR="/etc/cpe-monitor"
ENV_FILE="$ENV_DIR/env"

if [[ "$(id -u)" -ne 0 ]]; then
  echo "请使用 sudo 运行：sudo /usr/local/bin/init-cpe-monitor" >&2
  exit 1
fi

echo "=== 烽火 5G CPE 监控台凭据初始化 ==="
echo "配置文件路径：$ENV_FILE（权限 0600，仅 root 可读）"
echo ""

CUR_HOST="http://192.168.8.1"
CUR_USER="admin"
CUR_PUSH=""
if [[ -f "$ENV_FILE" ]]; then
  # shellcheck disable=SC1090
  source "$ENV_FILE" || true
  CUR_HOST="${CPE_HOST:-$CUR_HOST}"
  CUR_USER="${CPE_USERNAME:-$CUR_USER}"
  CUR_PUSH="${PUSHPLUS_TOKEN:-}"
fi

strip_ws() { printf '%s' "$1" | tr -d '
' | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//'; }

read -rp "CPE 地址 [${CUR_HOST}]: " IN_HOST
IN_HOST="$(strip_ws "$IN_HOST")"
CPE_HOST="${IN_HOST:-$CUR_HOST}"

read -rp "CPE 管理用户名 [${CUR_USER}]: " IN_USER
IN_USER="$(strip_ws "$IN_USER")"
CPE_USERNAME="${IN_USER:-$CUR_USER}"

read -rsp "CPE 管理密码（输入不回显）: " IN_PASS
echo ""
IN_PASS="$(printf '%s' "$IN_PASS" | tr -d '
')"
if [[ -z "$IN_PASS" ]]; then
  if [[ -n "${CPE_PASSWORD:-}" ]]; then
    echo ">>> 保留现有 CPE 密码"
  else
    echo "错误：CPE 密码不能为空" >&2
    exit 1
  fi
else
  CPE_PASSWORD="$IN_PASS"
fi

if [[ -n "$CUR_PUSH" ]]; then
  read -rsp "PushPlus Token（回车保留现有配置，输入不回显）: " IN_PUSH
else
  read -rsp "PushPlus Token（输入不回显，可留空稍后补填）: " IN_PUSH
fi
echo ""
IN_PUSH="$(strip_ws "$IN_PUSH")"
PUSHPLUS_TOKEN="${IN_PUSH:-$CUR_PUSH}"

mkdir -p "$ENV_DIR" /var/lib/cpe-monitor
chmod 700 "$ENV_DIR"

umask 077
cat > "$ENV_FILE" <<ENVEOF
LISTEN_ADDR=:8090
DB_PATH=/var/lib/cpe-monitor/cpe.db
CPE_HOST=${CPE_HOST}
CPE_USERNAME=${CPE_USERNAME}
CPE_PASSWORD=${CPE_PASSWORD}
PUSHPLUS_TOKEN=${PUSHPLUS_TOKEN}
SMS_INTERVAL_SEC=3
RF_INTERVAL_SEC=30
YIELD_MINUTES=10
MARK_SMS_READ=true
ENVEOF
chmod 600 "$ENV_FILE"

echo ">>> 已安全写入 $ENV_FILE，正在重启 cpe-monitor.service..."
systemctl restart cpe-monitor.service
sleep 2
systemctl --no-pager -l status cpe-monitor.service | head -n 16
echo ""
echo ">>> 初始化完成！访问面板：http://<本机IP>:8090"
