#!/usr/bin/env bash
# SiYuan 3.9.0 -> 3.9.1-alpha.12 开发更新脚本
# 用法: bash scripts/dev-apply-update.sh [安装资源目录]
# 也可通过环境变量 SIYUAN_RESOURCES_DIR 指定，默认 /opt/SiYuan/resources
#
# 在仓库 scripts/ 下运行时从 app/update-package 读取构建产物；
# 在解压后的 update-package/ 目录中运行时直接使用同目录构建产物。
#
# 功能:
#   1. 停止正在运行的 SiYuan
#   2. 备份原文件到备份目录 (默认 <资源目录>/.backup-3.9.0)
#   3. 替换内核、主进程、前端构建产物、lute、appearance
#   4. 同步 app/package.json 版本并生成复原脚本
#
# 复原: bash scripts/dev-restore-udpate.sh 或生成的 restore-3.9.0.sh

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

log()  { printf '\033[32m[更新]\033[0m %s\n' "$*"; }
warn() { printf '\033[33m[警告]\033[0m %s\n' "$*"; }
die()  { printf '\033[31m[错误]\033[0m %s\n' "$*" >&2; exit 1; }

if [[ -d "$SCRIPT_DIR/kernel-linux" || -d "$SCRIPT_DIR/electron-dist" ]]; then
    SOURCE_DIR="$SCRIPT_DIR"
else
    SOURCE_DIR="${SOURCE_DIR:-$SCRIPT_DIR/../app/update-package}"
    [[ -d "$SOURCE_DIR" ]] || die "构建产物目录不存在: $SOURCE_DIR"
    SOURCE_DIR="$(cd "$SOURCE_DIR" && pwd)"
fi

TARGET="${1:-${SIYUAN_RESOURCES_DIR:-/opt/SiYuan/resources}}"
BACKUP="$TARGET/.backup-3.9.0"
TARGET_VERSION="3.9.1-alpha.12"
BASE_VERSION="3.9.0"
TIMESTAMP="$(date +%Y%m%d-%H%M%S)"

# 需要替换的项: "源相对路径:目标相对路径"
# 目标路径相对于 $TARGET, 源路径相对于 $SOURCE_DIR
ITEMS=(
    "kernel-linux/SiYuan-Kernel:kernel/SiYuan-Kernel"
    "electron-dist:app/electron-dist"
    "stage/build:stage/build"
    "stage/protyle/js/lute/lute.min.js:stage/protyle/js/lute/lute.min.js"
    "appearance/boot:appearance/boot"
    "appearance/langs:appearance/langs"
    "appearance/icons:appearance/icons"
)

# ---------- 前置检查 ----------
[[ $EUID -eq 0 ]] || die "请用 sudo 运行: sudo bash $0"
[[ -d "$TARGET" ]] || die "安装目录不存在: $TARGET"
[[ -f "$TARGET/kernel/SiYuan-Kernel" ]] || die "目标不是 SiYuan 安装目录 (找不到 kernel/SiYuan-Kernel)"

log "源目录: $SOURCE_DIR"
log "目标目录: $TARGET"

# ---------- 检查源文件 ----------
for item in "${ITEMS[@]}"; do
    src="${item%%:*}"
    [[ -e "$SOURCE_DIR/$src" ]] || die "缺少构建产物: $SOURCE_DIR/$src"
done
log "构建产物完整"

# ---------- 停止 SiYuan ----------
if pgrep -f "$TARGET/kernel/SiYuan-Kernel" > /dev/null 2>&1; then
    log "停止 SiYuan 进程..."
    pkill -f "$TARGET/kernel/SiYuan-Kernel" || true
    for _ in $(seq 1 15); do
        pgrep -f "$TARGET/kernel/SiYuan-Kernel" > /dev/null 2>&1 || break
        sleep 1
    done
    if pgrep -f "$TARGET/kernel/SiYuan-Kernel" > /dev/null 2>&1; then
        warn "进程未退出, 发送 SIGKILL"
        pkill -9 -f "$TARGET/kernel/SiYuan-Kernel" || true
        sleep 2
    fi
    log "SiYuan 已停止"
else
    log "SiYuan 未在运行"
fi

# ---------- 备份 ----------
if [[ -d "$BACKUP" ]]; then
    warn "备份目录已存在: $BACKUP (跳过备份, 保留原有备份)"
else
    log "备份原文件到 $BACKUP ..."
    mkdir -p "$BACKUP"
    for item in "${ITEMS[@]}"; do
        dst="${item##*:}"
        mkdir -p "$BACKUP/$(dirname "$dst")"
        cp -a "$TARGET/$dst" "$BACKUP/$dst"
        log "  备份 $dst"
    done
    # package.json 记录 UI 版本, 一并备份
    mkdir -p "$BACKUP/app"
    cp -a "$TARGET/app/package.json" "$BACKUP/app/package.json"
    log "  备份 app/package.json"
fi

# ---------- 替换 ----------
log "开始替换..."
for item in "${ITEMS[@]}"; do
    src="${item%%:*}"
    dst="${item##*:}"
    # 先删除旧目录/文件再复制, 保证与构建产物完全一致
    rm -rf "$TARGET/$dst"
    mkdir -p "$(dirname "$TARGET/$dst")"
    cp -a "$SOURCE_DIR/$src" "$TARGET/$dst"
    log "  替换 $dst"
done

# 内核可执行权限
chmod 755 "$TARGET/kernel/SiYuan-Kernel"

# 同步 UI 版本号: Electron 主进程 app.getVersion() 读取 app/package.json,
# 与内核版本不一致会触发"版本不一致, 关闭内核重启"逻辑导致窗口不显示
PKG="$TARGET/app/package.json"
CURRENT_VERSION="$(python3 -c "import json, sys; print(json.load(open(sys.argv[1]))['version'])" "$PKG")"
if [[ "$CURRENT_VERSION" != "$TARGET_VERSION" ]]; then
    python3 - "$PKG" "$TARGET_VERSION" << 'PYEOF'
import json, sys
path, version = sys.argv[1], sys.argv[2]
with open(path, encoding="utf-8") as f:
    data = json.load(f)
data["version"] = version
with open(path, "w", encoding="utf-8") as f:
    json.dump(data, f, ensure_ascii=False, indent=2)
PYEOF
    log "UI 版本已更新: $CURRENT_VERSION -> $TARGET_VERSION"
else
    log "UI 版本已是 $TARGET_VERSION"
fi

# ---------- 生成复原脚本 ----------
RESTORE="$BACKUP/restore-3.9.0.sh"
cat > "$RESTORE" << RESTORE_EOF
#!/usr/bin/env bash
# SiYuan 复原脚本: 恢复到 $BASE_VERSION (备份于 $TIMESTAMP)
# 用法: sudo bash $RESTORE
set -euo pipefail

TARGET="$TARGET"
BACKUP="$BACKUP"
BASE_VERSION="$BASE_VERSION"

log()  { printf '\033[32m[复原]\033[0m %s\n' "\$*"; }
die()  { printf '\033[31m[错误]\033[0m %s\n' "\$*" >&2; exit 1; }

[[ \$EUID -eq 0 ]] || die "请用 sudo 运行: sudo bash \$0"
[[ -d "\$BACKUP" ]] || die "备份目录不存在: \$BACKUP"

# 停止 SiYuan
if pgrep -f "\$TARGET/kernel/SiYuan-Kernel" > /dev/null 2>&1; then
    log "停止 SiYuan 进程..."
    pkill -f "\$TARGET/kernel/SiYuan-Kernel" || true
    sleep 3
fi

log "从 \$BACKUP 恢复..."
for item in ${ITEMS[@]}; do
    dst="\${item##*:}"
    [[ -e "\$BACKUP/\$dst" ]] || die "备份缺少 \$dst"
    rm -rf "\$TARGET/\$dst"
    mkdir -p "\$(dirname "\$TARGET/\$dst")"
    cp -a "\$BACKUP/\$dst" "\$TARGET/\$dst"
    log "  恢复 \$dst"
done
if [[ -f "\$BACKUP/app/package.json" ]]; then
    cp -a "\$BACKUP/app/package.json" "\$TARGET/app/package.json"
    log "  恢复 app/package.json"
fi
# 即使备份中没有 package.json，也要把 UI 版本恢复为原版本，避免与内核版本不一致。
python3 - "\$TARGET/app/package.json" "\$BASE_VERSION" << 'PYEOF'
import json, sys
path, version = sys.argv[1], sys.argv[2]
with open(path, encoding="utf-8") as f:
    data = json.load(f)
if data.get("version") != version:
    data["version"] = version
    with open(path, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False, indent=2)
PYEOF
log "  UI 版本已恢复为 \$BASE_VERSION"
chmod 755 "\$TARGET/kernel/SiYuan-Kernel"

log "复原完成, 已恢复到 \$BASE_VERSION"
log "可重新启动 SiYuan"
RESTORE_EOF
chmod 755 "$RESTORE"

log "=========================================="
log "更新完成! 版本: $BASE_VERSION -> $TARGET_VERSION"
log "备份位置: $BACKUP"
log "复原脚本: $RESTORE"
log "如需复原: sudo bash $RESTORE"
log "=========================================="
