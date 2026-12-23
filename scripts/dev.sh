#!/usr/bin/env bash
# 麦浪 AI Workspace · 一键启动前后端
#
#   make dev          # 推荐
#   bash scripts/dev.sh
#
# 行为：
#   1. 后端已就绪则复用，否则编译并启动（等 /healthz 通过再继续）
#   2. 前端已就绪则复用，否则启动 Vite
#   3. Ctrl+C 一次性停掉本次启动的所有进程
#
# 日志：.dev-logs/server.log、.dev-logs/web.log

set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SERVER_DIR="$ROOT/mailang-server"
WEB_DIR="$ROOT/mailang-web"
LOG_DIR="$ROOT/.dev-logs"

BACKEND_PORT="${BACKEND_PORT:-8787}"
FRONTEND_PORT="${FRONTEND_PORT:-5173}"

# dev 模式同样强制鉴权：未显式设置时用固定开发令牌，前后端保持一致。
export MAILANG_AUTH_TOKEN="${MAILANG_AUTH_TOKEN:-mailang-dev-token}"

BACKEND_URL="http://127.0.0.1:${BACKEND_PORT}"
# Vite 代理目标，必须与后端保持一致
MAILANG_BACKEND_URL="$BACKEND_URL"
export MAILANG_BACKEND_URL

mkdir -p "$LOG_DIR"

c_reset=$'\033[0m'; c_dim=$'\033[2m'; c_green=$'\033[32m'; c_cyan=$'\033[36m'; c_red=$'\033[31m'
say()  { printf '%s[mailang]%s %s\n' "$c_cyan" "$c_reset" "$*"; }
ok()   { printf '%s[mailang]%s %s\n' "$c_green" "$c_reset" "$*"; }
fail() { printf '%s[mailang]%s %s\n' "$c_red" "$c_reset" "$*" >&2; }

pids=()

cleanup() {
  trap - INT TERM EXIT
  echo
  say "正在停止本次启动的进程…"
  for pid in "${pids[@]:-}"; do
    [ -z "${pid:-}" ] && continue
    pkill -P "$pid" 2>/dev/null || true
    kill "$pid" 2>/dev/null || true
  done
  sleep 0.3
  for pid in "${pids[@]:-}"; do
    [ -z "${pid:-}" ] && continue
    pkill -9 -P "$pid" 2>/dev/null || true
    kill -9 "$pid" 2>/dev/null || true
  done
  ok "已停止"
  exit 0
}
trap cleanup INT TERM

port_busy() { lsof -ti:"$1" >/dev/null 2>&1; }
http_ready() { curl -fsS -o /dev/null --max-time 2 "$1" 2>/dev/null; }
# 只认我们自己的服务，避免把别的项目的 dev server 当成麦浪
backend_ready() { curl -fsS --max-time 2 "$BACKEND_URL/healthz" 2>/dev/null | grep -q '"app":"mailang"'; }
frontend_ours() { curl -fsS --max-time 2 "http://localhost:$1" 2>/dev/null | grep -q '麦浪 AI Workspace'; }

require() {
  command -v "$1" >/dev/null 2>&1 || { fail "缺少依赖：$1，请先安装。"; exit 1; }
}

require curl
require go
require pnpm
require lsof

# ---------- 依赖 ----------
if [ ! -d "$WEB_DIR/node_modules" ]; then
  say "未检测到前端依赖，执行 pnpm install…"
  ( cd "$WEB_DIR" && pnpm install ) || { fail "前端依赖安装失败"; exit 1; }
fi

# ---------- 后端 ----------
if backend_ready; then
  ok "后端已在 ${BACKEND_PORT} 运行，直接复用"
else
  if port_busy "$BACKEND_PORT"; then
    fail "端口 ${BACKEND_PORT} 被其他进程占用（不是麦浪后端）。请先释放，或 BACKEND_PORT=8788 make dev（需同时改 vite 代理）。"
    exit 1
  fi

  say "编译后端…"
  if ! ( cd "$SERVER_DIR" && go build -o bin/mailang-server ./cmd/api ); then
    fail "后端编译失败，详见上方输出"
    exit 1
  fi

  say "启动后端 → ${BACKEND_URL}"
  ( cd "$SERVER_DIR" && exec env MAILANG_HTTP_ADDR=":${BACKEND_PORT}" ./bin/mailang-server ) \
    >"$LOG_DIR/server.log" 2>&1 &
  pids+=("$!")

  for _ in $(seq 1 80); do
    if backend_ready; then break; fi
    if ! kill -0 "${pids[0]}" 2>/dev/null; then
      fail "后端启动失败，日志（.dev-logs/server.log）："
      tail -n 20 "$LOG_DIR/server.log" >&2 || true
      exit 1
    fi
    sleep 0.25
  done

  if ! backend_ready; then
    fail "后端 20 秒内未就绪，日志（.dev-logs/server.log）："
    tail -n 20 "$LOG_DIR/server.log" >&2 || true
    exit 1
  fi
  ok "后端就绪（健康检查通过）"
fi

# ---------- 前端 ----------
# 5173 常被其他项目的 dev server 占用：复用自家实例，否则自动顺延端口。
reuse_frontend=0
if frontend_ours "$FRONTEND_PORT"; then
  reuse_frontend=1
  ok "前端已在 ${FRONTEND_PORT} 运行，直接复用"
else
  for candidate in "$FRONTEND_PORT" 5174 5175 5176 5177; do
    if frontend_ours "$candidate"; then
      FRONTEND_PORT="$candidate"
      reuse_frontend=1
      ok "前端已在 ${FRONTEND_PORT} 运行，直接复用"
      break
    fi
    if ! port_busy "$candidate"; then
      FRONTEND_PORT="$candidate"
      break
    fi
  done
fi
FRONTEND_URL="http://localhost:${FRONTEND_PORT}"

if [ "$reuse_frontend" -eq 0 ]; then
  if port_busy "$FRONTEND_PORT"; then
    fail "5173–5177 均被占用，请用 FRONTEND_PORT=5180 make dev 指定端口。"
    exit 1
  fi

  say "启动前端 → ${FRONTEND_URL}"
  # Vite 只暴露 VITE_ 前缀的变量；把开发令牌传进去，前端会自动带上 Authorization。
  ( cd "$WEB_DIR" && exec env VITE_DEV_TOKEN="$MAILANG_AUTH_TOKEN" \
      pnpm dev --port "$FRONTEND_PORT" --strictPort ) \
    >"$LOG_DIR/web.log" 2>&1 &
  pids+=("$!")

  for _ in $(seq 1 120); do
    if frontend_ours "$FRONTEND_PORT"; then break; fi
    if ! kill -0 "${pids[1]}" 2>/dev/null; then
      fail "前端启动失败，日志（.dev-logs/web.log）："
      tail -n 20 "$LOG_DIR/web.log" >&2 || true
      exit 1
    fi
    sleep 0.25
  done

  if ! frontend_ours "$FRONTEND_PORT"; then
    fail "前端 30 秒内未就绪，日志（.dev-logs/web.log）："
    tail -n 20 "$LOG_DIR/web.log" >&2 || true
    exit 1
  fi
  ok "前端就绪"
fi

echo
ok "全部就绪"
printf '   %s界面%s  %s\n' "$c_dim" "$c_reset" "$FRONTEND_URL"
printf '   %s接口%s  %s/api/v1（健康检查 %s/healthz）%s\n' "$c_dim" "$c_reset" "$BACKEND_URL" "$BACKEND_URL" "$c_reset"
printf '   %s日志%s  tail -f .dev-logs/server.log .dev-logs/web.log\n' "$c_dim" "$c_reset"
printf '   %s停止%s  Ctrl+C\n' "$c_dim" "$c_reset"
echo

if [ ${#pids[@]} -eq 0 ]; then
  say "前后端都已在运行，本次无需新进程。"
  exit 0
fi

wait
