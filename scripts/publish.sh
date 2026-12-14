#!/usr/bin/env bash
# 一键发布：取密钥 → 发布前检查 → 测试 → 签名构建 → 上传 COS → 回读校验。
#
# release.sh 只负责「构建（并可选上传）」；本脚本把它前后需要人工做的事接上，
# 让一次发布只需要一条命令，并且在任何东西被上传之前把能发现的问题都发现掉。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

KEYCHAIN_SERVICE="clearspace-release"
SECRET_NAMES=(AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY MYGO_UPDATER_PRIVATE_KEY)
DEFAULT_KEY_DIR="$HOME/Library/Application Support/mygo/update-keys"

usage() {
  cat <<'EOF'
用法:
  ./scripts/publish.sh <stable|beta> [选项]   测试、签名构建、上传 COS 并回读校验
  ./scripts/publish.sh setup                  把发布密钥存入 macOS 钥匙串（只需一次）
  ./scripts/publish.sh doctor [stable|beta]   只做发布前检查，不构建、不上传

选项:
  --platform <target>   目标平台，可重复（默认: darwin/universal）
  --all                 等同于 --platform darwin/universal --platform windows/amd64
  --dry-run             完整走一遍但不上传（不需要 COS 密钥）
  --tag                 上传成功后打 v<version> 标签并推送
  --allow-dirty         允许工作区有未提交改动，或 HEAD 尚未推送
  --force               允许覆盖通道上已发布的同一版本
  --skip-tests          跳过 go test ./...
  -h, --help            显示帮助

密钥来源（按顺序取第一个有值的）:
  1. 环境变量 AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY / MYGO_UPDATER_PRIVATE_KEY
  2. macOS 钥匙串，服务名 clearspace-release（由 setup 写入）
  3. 仅签名私钥: ~/Library/Application Support/mygo/update-keys/mygo-update.key，
     且仅当它与 mygo.json 的 updates.publicKey 是一对时才会使用

示例:
  ./scripts/publish.sh setup
  ./scripts/publish.sh beta
  ./scripts/publish.sh stable --all --tag
  ./scripts/publish.sh beta --dry-run
EOF
}

say()  { printf '==> %s\n' "$*"; }
ok()   { printf '  ✓ %s\n' "$*"; }
warn() { printf '  ! %s\n' "$*" >&2; }
die()  { printf '错误: %s\n' "$*" >&2; exit 1; }

have_keychain() { command -v security >/dev/null 2>&1; }

# 从钥匙串读一个密钥；没有则输出空。
keychain_get() {
  have_keychain || return 0
  security find-generic-password -s "$KEYCHAIN_SERVICE" -a "$1" -w 2>/dev/null || true
}

cfg() { python3 -c 'import json,sys; d=json.load(open("mygo.json")); print(eval(sys.argv[1], {"d": d}))' "$1"; }

# 私钥是 64 字节的 base64，后 32 字节就是公钥：不必构建就能知道它是不是这个应用的。
key_matches_app() {
  MYGO_UPDATER_PRIVATE_KEY="$1" python3 - "$(cfg 'd["updates"]["publicKey"]')" <<'PY'
import base64, os, sys
try:
    raw = base64.b64decode(os.environ["MYGO_UPDATER_PRIVATE_KEY"].strip(), validate=True)
except Exception:
    sys.exit(2)
if len(raw) != 64:
    sys.exit(2)
sys.exit(0 if base64.b64encode(raw[32:]).decode() == sys.argv[1] else 1)
PY
}

cmd_setup() {
  have_keychain || die "未找到 security 命令：setup 仅支持 macOS 钥匙串，其他系统请改用环境变量"
  cat <<EOF
将把以下三项存入登录钥匙串（服务名: $KEYCHAIN_SERVICE）。
输入内容不会回显，也不会写入仓库或 shell 历史；已存在的条目会被覆盖。

  AWS_ACCESS_KEY_ID          clearspace-sync 子用户的 SecretId
  AWS_SECRET_ACCESS_KEY      clearspace-sync 子用户的 SecretKey
  MYGO_UPDATER_PRIVATE_KEY   余白的更新签名私钥（mygo-update.key 的内容，一行 base64）

留空直接回车可跳过某一项。
EOF
  local name value
  for name in "${SECRET_NAMES[@]}"; do
    printf '%s: ' "$name"
    IFS= read -rs value || true
    printf '\n'
    if [[ -z "$value" ]]; then
      warn "已跳过 $name"
      continue
    fi
    if [[ "$name" == MYGO_UPDATER_PRIVATE_KEY ]]; then
      local rc=0
      key_matches_app "$value" || rc=$?
      if [[ $rc -eq 1 ]]; then
        warn "这把私钥与 mygo.json 的 updates.publicKey 不是一对，未保存"
        continue
      elif [[ $rc -ne 0 ]]; then
        warn "这不是 mygo keygen 生成的私钥格式，未保存"
        continue
      fi
    fi
    case "$value" in
      *"'"*|*$'\n'*) warn "$name 含有引号或换行，未保存"; continue ;;
    esac
    # 经标准输入交给 security，密钥不出现在进程参数里。
    printf "add-generic-password -U -s '%s' -a '%s' -w '%s'\n" "$KEYCHAIN_SERVICE" "$name" "$value" \
      | security -i >/dev/null 2>&1 || die "写入钥匙串失败: $name"
    [[ "$(keychain_get "$name")" == "$value" ]] || die "写入钥匙串后读不回来: $name"
    ok "已保存 $name"
  done
  value=""
  say "完成。之后直接运行 ./scripts/publish.sh <stable|beta> 即可。"
}

# load_secrets <need_upload:0|1> —— 把密钥放进环境变量，并在动手前确认私钥是对的。
load_secrets() {
  local need_upload="$1" name value source
  for name in "${SECRET_NAMES[@]}"; do
    if [[ "$name" != MYGO_UPDATER_PRIVATE_KEY && "$need_upload" -eq 0 ]]; then
      continue
    fi
    source="环境变量"
    value="${!name:-}"
    if [[ -z "$value" ]]; then
      value="$(keychain_get "$name")"
      source="钥匙串"
    fi
    if [[ -z "$value" && "$name" == MYGO_UPDATER_PRIVATE_KEY && -f "$DEFAULT_KEY_DIR/mygo-update.key" ]]; then
      value="$(cat "$DEFAULT_KEY_DIR/mygo-update.key")"
      source="$DEFAULT_KEY_DIR/mygo-update.key"
    fi
    if [[ -z "$value" ]]; then
      PROBLEMS+=("缺少 $name：运行 ./scripts/publish.sh setup 存入钥匙串，或导出同名环境变量")
      continue
    fi
    if [[ "$name" == MYGO_UPDATER_PRIVATE_KEY ]]; then
      local rc=0
      key_matches_app "$value" || rc=$?
      if [[ $rc -eq 1 ]]; then
        PROBLEMS+=("签名私钥（来自$source）与 mygo.json 的 updates.publicKey 不是一对；用它签出的更新会被已安装的客户端拒绝。请换成发布上一版时用的那把私钥")
        continue
      elif [[ $rc -ne 0 ]]; then
        PROBLEMS+=("签名私钥（来自$source）不是 mygo keygen 生成的格式")
        continue
      fi
    fi
    export "$name=$value"
    ok "$name ← $source"
  done
  value=""
}

# published_version <channel> <platform-slug> —— 通道上现有的版本；没有清单则为空。
published_version() {
  local url="$(cfg 'd["updates"]["url"].rsplit("/", 1)[0]')/$1/update-$2.json"
  curl -fsS -m 20 "$url" 2>/dev/null \
    | python3 -c 'import json,sys; print(json.load(sys.stdin).get("version",""))' 2>/dev/null || true
}

# version_cmp a b —— 输出 -1 / 0 / 1；预发布版本低于同号正式版。
version_cmp() {
  python3 - "$1" "$2" <<'PY'
import re, sys
def key(v):
    core, _, pre = v.partition("-")
    nums = [int(x) for x in re.findall(r"\d+", core)][:3]
    nums += [0] * (3 - len(nums))
    pre_key = [(0, int(p)) if p.isdigit() else (1, p) for p in pre.split(".")] if pre else []
    return (nums, 0 if pre else 1, pre_key)
a, b = key(sys.argv[1]), key(sys.argv[2])
print((a > b) - (a < b))
PY
}

preflight() {
  local channel="$1" need_upload="$2"
  PROBLEMS=()

  say "版本与更新日志"
  VERSION="$(cfg 'd["version"].strip()')"
  [[ -n "$VERSION" ]] || die "mygo.json 缺少 version"
  if [[ "$channel" == beta && "$VERSION" != *-* ]]; then
    PROBLEMS+=("beta 通道的版本号必须带预发布后缀（如 0.2.0-beta.1），当前为 $VERSION")
  elif [[ "$channel" == stable && "$VERSION" == *-* ]]; then
    PROBLEMS+=("stable 通道的版本号不能带预发布后缀，当前为 $VERSION")
  else
    ok "v$VERSION → $channel"
  fi
  if python3 - "$VERSION" <<'PY'
import re, sys
text = open("CHANGELOG.md", encoding="utf-8").read()
sys.exit(0 if re.search(r"^##\s+\[?v?" + re.escape(sys.argv[1]) + r"\]?(?:\s|$|-)", text, re.M) else 1)
PY
  then ok "CHANGELOG.md 有 ## $VERSION 章节"
  else PROBLEMS+=("CHANGELOG.md 中没有 '## $VERSION' 章节")
  fi

  say "代码状态"
  if [[ -n "$(git status --porcelain)" ]]; then
    if [[ "$ALLOW_DIRTY" -eq 1 ]]; then warn "工作区有未提交改动（--allow-dirty）"
    else PROBLEMS+=("工作区有未提交改动：发出去的包应当能对上一个提交（确有需要可加 --allow-dirty）")
    fi
  else
    ok "工作区干净 @ $(git rev-parse --short HEAD)"
  fi
  local upstream
  upstream="$(git rev-parse --abbrev-ref --symbolic-full-name '@{u}' 2>/dev/null || true)"
  if [[ -z "$upstream" ]]; then
    [[ "$ALLOW_DIRTY" -eq 1 ]] || PROBLEMS+=("当前分支没有上游分支，无法确认提交已推送（可加 --allow-dirty）")
  else
    git fetch --quiet "${upstream%%/*}" 2>/dev/null || warn "git fetch 失败，按本地记录的远端状态判断"
    if [[ "$(git rev-parse HEAD)" != "$(git rev-parse "$upstream")" ]]; then
      if [[ "$ALLOW_DIRTY" -eq 1 ]]; then warn "HEAD 与 $upstream 不一致（--allow-dirty）"
      else PROBLEMS+=("HEAD 与 $upstream 不一致：请先推送或拉取（可加 --allow-dirty）")
      fi
    else
      ok "已与 $upstream 同步"
    fi
  fi

  say "通道上的现有版本"
  local p slug current cmp
  for p in "${PLATFORMS[@]}"; do
    slug="${p//\//-}"
    current="$(published_version "$channel" "$slug")"
    if [[ -z "$current" ]]; then
      ok "$slug: 尚未发布过"
      continue
    fi
    cmp="$(version_cmp "$VERSION" "$current")"
    if [[ "$cmp" -gt 0 ]]; then
      ok "$slug: v$current → v$VERSION"
    elif [[ "$FORCE" -eq 1 ]]; then
      warn "$slug: 通道上已是 v$current，将被覆盖（--force）"
    elif [[ "$cmp" -eq 0 ]]; then
      PROBLEMS+=("$slug: v$VERSION 已经发布在 $channel 通道。请提升版本号；确需覆盖可加 --force")
    else
      PROBLEMS+=("$slug: $channel 通道上已是更新的 v$current，v$VERSION 发上去客户端也不会更新")
    fi
  done

  say "密钥"
  load_secrets "$need_upload"

  if [[ ${#PROBLEMS[@]} -gt 0 ]]; then
    printf '\n发布前检查未通过，尚未构建或上传任何东西:\n' >&2
    local msg
    for msg in "${PROBLEMS[@]}"; do printf '  ✗ %s\n' "$msg" >&2; done
    return 1
  fi
}

# verify_published <channel> <platform-slug> —— 回读清单，确认版本对得上且归档下载得到。
verify_published() {
  local channel="$1" slug="$2" base manifest
  base="$(cfg 'd["updates"]["url"].rsplit("/", 1)[0]')/$channel"
  manifest="$(curl -fsS -m 30 "$base/update-$slug.json")" || die "$slug: 读不到已上传的更新清单 $base/update-$slug.json"
  local got url
  got="$(printf '%s' "$manifest" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("version",""))')"
  [[ "$got" == "$VERSION" ]] || die "$slug: 清单版本是 v$got，期望 v$VERSION"
  url="$(printf '%s' "$manifest" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("url",""))')"
  if [[ -n "$url" ]]; then
    curl -fsSI -m 30 "$url" >/dev/null || die "$slug: 清单指向的更新归档下载不到: $url"
  fi
  ok "$slug: v$got 已在线，更新归档可下载"
}

main() {
  [[ $# -ge 1 ]] || { usage; exit 1; }
  local command="$1"
  shift
  case "$command" in
    -h|--help) usage; exit 0 ;;
    setup) cmd_setup; exit 0 ;;
    stable|beta|doctor) ;;
    *) usage >&2; die "未知命令 '$command'" ;;
  esac

  PLATFORMS=()
  DRY_RUN=0 TAG=0 ALLOW_DIRTY=0 FORCE=0 SKIP_TESTS=0
  local channel="$command"
  if [[ "$command" == doctor ]]; then
    channel=""
    if [[ "${1:-}" == stable || "${1:-}" == beta ]]; then channel="$1"; shift; fi
  fi
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --platform) [[ -n "${2:-}" ]] || die "--platform 需要一个值"; PLATFORMS+=("$2"); shift 2 ;;
      --all) PLATFORMS+=(darwin/universal windows/amd64); shift ;;
      --dry-run) DRY_RUN=1; shift ;;
      --tag) TAG=1; shift ;;
      --allow-dirty) ALLOW_DIRTY=1; shift ;;
      --force) FORCE=1; shift ;;
      --skip-tests) SKIP_TESTS=1; shift ;;
      -h|--help) usage; exit 0 ;;
      *) usage >&2; die "未知参数 '$1'" ;;
    esac
  done
  [[ ${#PLATFORMS[@]} -gt 0 ]] || PLATFORMS=(darwin/universal)

  if [[ -z "$channel" ]]; then
    # doctor 不带通道时，按版本号自己判断。
    [[ "$(cfg 'd["version"]')" == *-* ]] && channel=beta || channel=stable
  fi

  local need_upload=1
  [[ "$DRY_RUN" -eq 1 ]] && need_upload=0

  preflight "$channel" "$need_upload" || exit 1
  if [[ "$command" == doctor ]]; then
    printf '\n'; say "检查通过：可以发布 v$VERSION 到 $channel（${PLATFORMS[*]}）"
    exit 0
  fi

  local p args first=1
  for p in "${PLATFORMS[@]}"; do
    args=("$channel" --platform "$p")
    [[ "$DRY_RUN" -eq 1 ]] || args+=(--upload)
    # 测试只需要跑一次。
    [[ "$SKIP_TESTS" -eq 1 || "$first" -eq 0 ]] && args+=(--skip-tests)
    first=0
    printf '\n'
    ./scripts/release.sh "${args[@]}"
  done

  printf '\n'
  if [[ "$DRY_RUN" -eq 1 ]]; then
    say "演练完成：v$VERSION 已在本地签名构建，未上传任何东西"
    exit 0
  fi

  say "回读校验"
  for p in "${PLATFORMS[@]}"; do verify_published "$channel" "${p//\//-}"; done

  if [[ "$TAG" -eq 1 ]]; then
    say "打标签 v$VERSION"
    if git rev-parse -q --verify "refs/tags/v$VERSION" >/dev/null; then
      warn "标签 v$VERSION 已存在，跳过"
    else
      git tag -a "v$VERSION" -m "v$VERSION"
      git push origin "refs/tags/v$VERSION"
      ok "已推送 v$VERSION"
    fi
  fi

  printf '\n'; say "已发布 v$VERSION 到 $channel（${PLATFORMS[*]}）"
}

# 被 source 时只提供函数，便于单独测试。
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
