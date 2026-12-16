#!/usr/bin/env bash
# SiYuan 复原脚本: 从备份恢复到指定版本
# 用法: bash scripts/dev-restore-udpate.sh [安装资源目录] [备份目录]
# 默认安装资源目录为 /opt/SiYuan/resources；未传入备份目录时，在安装资源目录下查找
# .backup-<版本号> 备份目录，默认选择最新版本，并提示确认或输入其他版本号切换。
set -euo pipefail

TARGET="${1:-${SIYUAN_RESOURCES_DIR:-/opt/SiYuan/resources}}"
BACKUP="${2:-}"

log()  { printf '\033[32m[复原]\033[0m %s\n' "$*"; }
warn() { printf '\033[33m[警告]\033[0m %s\n' "$*"; }
die()  { printf '\033[31m[错误]\033[0m %s\n' "$*" >&2; exit 1; }

[[ $EUID -eq 0 ]] || die "请用 sudo 运行: sudo bash $0"
[[ -d "$TARGET" ]] || die "安装目录不存在: $TARGET"

ITEMS=(
    "kernel/SiYuan-Kernel"
    "app/electron-dist"
    "stage/build"
    "stage/protyle/js/lute/lute.min.js"
    "appearance/boot"
    "appearance/langs"
    "appearance/icons"
)

RESTORE_VERSION=""
if [[ -n "$BACKUP" ]]; then
    [[ -d "$BACKUP" ]] || die "备份目录不存在: $BACKUP"
    backup_name="$(basename "$BACKUP")"
    if [[ "$backup_name" == .backup-* ]]; then
        RESTORE_VERSION="${backup_name#.backup-}"
    elif [[ -f "$BACKUP/app/package.json" ]]; then
        RESTORE_VERSION="$(python3 -c "import json, sys; print(json.load(open(sys.argv[1], encoding='utf-8')).get('version', ''))" "$BACKUP/app/package.json")"
    fi
    if [[ -z "$RESTORE_VERSION" ]]; then
        warn "无法从备份目录确定版本号，将跳过 app/package.json 版本恢复"
    fi
else
    shopt -s nullglob
    backup_dirs=("$TARGET"/.backup-*)
    shopt -u nullglob

    versions=()
    for dir in "${backup_dirs[@]}"; do
        [[ -d "$dir" ]] || continue
        name="$(basename "$dir")"
        versions+=("${name#.backup-}")
    done
    [[ ${#versions[@]} -gt 0 ]] || die "未找到可恢复的备份目录: $TARGET/.backup-*"

    mapfile -t versions < <(printf '%s\n' "${versions[@]}" | sort -V)
    latest="${versions[${#versions[@]}-1]}"
    RESTORE_VERSION="$latest"
    BACKUP="$TARGET/.backup-$latest"

    log "检测到以下可恢复版本:"
    for version in "${versions[@]}"; do
        if [[ "$version" == "$latest" ]]; then
            printf '  - %s (%s/.backup-%s) [最新]\n' "$version" "$TARGET" "$version"
        else
            printf '  - %s (%s/.backup-%s)\n' "$version" "$TARGET" "$version"
        fi
    done

    while true; do
        printf '默认恢复最新版本 %s。确认请直接回车或输入 y/确定，输入其他版本号切换，输入 q 取消: ' "$RESTORE_VERSION"
        IFS= read -r reply || die "无法读取输入"
        reply="${reply#"${reply%%[![:space:]]*}"}"
        reply="${reply%"${reply##*[![:space:]]}"}"
        case "$reply" in
            ""|y|Y|yes|YES|确定|确认)
                break
                ;;
            q|Q|n|N|取消)
                log "已取消恢复"
                exit 0
                ;;
        esac
        candidate="${reply#v}"
        candidate="${candidate#.backup-}"
        found=""
        for version in "${versions[@]}"; do
            if [[ "$version" == "$candidate" ]]; then
                found="$version"
                break
            fi
        done
        if [[ -n "$found" ]]; then
            RESTORE_VERSION="$found"
            BACKUP="$TARGET/.backup-$found"
            break
        fi
        warn "未找到备份版本: $reply，请重新输入"
    done
fi

log "恢复目标: $TARGET"
log "使用备份: $BACKUP"
log "恢复版本: ${RESTORE_VERSION:-未知}"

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
if [[ -n "$RESTORE_VERSION" ]]; then
    # 即使备份中没有 package.json，也要把 UI 版本恢复为备份版本，避免与内核版本不一致。
    python3 - "$TARGET/app/package.json" "$RESTORE_VERSION" << 'PYEOF'
import json, sys
path, version = sys.argv[1], sys.argv[2]
with open(path, encoding="utf-8") as f:
    data = json.load(f)
if data.get("version") != version:
    data["version"] = version
    with open(path, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False, indent=2)
PYEOF
    log "  UI 版本已恢复为 $RESTORE_VERSION"
else
    warn "未修改 app/package.json 版本"
fi
chmod 755 "$TARGET/kernel/SiYuan-Kernel"

log "复原完成, 已恢复到 ${RESTORE_VERSION:-原备份版本}"
log "可重新启动 SiYuan"
