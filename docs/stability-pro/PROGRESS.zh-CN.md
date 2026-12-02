# 安卓项目日志与交接

## 2026-12-02 机场出口跟随与拨号重试

| 接手位置 | 当前内容 |
| --- | --- |
| 同机继续开发 | 打开 `D:\Codex\Projects\flclash-urltest-pro-096`，当前检出 `codex/latency-quality-096`。本次交接时该目录保留了工作中的修改。两个 Codex 使用同一目录即可看到相同文件。 |
| 云端恢复开发 | 从[开发快照 c969e2d](https://github.com/beiming183-cloud/Flclash-urltest-pro/commit/c969e2dbd764d3a3e2d6d388d05fc7421bc4a671)继续，分支为 [handoff/android-relay-20261202](https://github.com/beiming183-cloud/Flclash-urltest-pro/tree/handoff/android-relay-20261202)，构建号 `2026120201`。 |
| 最近发布的安装包 | [11 月 21 日安卓预发布版 mobile-android-2026112101](https://github.com/beiming183-cloud/Flclash-urltest-pro/releases/tag/mobile-android-2026112101)。12 月 2 日快照仍在开发。 |

**本轮行为。** 自动模式优先尝试已验证住宅链路使用的机场前置。普通机场组的 TCP 新连接首次拨号失败后，可在请求时限内尝试备用，每个请求最多尝试三个节点。手动固定时只拨选中的节点。首页增加跟随来源、自动或手动状态和所选节点的显示。

**已验证。** 补上相同开始时间的拨号结果乱序用例。两个结果开始时间相同时保留失败冷却，开始时间更晚的成功拨号仍可恢复节点。重试及时间相同的两项用例连续运行 20 次通过。Windows 本地用 `CGO_ENABLED=0` 运行以下四个 Go 包通过。前一轮 Flutter 协议与组件测试日志记录 144 项通过。

```sh
# 从 core/Clash.Meta 运行
go test -count=1 ./adapter/outboundgroup ./adapter ./component/stability ./tunnel
```

**下一项验收。** 用本次快照构建 Android ARM64 候选包。用同一个包验证自动跟随、前置拨号超时后由备用完成同一请求、手动固定失败后仍保留所选节点，并核对首页与实际出口。记录覆盖安装后配置是否保留、实际请求结果和签名。完成后将验证记录和安装包链接补在这里。

**两个 Codex 如何续接。** 同机交接先检查工作分支和 `git status -sb`，已有修改时接着该目录工作，避免同时编辑同一文件。需要并行修改时使用独立分支和工作树。换机器或账号时，读取本页最新记录，从对应的已推送提交继续。每次交接更新提交号、已跑测试、设备验收和剩余事项。发布步骤见[仓库首页](../../README.md)。

## 2026-10-13 早期参考实现

2026-10-13：云端交接包准备阶段。

- 完整上游应用和对应内核源码锁定并纳入仓库。
- 产品/算法、TLS诊断、bounded日志、接入地图、独立APK构建验收规格已提供。
- Python无网络参考模型与日志导出用于验证边界；测试结果见 `VALIDATION.json`。
- 用户真实机场/住宅配置与日志未上传，只保留脱敏事实和模拟配置。
- **P0–P5 产品接入尚未完成；没有交付声称已修复的Android APK。**

云端从P0开始，在每阶段补充真实编译/测试结果、已知限制和APK来源。保留这一状态说明直到实际产品接入通过。
