#!/usr/bin/env bash
# 麦浪 AI Workspace · 数据库备份
#
#   make backup            # 备份一次
#   ./scripts/backup.sh
#
# 关键点：
#   · SQLite 开了 WAL，直接 cp 可能拿到不一致快照，必须用 sqlite3 的 .backup
#   · PostgreSQL 用 pg_dump 自定义格式（可选择性恢复）
#   · 备份后立刻做完整性校验，并把 sha256 写进同名 .sha256 文件
#   · 只保留最近 N 份（默认 7），避免磁盘被备份吃满
#   · 配了 MAILANG_BACKUP_PASSPHRASE 时，备份会**加密**（备份里是全部对话明文）
#   · 附件（图片）不在数据库里，所以会打成 tar.gz 一起备份

set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

BACKUP_DIR="${BACKUP_DIR:-$ROOT/backups}"
KEEP="${BACKUP_KEEP:-7}"

c_red=$'\033[31m'; c_green=$'\033[32m'; c_cyan=$'\033[36m'; c_dim=$'\033[2m'; c_reset=$'\033[0m'
say()  { printf '%s[backup]%s %s\n' "$c_cyan" "$c_reset" "$*"; }
ok()   { printf '%s[backup]%s %s\n' "$c_green" "$c_reset" "$*"; }
die()  { printf '%s[backup]%s %s\n' "$c_red" "$c_reset" "$*" >&2; exit 1; }

# 读 .env（根目录优先，其次 mailang-server/），已存在的环境变量不覆盖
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

checksum_tool() {
  if command -v sha256sum >/dev/null 2>&1; then echo "sha256sum"
  elif command -v shasum >/dev/null 2>&1; then echo "shasum -a 256"
  else echo ""; fi
}

load_env
DRIVER="${MAILANG_DB_DRIVER:-sqlite}"
DSN="${MAILANG_DB_DSN:-./data/mailang.db}"
STAMP="$(date +%Y%m%d-%H%M%S)"
mkdir -p "$BACKUP_DIR"

case "$DRIVER" in
  sqlite|sqlite3)
    # 相对路径按后端工作目录解释（server 在 mailang-server/ 下运行）
    case "$DSN" in
      /*) DB_PATH="$DSN" ;;
      *)  DB_PATH="$ROOT/mailang-server/${DSN#./}" ;;
    esac
    [ -f "$DB_PATH" ] || die "找不到 SQLite 数据库：$DB_PATH"
    command -v sqlite3 >/dev/null 2>&1 || die "缺少 sqlite3 命令"

    OUT="$BACKUP_DIR/mailang-$STAMP.db"
    say "备份 SQLite（WAL 在线备份）→ $(basename "$OUT")"
    # .backup 由 SQLite 自己处理 WAL 与并发写，比 cp 安全
    if ! sqlite3 "$DB_PATH" ".backup '$OUT'"; then
      rm -f "$OUT"
      die "sqlite3 .backup 失败"
    fi

    # 完整性校验：坏备份比没备份更危险，因为它会让人误以为安全
    INTEGRITY="$(sqlite3 "$OUT" 'PRAGMA integrity_check;' 2>&1 | head -1)"
    if [ "$INTEGRITY" != "ok" ]; then
      die "备份完整性校验失败：$INTEGRITY（已保留文件供排查：$OUT）"
    fi
    TABLES="$(sqlite3 "$OUT" "select count(*) from sqlite_master where type='table';")"
    SCHEMA="$(sqlite3 "$OUT" "select coalesce(max(version),0) from schema_migrations;" 2>/dev/null || echo '?')"
    # sqlite3 打开备份文件时会附带生成 -wal/-shm；它们不属于备份内容，
    # 留着会让 restore 端读到陈旧日志，直接清掉。
    rm -f "$OUT-wal" "$OUT-shm"
    ok "完整性 ok · 表数 $TABLES · schema v${SCHEMA}"
    ;;

  postgres|postgresql)
    command -v pg_dump >/dev/null 2>&1 || die "缺少 pg_dump 命令"
    OUT="$BACKUP_DIR/mailang-$STAMP.dump"
    say "备份 PostgreSQL → $(basename "$OUT")"
    # 自定义格式：可用 pg_restore 选择性恢复
    if ! pg_dump --format=custom --no-owner --no-privileges --file="$OUT" "$DSN"; then
      rm -f "$OUT"
      die "pg_dump 失败"
    fi
    ok "pg_dump 完成（自定义格式）"
    ;;

  *) die "不支持的数据库驱动：$DRIVER" ;;
esac

# 加密（可选）
#
# 打包：把数据库与附件目录放进同一个 tar.gz。
#
# 附件在 MAILANG_UPLOAD_DIR 下，不在数据库里。
# 只备份库的话，恢复之后历史消息里的图片全部 404——
# 「备份成功但丢了一半数据」是最难发现的那种失败。
UPLOAD_DIR_ABS=""
case "${MAILANG_UPLOAD_DIR:-./data/uploads}" in
  /*) UPLOAD_DIR_ABS="${MAILANG_UPLOAD_DIR}" ;;
  *)  UPLOAD_DIR_ABS="$ROOT/mailang-server/${MAILANG_UPLOAD_DIR:-./data/uploads}"; UPLOAD_DIR_ABS="${UPLOAD_DIR_ABS#./}" ;;
esac

ARCHIVE_OUT=""
if [ -d "$UPLOAD_DIR_ABS" ]; then
  command -v tar >/dev/null 2>&1 || die "缺少 tar 命令，无法把附件打进备份"
  ARCHIVE_OUT="$BACKUP_DIR/mailang-$STAMP.tar.gz"
  say "打包数据库 + 附件 → $(basename "$ARCHIVE_OUT")"
  # -C 切到临时父目录，让归档里的成员名是 mailang.db 与 uploads/...
  STAGE="$(mktemp -d -t mailang-stage-XXXXXX)"
  cp "$OUT" "$STAGE/mailang.db" || die "复制数据库快照失败"
  # 附件按 uploads/ 前缀放入 staging。
  ln -s "$UPLOAD_DIR_ABS" "$STAGE/uploads" 2>/dev/null || cp -R "$UPLOAD_DIR_ABS" "$STAGE/uploads"
  if ! ( cd "$STAGE" && tar -czf "$ARCHIVE_OUT" mailang.db uploads ); then
    rm -rf "$STAGE"; rm -f "$ARCHIVE_OUT"
    die "打包失败"
  fi
  rm -rf "$STAGE"
  # 单独的 .db 已经进了归档，删掉避免重复占空间。
  rm -f "$OUT" "$OUT-wal" "$OUT-shm"
  OUT="$ARCHIVE_OUT"
  ATTACH_COUNT="$(find "$UPLOAD_DIR_ABS" -type f 2>/dev/null | wc -l | tr -d ' ')"
  ok "已打包（附件 $ATTACH_COUNT 个）"
else
  say "附件目录不存在（$UPLOAD_DIR_ABS），只备份数据库"
fi

# 备份文件里是全部对话明文 + API Key 密文。配了口令就加密。
#
# 加密格式只有一处实现（mailang-server 的 crypt 子命令）——
# 脚本自己用 openssl 重写一遍，两边的分块方式迟早会不一致，
# 然后恢复时就会莫名其妙地失败。
if [ -n "${MAILANG_BACKUP_PASSPHRASE:-}" ]; then
  SERVER_BIN="$ROOT/mailang-server/bin/mailang-server"
  [ -x "$SERVER_BIN" ] || die "找不到 $SERVER_BIN（先执行 make build-server）"
  ENC_OUT="$OUT.enc"
  say "加密备份 → $(basename "$ENC_OUT")"
  if ! "$SERVER_BIN" crypt encrypt "$OUT" "$ENC_OUT"; then
    rm -f "$OUT"
    die "加密失败（明文备份已删除）"
  fi
  # 明文必须删掉——留着等于没加密。
  rm -f "$OUT"
  OUT="$ENC_OUT"
  ok "已加密（明文快照已删除）"
else
  warn "未设置 MAILANG_BACKUP_PASSPHRASE，备份为明文（含全部对话内容）"
fi

# 校验和
CK="$(checksum_tool)"
if [ -n "$CK" ]; then
  ( cd "$BACKUP_DIR" && $CK "$(basename "$OUT")" > "$(basename "$OUT").sha256" )
  ok "已写入 $(basename "$OUT").sha256"
else
  say "未找到 sha256 工具，跳过校验和"
fi

SIZE="$(du -h "$OUT" | awk '{print $1}')"
ok "备份完成：$(basename "$OUT")（${SIZE}）"

# 只保留最近 N 份（同时对应的 .sha256）
if [ "$KEEP" -gt 0 ]; then
  for pattern in "mailang-*.db" "mailang-*.db.enc" "mailang-*.tar.gz" "mailang-*.tar.gz.enc" "mailang-*.dump"; do
    count=$(ls -1 "$BACKUP_DIR"/$pattern 2>/dev/null | wc -l | tr -d ' ')
    [ "$count" -le "$KEEP" ] && continue
    ls -1t "$BACKUP_DIR"/$pattern | tail -n +$((KEEP + 1)) | while read -r old; do
      rm -f "$old" "$old.sha256" "$old-wal" "$old-shm"
      say "清理旧备份 $(basename "$old")（保留最近 ${KEEP} 份）"
    done
  done
fi

printf '%s提示：恢复用 make restore FILE=backups/%s（需先停止服务）%s\n' "$c_dim" "$(basename "$OUT")" "$c_reset"
