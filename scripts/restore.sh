#!/usr/bin/env bash
# 麦浪 AI Workspace · 从备份恢复
#
#   make restore FILE=backups/mailang-20261223-145600.db
#   ./scripts/restore.sh backups/xxx.db [--target /tmp/other.db] [--force]
#
# 安全设计：
#   · 先校验 sha256（存在则必须一致），再校验备份自身完整性
#   · 覆盖前把当前库另存为 *.pre-restore-<时间>，恢复错了还能退回去
#   · 默认要求先停服务（写库时替换文件会损坏数据）
#   · --target 可恢复到别的路径，用于演练或旁路验证

set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

c_red=$'\033[31m'; c_green=$'\033[32m'; c_yellow=$'\033[33m'; c_cyan=$'\033[36m'; c_reset=$'\033[0m'
say()  { printf '%s[restore]%s %s\n' "$c_cyan" "$c_reset" "$*"; }
ok()   { printf '%s[restore]%s %s\n' "$c_green" "$c_reset" "$*"; }
warn() { printf '%s[restore]%s %s\n' "$c_yellow" "$c_reset" "$*"; }
die()  { printf '%s[restore]%s %s\n' "$c_red" "$c_reset" "$*" >&2; exit 1; }

SRC=""; TARGET=""; FORCE=0
while [ $# -gt 0 ]; do
  case "$1" in
    --target) TARGET="${2:-}"; shift 2 ;;
    --force)  FORCE=1; shift ;;
    -*)       die "未知参数：$1" ;;
    *)        SRC="$1"; shift ;;
  esac
done

[ -n "$SRC" ] || die "用法：$0 <备份文件> [--target 路径] [--force]"
[ -f "$SRC" ] || die "备份文件不存在：$SRC"

load_env() {
  for f in "$ROOT/.env" "$ROOT/mailang-server/.env"; do
    [ -f "$f" ] || continue
    while IFS='=' read -r key value; do
      key="$(echo "$key" | tr -d '[:space:]')"
      case "$key" in ''|'#'*) continue ;; esac
      [ -n "${!key:-}" ] && continue
      value="$(echo "$value" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' -e 's/^"//' -e 's/"$//' -e "s/^'//" -e "s/'$//")"
      export "$key=$value"
    done < "$f"
  done
}
load_env

DRIVER="${MAILANG_DB_DRIVER:-sqlite}"
DSN="${MAILANG_DB_DSN:-./data/mailang.db}"

checksum_tool() {
  if command -v sha256sum >/dev/null 2>&1; then echo "sha256sum"
  elif command -v shasum >/dev/null 2>&1; then echo "shasum -a 256"
  else echo ""; fi
}

# 1) 校验和（有 .sha256 就必须一致）
#
# 先校验**原始文件**（可能是密文）：sha256 是对最终产物的记录，
# 解密之后内容变了，比对的对象也必须换。
CK="$(checksum_tool)"
if [ -n "$CK" ] && [ -f "$SRC.sha256" ]; then
  say "校验 sha256…"
  EXPECTED="$(awk '{print $1}' "$SRC.sha256")"
  ACTUAL="$(cd "$(dirname "$SRC")" && $CK "$(basename "$SRC")" | awk '{print $1}')"
  [ "$EXPECTED" = "$ACTUAL" ] || die "校验和不匹配，备份可能已损坏或被改动"
  ok "校验和一致"
elif [ -f "$SRC.sha256" ]; then
  warn "未找到 sha256 工具，跳过校验和比对"
else
  warn "备份旁没有 .sha256 文件，跳过校验和比对"
fi

# 2) 加密备份要先解密
#
# 备份里是全部对话明文，所以备份本身是加密的（如果配了口令）。
# 恢复流程是：校验 → 解密 → 覆盖。
#
# 解密用 mailang-server 的 crypt 子命令：加密格式只有一处实现。
# 脚本自己用 openssl 重写一遍，两边的分块方式迟早会不一致，
# 然后恢复时就会莫名其妙地失败。
DECRYPTED_TMP=""
if [ -n "${MAILANG_BACKUP_PASSPHRASE:-}" ]; then
  SERVER_BIN="$ROOT/mailang-server/bin/mailang-server"
  if [ -x "$SERVER_BIN" ] && "$SERVER_BIN" crypt is-encrypted "$SRC" 2>/dev/null; then
    say "源备份已加密，先解密…"
    DECRYPTED_TMP="$(mktemp -t mailang-dec-XXXXXX)"
    if ! "$SERVER_BIN" crypt decrypt "$SRC" "$DECRYPTED_TMP"; then
      rm -f "$DECRYPTED_TMP"
      die "解密失败（口令不对或文件已损坏）"
    fi
    ok "解密完成"
    SRC="$DECRYPTED_TMP"
  fi
fi

# 2.5) 归档备份（tar.gz）要先拆开：数据库 + 附件。
#
# 识别靠内容（gzip 魔数 1f 8b），不靠扩展名——扩展名可以随便改。
# 拆出来的数据库替换 $SRC 继续走后面的流程，附件直接落回 uploads 目录。
if [ -f "$SRC" ] && [ "$(head -c 2 "$SRC" | od -An -tx1 | tr -d ' \n')" = "1f8b" ]; then
  command -v tar >/dev/null 2>&1 || die "缺少 tar 命令，无法解开归档备份"

  UNPACK="$(mktemp -d -t mailang-unpack-XXXXXX)"
  say "检测到归档备份，解包中…"
  if ! tar -xzf "$SRC" -C "$UNPACK"; then
    rm -rf "$UNPACK"
    die "解包失败（归档可能已损坏）"
  fi
  [ -f "$UNPACK/mailang.db" ] || { rm -rf "$UNPACK"; die "归档里没有 mailang.db"; }
  SRC="$UNPACK/mailang.db"
  UNPACK_DIR="$UNPACK"

  # 附件落回 uploads 目录。
  UPLOAD_DIR_ABS=""
  case "${MAILANG_UPLOAD_DIR:-./data/uploads}" in
    /*) UPLOAD_DIR_ABS="${MAILANG_UPLOAD_DIR}" ;;
    *)  UPLOAD_DIR_ABS="$ROOT/mailang-server/${MAILANG_UPLOAD_DIR:-./data/uploads}" ;;
  esac
  if [ -d "$UNPACK/uploads" ]; then
    if [ -n "$TARGET" ]; then
      # 恢复到旁路路径时，附件也放旁边，别污染真实附件目录。
      UPLOAD_DIR_ABS="$(dirname "$TARGET")/uploads"
    fi
    mkdir -p "$UPLOAD_DIR_ABS"
    # 先清空再放：避免新旧附件混在一起（附件 id 是 UUID，不会撞，但旧文件是垃圾）。
    if [ "${FORCE:-0}" -eq 1 ] || [ -n "$TARGET" ]; then
      rm -rf "${UPLOAD_DIR_ABS:?}"/* 2>/dev/null || true
    fi
    if ! cp -R "$UNPACK/uploads/." "$UPLOAD_DIR_ABS/"; then
      rm -rf "$UNPACK"
      die "复制附件失败"
    fi
    ATTACH_COUNT="$(find "$UPLOAD_DIR_ABS" -type f 2>/dev/null | wc -l | tr -d ' ')"
    ok "附件已恢复：$ATTACH_COUNT 个文件 → $UPLOAD_DIR_ABS"
  else
    say "归档里没有 uploads（这份备份不含附件）"
  fi
fi

case "$DRIVER" in
  sqlite|sqlite3)
    command -v sqlite3 >/dev/null 2>&1 || die "缺少 sqlite3 命令"

    # 3) 备份自身必须可用。
    # 在临时副本上校验：sqlite3 打开文件会在旁边生成 -wal/-shm，
    # 直接对备份操作会在备份目录留下垃圾文件（甚至污染之后的恢复）。
    TMP_CHECK="$(mktemp -t mailang-check-XXXXXX)"
    cp "$SRC" "$TMP_CHECK"
    INTEGRITY="$(sqlite3 "$TMP_CHECK" 'PRAGMA integrity_check;' 2>&1 | head -1)"
    TABLES_TMP="$(sqlite3 "$TMP_CHECK" "select count(*) from sqlite_master where type='table';" 2>/dev/null || echo '?')"
    CONVS_TMP="$(sqlite3 "$TMP_CHECK" "select count(*) from ai_conversation;" 2>/dev/null || echo '?')"
    rm -f "$TMP_CHECK" "$TMP_CHECK-wal" "$TMP_CHECK-shm"
    [ "$INTEGRITY" = "ok" ] || die "备份文件完整性校验失败：$INTEGRITY"

    case "$DSN" in
      /*) DEFAULT_DB="$DSN" ;;
      *)  DEFAULT_DB="$ROOT/mailang-server/${DSN#./}" ;;
    esac
    DEST="${TARGET:-$DEFAULT_DB}"

    # 4) 覆盖真实库前确认服务已停
    if [ -z "$TARGET" ] && [ "$FORCE" -ne 1 ]; then
      if lsof -nP -iTCP:8787 -sTCP:LISTEN >/dev/null 2>&1; then
        die "检测到服务仍在 8787 端口运行。请先停止（Ctrl+C 或 kill），或用 --force 明确承担风险"
      fi
    fi

    say "备份内容：表 ${TABLES_TMP} 张，会话 ${CONVS_TMP} 条"

    # 5) 覆盖前保留现状
    if [ -f "$DEST" ]; then
      SIDEKICK="$DEST.pre-restore-$(date +%Y%m%d-%H%M%S)"
      cp "$DEST" "$SIDEKICK"
      ok "当前库已另存：$(basename "$SIDEKICK")"
    fi

    # 6) WAL/SHM 必须清掉，否则残留日志会让恢复后的库不一致
    rm -f "$DEST-wal" "$DEST-shm"
    mkdir -p "$(dirname "$DEST")"
    cp "$SRC" "$DEST"
    ok "已恢复到：$DEST"

    NEW_COUNT="$(sqlite3 "$DEST" "select count(*) from ai_conversation;" 2>/dev/null || echo '?')"
    ok "复核：会话 $NEW_COUNT 条"
    ;;

  postgres|postgresql)
    command -v pg_restore >/dev/null 2>&1 || die "缺少 pg_restore 命令"
    warn "PostgreSQL 恢复会覆盖同名对象，请确认已停止服务"
    pg_restore --clean --if-exists --no-owner --no-privileges --dbname="$DSN" "$SRC" \
      || die "pg_restore 失败（部分对象可能已恢复，请检查）"
    ok "PostgreSQL 恢复完成"
    ;;

  *) die "不支持的数据库驱动：$DRIVER" ;;
esac

# 清理解密出来的临时文件（里面是明文对话，必须删）。
if [ -n "$DECRYPTED_TMP" ] && [ -f "$DECRYPTED_TMP" ]; then
  rm -f "$DECRYPTED_TMP" "$DECRYPTED_TMP-wal" "$DECRYPTED_TMP-shm"
fi
# 清理解包出来的临时目录（里面有明文库与附件）。
if [ -n "${UNPACK_DIR:-}" ] && [ -d "$UNPACK_DIR" ]; then
  rm -rf "$UNPACK_DIR"
fi

printf '\n提示：恢复完成后重新启动服务，并检查 %s\n' "GET /api/v1/healthz 与 GET /api/v1/bootstrap"
