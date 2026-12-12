# 上游来源

余白的清理目录、保留期限和路径复核逻辑源于 [tw93/Mole](https://github.com/tw93/Mole/tree/4e53fe4826744c0852e8acdc37f6435818ecb8d0)。引用版本为 `4e53fe4826744c0852e8acdc37f6435818ecb8d0`，作者为 Tw93 及 Mole 贡献者，许可证见项目根目录的 `LICENSE`（GPL-3.0）。

- `internal/cleaner/rules.go` 将 `lib/clean/app_caches.sh`、`lib/clean/dev.sh` 和 `lib/clean/user.sh` 中部分用户级路径规则移植到 Go，并缩小了扫描范围。
- `internal/cleaner/engine.go` 采用 `lib/clean/user.sh` 的物理路径和文件身份复核思路。七天保留期参考 `lib/core/base.sh`，在本应用中用于全部分类。
- `internal/units/bytes.go` 摘自 `internal/units/bytes.go` 的 `BytesSI` 实现。
- `internal/cleaner/protection_darwin.go` 移植了 `lib/core/base.sh` 与 `lib/core/app_protection.sh` 的用户保护名单规则，使用 macOS 的 `fnmatch` 匹配路径。

原生界面使用 [egoist/mygo v0.10.0](https://github.com/egoist/mygo/tree/v0.10.0)，其 MIT 许可证附于 `mygo-LICENSE`。余白是独立客户端。
