#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

usage() {
  cat <<'EOF'
用法:
  ./scripts/release.sh <stable|beta> [选项]

选项:
  --platform <target>   目标平台（默认: darwin/universal，也支持 windows/amd64）
  --upload              构建并自动上传至腾讯云 COS 对应通道目录
  --skip-tests          跳过 go test ./...
  -h, --help            显示帮助

示例:
  ./scripts/release.sh stable
  ./scripts/release.sh stable --upload
  ./scripts/release.sh beta --upload
  ./scripts/release.sh beta --platform windows/amd64 --upload
EOF
}

if [[ $# -lt 1 ]]; then
  usage
  exit 1
fi

CHANNEL="$1"
shift

case "$CHANNEL" in
  stable|beta) ;;
  -h|--help)
    usage
    exit 0
    ;;
  *)
    echo "错误: 未知通道 '$CHANNEL'，仅支持 stable 或 beta" >&2
    usage
    exit 1
    ;;
esac

PLATFORM="darwin/universal"
UPLOAD=0
SKIP_TESTS=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --platform)
      PLATFORM="${2:-}"
      shift 2
      ;;
    --upload)
      UPLOAD=1
      shift
      ;;
    --skip-tests)
      SKIP_TESTS=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "错误: 未知参数 '$1'" >&2
      usage
      exit 1
      ;;
  esac
done

COS_BASE_URL="https://clearspace-1300924605.cos.ap-nanjing.myqcloud.com/releases"
TARGET_PREFIX="releases/${CHANNEL}"
TARGET_URL="${COS_BASE_URL}/${CHANNEL}"

VERSION="$(python3 -c 'import json; print(json.load(open("mygo.json"))["version"].strip())')"
if [[ -z "$VERSION" ]]; then
  echo "错误: mygo.json 缺少 version 字段" >&2
  exit 1
fi

if [[ "$CHANNEL" == "beta" && "$VERSION" != *-* ]]; then
  echo "错误: beta 通道版本号必须包含预发布后缀（例如 0.2.0-beta.1），当前为: $VERSION" >&2
  exit 1
fi

if [[ "$CHANNEL" == "stable" && "$VERSION" == *-* ]]; then
  echo "错误: stable 通道版本号不能包含预发布后缀（当前为: $VERSION），请使用 beta 通道或改为正式版本号" >&2
  exit 1
fi

# 校验 CHANGELOG.md 包含当前版本章节
if [[ -f "CHANGELOG.md" ]]; then
  if ! python3 - "$VERSION" <<'PY'
import re, sys
ver = sys.argv[1]
text = open("CHANGELOG.md", encoding="utf-8").read()
pat = re.compile(r"^##\s+\[?v?" + re.escape(ver) + r"\]?(?:\s|$|-)", re.M)
sys.exit(0 if pat.search(text) else 1)
PY
  then
    echo "错误: CHANGELOG.md 中未找到 '## $VERSION' 章节，请先补充更新日志" >&2
    exit 1
  fi
fi

# 读取 Ed25519 签名私钥
DEFAULT_KEY_FILE="$HOME/Library/Application Support/mygo/update-keys/mygo-update.key"
if [[ -z "${MYGO_UPDATER_PRIVATE_KEY:-}" ]]; then
  if [[ -f "$DEFAULT_KEY_FILE" ]]; then
    # 默认路径是本机所有 mygo 项目共用的：先确认这把私钥属于本应用，免得构建到一半才失败。
    DEFAULT_PUB_FILE="${DEFAULT_KEY_FILE%.key}.pub"
    APP_PUBLIC_KEY="$(python3 -c 'import json; print(json.load(open("mygo.json"))["updates"]["publicKey"])')"
    if [[ -f "$DEFAULT_PUB_FILE" && "$(tr -d '[:space:]' < "$DEFAULT_PUB_FILE")" != "$APP_PUBLIC_KEY" ]]; then
      echo "错误: $DEFAULT_KEY_FILE 不是本应用的签名私钥（其公钥与 mygo.json 的 updates.publicKey 不一致）。" >&2
      echo "      请通过 MYGO_UPDATER_PRIVATE_KEY 传入发布上一版时用的私钥，或运行 ./scripts/publish.sh setup 存入钥匙串。" >&2
      exit 1
    fi
    export MYGO_UPDATER_PRIVATE_KEY="$(cat "$DEFAULT_KEY_FILE")"
  else
    echo "错误: 未设置 MYGO_UPDATER_PRIVATE_KEY，且默认路径不存在: $DEFAULT_KEY_FILE" >&2
    exit 1
  fi
fi

if [[ "$UPLOAD" -eq 1 ]]; then
  if [[ -z "${AWS_ACCESS_KEY_ID:-}" || -z "${AWS_SECRET_ACCESS_KEY:-}" ]]; then
    echo "错误: --upload 需要环境变量 AWS_ACCESS_KEY_ID 和 AWS_SECRET_ACCESS_KEY（clearspace-sync 子用户密钥）" >&2
    exit 1
  fi
fi

if [[ "$SKIP_TESTS" -eq 0 ]]; then
  echo "==> 运行测试 (go test ./...)"
  go test ./...
fi

# 备份 mygo.json，按目标通道临时写入 updates.url 与 updates.s3.prefix，退出时自动恢复
BACKUP_JSON="$(mktemp)"
cp mygo.json "$BACKUP_JSON"
cleanup() {
  cp "$BACKUP_JSON" mygo.json
  rm -f "$BACKUP_JSON"
}
trap cleanup EXIT

python3 - "$TARGET_URL" "$TARGET_PREFIX" <<'PY'
import json, sys
url, prefix = sys.argv[1], sys.argv[2]
with open("mygo.json", "r", encoding="utf-8") as f:
    cfg = json.load(f)
cfg.setdefault("updates", {})["url"] = url
cfg["updates"].setdefault("s3", {})["prefix"] = prefix
with open("mygo.json", "w", encoding="utf-8") as f:
    json.dump(cfg, f, ensure_ascii=False, indent=2)
    f.write("\n")
PY

BUILD_ARGS=(-platform "$PLATFORM")
if [[ "$UPLOAD" -eq 1 ]]; then
  BUILD_ARGS+=(-upload)
fi

echo "==> 构建通道: ${CHANNEL} | 版本: v${VERSION} | 平台: ${PLATFORM}"
echo "==> 发布地址: ${TARGET_URL}"
go tool mygo build "${BUILD_ARGS[@]}"

echo "==> 完成: dist/$(echo "$PLATFORM" | tr '/' '-')"
