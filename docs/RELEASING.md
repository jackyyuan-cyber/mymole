# 发布与软件更新指南

本文档说明如何管理**正式版（stable）**与**测试版（beta）**双通道发布、维护 `CHANGELOG.md`、签名构建并上传至腾讯云 COS，以及在发版前本地验证自更新。

---

## 一、COS 通道结构与权限安全

### 1. 双通道目录结构

[mygo.json](../mygo.json) 默认指向正式版通道，腾讯云 COS 桶 `clearspace-1300924605`（`ap-nanjing`）按目录隔离两个通道，共用同一对 Ed25519 密钥：

| 通道 | COS 前缀 (`s3.prefix`) | 更新地址 (`updates.url`) | 版本号规范 |
| --- | --- | --- | --- |
| **正式版 (`stable`)** | `releases/stable` | `https://clearspace-1300924605.cos.ap-nanjing.myqcloud.com/releases/stable` | `0.1.0`、`0.2.0`、`1.0.0` |
| **测试版 (`beta`)** | `releases/beta` | `https://clearspace-1300924605.cos.ap-nanjing.myqcloud.com/releases/beta` | `0.2.0-beta.1`、`0.2.0-rc.1` |

客户端的更新环境与通道由**构建包本身**决定，设置页只展示当前版本、检查更新与自动更新开关：
- **正式版包**（`./scripts/release.sh stable` 构建）：内置地址指向 `releases/stable`，仅检查正式版更新。
- **测试版包**（`./scripts/release.sh beta` 构建）：内置地址指向 `releases/beta`，并在设置页版本号旁显示 `测试版` 标记。
- **本地联调覆盖**：仅在开发/测试验证时可通过环境变量 `CLEARSPACE_UPDATE_URL` 临时指定本地或测试环境更新源，无需改动代码或设置界面。

### 2. 安全提醒：COS 桶权限配置

> **切勿将存储桶保持为「公有读写」**——公有读写允许任意匿名用户覆盖、删除你的安装包，或上传垃圾文件导致存储与流量费用异常。

建议任选其一（推荐方案 A）：
- **方案 A（最安全）：私有读写 + Bucket Policy 仅对 `releases/*` 开放匿名 `GetObject`**，其余目录保持私有：
  ```json
  {
    "Statement": [
      {
        "Principal": { "qcs": ["qcs::cam::anyone:anyone"] },
        "Effect": "allow",
        "Action": ["name/cos:GetObject"],
        "Resource": ["qcs::cos:ap-nanjing:uid/1300924605:clearspace-1300924605/releases/*"]
      }
    ],
    "version": "2.0"
  }
  ```
- **方案 B（最省事）：公有读、私有写**（匿名只能下载，上传与删除仍需 CAM 子用户 `clearspace-sync` 密钥签名）。

### 3. 签名私钥说明

- 私钥位于本机：`~/Library/Application Support/mygo/update-keys/mygo-update.key`
- **切勿将私钥或 COS `SecretId` / `SecretKey` 提交到代码仓库**，请通过环境变量注入或存入密码管理器 / CI Secret。
- 已安装客户端强制校验 `updates.publicKey` 对应的 Ed25519 签名，私钥丢失后旧版用户将无法自动更新。

---

## 二、如何更新 `CHANGELOG.md`

`mygo build` 会自动读取项目根目录的 [CHANGELOG.md](../CHANGELOG.md)，将当前 `version` 对应的章节写入 `update-*.json` 的 `notes` 字段，并在客户端更新弹窗中以 Markdown 渲染。

### 书写规则

1. **必须以二级标题 `## ` 开头**，第一个词与 `mygo.json` 的 `version` 完全一致（支持 `## 0.2.0`、`## 0.2.0-beta.1 - 2026-12-05`、`## [0.2.0]`）。
2. **新版本写在最上方**，两个 `## ` 之间的全部内容即为该版本的更新说明。
3. 支持标准 Markdown（列表、加粗、行内代码、链接）。
4. 若缺少对应版本章节，`scripts/release.sh` 与 `mygo build` 都会提前报错中止。

### 示例

```markdown
# Changelog

## 0.2.0 - 2026-12-10

- 磁盘分析支持自定义排除目录
- 修复部分应用图标读取失败的问题

## 0.2.0-beta.1 - 2026-12-03

- 新增测试版与正式版双通道切换
- 优化深度清理扫描速度

## 0.1.0

- 初始版本发布
```

---

## 三、标准发版流程（推荐使用脚本）

项目提供 [scripts/release.sh](../scripts/release.sh)，会自动校验版本号与通道是否匹配、校验 `CHANGELOG.md`、运行测试、按通道配置 COS 前缀并在构建结束后自动恢复 `mygo.json`。

### 准备环境变量（上传 COS 时需要）

```sh
export AWS_ACCESS_KEY_ID="<clearspace-sync 的 SecretId>"
export AWS_SECRET_ACCESS_KEY="<clearspace-sync 的 SecretKey>"
```

> 签名私钥默认自动读取 `~/Library/Application Support/mygo/update-keys/mygo-update.key`，也可用 `MYGO_UPDATER_PRIVATE_KEY` 覆盖。

### 发布测试版（Beta）

1. 将 [mygo.json](../mygo.json) 的 `version` 改为测试版本号（必须带预发布后缀，如 `"0.2.0-beta.1"`）。
2. 在 [CHANGELOG.md](../CHANGELOG.md) 顶部添加 `## 0.2.0-beta.1` 章节。
3. 执行构建并上传到 `releases/beta`：

```sh
# 仅本地签名构建（不上传）
./scripts/release.sh beta

# 签名构建并上传至 COS releases/beta
./scripts/release.sh beta --upload

# Windows 版本
./scripts/release.sh beta --platform windows/amd64 --upload
```

### 发布正式版（Release / Stable）

1. 将 [mygo.json](../mygo.json) 的 `version` 改为正式版本号（不含 `-` 后缀，如 `"0.2.0"`）。
2. 在 [CHANGELOG.md](../CHANGELOG.md) 顶部添加 `## 0.2.0` 章节。
3. 执行构建并上传到 `releases/stable`：

```sh
# 仅本地签名构建（不上传）
./scripts/release.sh stable

# 签名构建并上传至 COS releases/stable
./scripts/release.sh stable --upload

# Windows 版本
./scripts/release.sh stable --platform windows/amd64 --upload
```

### 构建产物说明（以 macOS 为例）

`dist/darwin-universal/` 会生成：

| 文件 | 作用 |
| --- | --- |
| `余白.app` | 签名后的 macOS 应用包 |
| `clearspace-<version>.dmg` | 首次下载用的安装包 |
| `clearspace-<version>-darwin-universal.tar.gz` | 全量自动更新归档 |
| `clearspace-<old>-to-<new>-darwin-universal.delta` | 增量补丁（若 COS 对应通道已有旧版清单，自动为最近 3 个版本生成） |
| `update-darwin-universal.json` | 更新清单（含版本、日志、大小、URL 与 Ed25519 签名，`Cache-Control: no-cache`） |
| `dist/SHA256SUMS` | 全平台校验和 |

---

## 四、发版前本地验证自更新

1. 将当前 `0.1.0` 的 `dist/darwin-universal/余白.app` 复制到 `/Applications/余白.app`（必须位于可写路径，不能在 `go run` 下）。
2. 将 `mygo.json` 的 `version` 临时改为 `0.2.0-beta.1`，在 `CHANGELOG.md` 顶部补充 `## 0.2.0-beta.1`，执行 `./scripts/release.sh beta`。
3. 在 `dist/darwin-universal/` 启动本地静态服务：
   ```sh
   python3 -m http.server 8787 -d dist/darwin-universal
   ```
4. 将 `dist/darwin-universal/update-darwin-universal.json` 里的 `"url"` 临时改为 `http://127.0.0.1:8787/clearspace-0.2.0-beta.1-darwin-universal.tar.gz`。
5. 通过环境变量指向本地更新源启动应用：
   ```sh
   CLEARSPACE_UPDATE_URL=http://127.0.0.1:8787 /Applications/余白.app/Contents/MacOS/clearspace
   ```
6. 进入「设置 → 软件更新」点击「检查更新」，即可验证弹窗、下载、Ed25519 验签、替换与重启全流程。
