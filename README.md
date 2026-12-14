# 余白 Clearspace

macOS 原生系统清理与维护客户端，界面由 [mygo](https://github.com/egoist/mygo) 的 Go 原生 macOS 26 液态玻璃 UI 绘制。底层引擎以纯 Go 完整对齐 [tw93/Mole](https://github.com/tw93/Mole) CLI 的全部核心功能，无需预装 Mole CLI，可独立单包运行。

## 功能总览

| 模块 | 对齐 Mole CLI | 核心能力 |
| --- | --- | --- |
| **深度清理** (`⌘1`) | `mo clean` | 覆盖 8 大分类（应用缓存、浏览器缓存、开发工具缓存、应用日志、诊断报告、已卸载应用残留、废纸篓与 `.DS_Store`、系统级缓存与 Time Machine 本地快照）；运行中浏览器保护、自定义保留天数、确认后永久清理 |
| **应用卸载** (`⌘2`) | `mo uninstall` | 扫描 `/Applications` 与 `~/Applications`，精准定位关联缓存/日志/启动项与个人数据，默认保护个人设置与多副本共享数据；默认移入废纸篓，确认弹窗支持勾选永久删除 |
| **构建产物** (`⌘3`) | `mo purge` | 扫描开发目录中的 `node_modules`、`target`、`.build`、`dist`、`.venv`、`Pods` 等可重建目录；7 天内活跃产物默认不勾选，自动保护嵌套 Git 仓库与密钥文件 |
| **安装包清理** (`⌘4`) | `mo installer` | 扫描下载、桌面、文稿、iCloud、邮件及 Telegram 中的 `.dmg`、`.pkg`、`.mpkg`、`.iso`、`.xip` 及包含 `.app`/`.pkg` 的压缩安装包 |
| **AI 助手** | — | 把 Claude Code、Claude 桌面端、Codex、Cursor、Gemini CLI、Copilot CLI、opencode 留下的文件按会话记录、日志、缓存、快照与备份、生成内容、运行数据六类分开展示；日志与缓存默认勾选并直接删除，会话等个人数据默认不勾选、清理时移入废纸篓；近 24 小时内有改动的文件始终保留，数据库与运行时仅展示占用 |
| **磁盘分析** (`⌘5`) | `mo analyze` | 一次性全盘并发扫描与硬链接去重，采用 Squarified Treemap 空间矩形树图可视化分布，支持逐层下钻、列表/大文件切换与安全清理 |
| **系统优化** (`⌘6`) | `mo optimize` | 有界系统维护任务：DNS 刷新、QuickLook 缩略图、LaunchServices 重建、图标/字体缓存、内存释放、SQLite VACUUM（自动跳过运行中应用）、本地快照清理与推出挂载映像 |
| **启动项管理** (`⌘0`) | Mole for Mac Startup | 集中管理登录项、用户/系统 LaunchAgents、LaunchDaemons 与 SMAppService 后台托管项；自动标记目标程序已缺失的残留启动项，支持一键开关、停止后移入废纸篓及跳转系统登录项设置（绝不触碰 `/System/Library`） |
| **应用瘦身** (`⌘7`) | `mo slim` | 仅在 Apple Silicon 上启用：扫描 Developer ID 签名的 Universal 通用应用，克隆后移除 `x86_64` 代码并严格执行 `codesign --verify --deep --strict`，校验通过后替换并将原应用移入废纸篓 |
| **系统状态** (`⌘8`) | `mo status` | 实时健康评分（0–100）、CPU / 内存 / Swap / 磁盘 / 网络吞吐 / 电池循环、高占用进程 Top 8、高 CPU 告警及只读僵尸进程诊断 |
| **规则与白名单** (`⌘9`) | `--whitelist` | 应用内可视化开关与增删 `~/.config/mole/whitelist` 与 `~/.config/mole/purge_paths`，与 Mole CLI 配置完全互通 |
| **操作记录** | `mo history` | 结构化保存在 `~/Library/Application Support/Clearspace/history.json`，并同步追加日志到 `~/Library/Logs/mole/operations.log` |

## 使用

打开 `dist/darwin-universal/余白.app`，或从同目录的 DMG 安装。支持 Apple Silicon 和 Intel Mac。

## 从源码运行

在 macOS 上使用 Go 1.27.3 或更高版本。依赖与 mygo CLI 版本由 `go.mod` 固定。

```sh
go run .
go test ./...
go tool mygo build -platform darwin/universal
go tool mygo build -platform windows/amd64 -skip-installer
```

构建产物分别位于 `dist/darwin-universal/` 与 `dist/windows-amd64/`。

应用图标 `resources/icon.png` 由 `go run ./scripts/genicon` 生成，改图标改生成器即可；`-sheet <文件>` 会输出各方案的对比图。

## 签名发布与自动更新

应用已集成 `mygo/plugins/updater/native`（原生 UI 更新窗口 + Ed25519 签名校验 + 增量更新）。发布只需一条命令：`./scripts/publish.sh <stable|beta>`。详细发布配置、`CHANGELOG.md` 写法与本地联调步骤见 [发布与软件更新指南](docs/RELEASING.md)。

## 上游源码

清理规则来源及改动见 [第三方说明](third_party/NOTICE.md)。本项目采用 [GPL-3.0](LICENSE)。[Mole](https://github.com/tw93/Mole) · [mygo](https://github.com/egoist/mygo)
