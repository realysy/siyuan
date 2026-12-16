#!/usr/bin/env bash
# SiYuan 复原脚本: 从备份恢复到 3.9.0
# 用法: bash scripts/dev-restore-3.9.0.sh [安装资源目录] [备份目录]
# 默认安装资源目录为 /opt/SiYuan/resources，备份目录为 <资源目录>/.backup-3.9.0
set -euo pipefail

TARGET="${1:-${SIYUAN_RESOURCES_DIR:-/opt/SiYuan/resources}}"
BACKUP="${2:-$TARGET/.backup-3.9.0}"
BASE_VERSION="3.9.0"

log()  { printf '\033[32m[复原]\033[0m %s\n' "$*"; }
die()  { printf '\033[31m[错误]\033[0m %s\n' "$*" >&2; exit 1; }

[[ $EUID -eq 0 ]] || die "请用 sudo 运行: sudo bash $0"
[[ -d "$BACKUP" ]] || die "备份目录不存在: $BACKUP"

ITEMS=(
    "kernel/SiYuan-Kernel"
    "app/electron-dist"
    "stage/build"
    "stage/protyle/js/lute/lute.min.js"
    "appearance/boot"
    "appearance/langs"
    "appearance/icons"
)

# 停止 SiYuan
if pgrep -f "$TARGET/kernel/SiYuan-Kernel" > /dev/null 2>&1; then
    log "停止 SiYuan 进程..."
    pkill -f "$TARGET/kernel/SiYuan-Kernel" || true
    sleep 3
fi

log "从 $BACKUP 恢复..."
for dst in "${ITEMS[@]}"; do
    [[ -e "$BACKUP/$dst" ]] || die "备份缺少 $dst"
    rm -rf "$TARGET/$dst"
    mkdir -p "$(dirname "$TARGET/$dst")"
    cp -a "$BACKUP/$dst" "$TARGET/$dst"
    log "  恢复 $dst"
done
if [[ -f "$BACKUP/app/package.json" ]]; then
    cp -a "$BACKUP/app/package.json" "$TARGET/app/package.json"
    log "  恢复 app/package.json"
fi
# 即使备份中没有 package.json，也要把 UI 版本恢复为原版本，避免与内核版本不一致。
python3 - "$TARGET/app/package.json" "$BASE_VERSION" << 'PYEOF'
import json, sys
path, version = sys.argv[1], sys.argv[2]
with open(path, encoding="utf-8") as f:
    data = json.load(f)
if data.get("version") != version:
    data["version"] = version
    with open(path, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False, indent=2)
PYEOF
log "  UI 版本已恢复为 $BASE_VERSION"
chmod 755 "$TARGET/kernel/SiYuan-Kernel"

log "复原完成, 已恢复到 $BASE_VERSION"
log "可重新启动 SiYuan"
