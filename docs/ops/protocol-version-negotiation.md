# 协议版本协商（b1 C2S / b2 S2S）

> 定位：P1-4「协议版本协商」的落地方案。
> 配套：协议向后兼容规则见 [protocol-compat.md](file:///Users/godyy/work/go/godyy/ggs/docs/ops/protocol-compat.md)；底层实现见 [gcluster AGENTS.md](file:///Users/godyy/work/go/godyy/gcluster/AGENTS.md)。

## 1. 背景与目标

协议兼容门禁（[protocol-compat.md](file:///Users/godyy/work/go/godyy/ggs/docs/ops/protocol-compat.md)）解决的是「**静态**兼容」：用 PID + 字段签名的锁文件，在 CI 上拦截破坏性变更。但运行时仍可能因**新旧版本代码混跑**导致对端解不出协议：

- 客户端与服务端（agent/game）之间（C2S）。
- 集群节点之间（S2S / cluster 建链）。

为此引入**运行时协议版本协商**：握手阶段双方交换协议版本，不兼容即拒绝建立连接，把「静默解码错误」前移为「建链失败的显性错误」。

分为两层：

- **b1 = C2S 登录握手校验版本**：客户端 `LoginReq` 带版本，agent 校验。
- **b2 = S2S / cluster 建链握手校验版本**：节点间建链握手带版本，双方校验。

## 2. 两层协商总览

| 维度 | b1（C2S） | b2（S2S / cluster） |
| --- | --- | --- |
| 协商时机 | 客户端登录（`LoginReq`） | 节点建链握手（`HSApply` / `HSAccepted`） |
| 版本载体 | `LoginReq.protocolVersion` | `HSApply.Version` / `HSAccepted.Version` |
| 版本来源 | `consts.ProtocolVersion` | `consts.ProtocolVersion`（同一常量） |
| 校验方 | agent | 握手双方（主动方 + 被动方） |
| 不匹配处理 | 回 `Error(ECProtocolVersionMismatch)` + `DisconnectPush(ProtocolVersionMismatch)`，断开 | 被动方回 `HSRejected(VersionMismatch)`；主动方读版本不匹配后断开 |
| 落地层级 | 本仓库（agent / client / proto） | gcluster（下推）→ ggskit → 本仓库接线 |

两层共用同一版本常量 `consts.ProtocolVersion`（[version.go](file:///Users/godyy/work/go/godyy/ggs/internal/base/consts/version.go)），避免双源漂移。

## 3. b1（C2S，已完成）

- 版本常量：`internal/base/consts.ProtocolVersion`。
- 协议：`LoginReq` 新增 `uint32 protocolVersion`；
  `DisconnectPush.Reason` 新增 `ProtocolVersionMismatch`；
  `common.ErrCode` 新增 `ECProtocolVersionMismatch`（通用段 `[0,999]`）。
- agent：[hook_login.go](file:///Users/godyy/work/go/godyy/ggs/app/agent/internal/infra/agent/hook_login.go)
  在登录处理入口比对版本，不一致即回错误并断开。
- 客户端：`app/client`（client / robot / integration_test）发送 `LoginReq` 时统一带上 `consts.ProtocolVersion`。
- 锁文件 `pid.lock.json` 已随 `make protos` 刷新（新增字段属兼容变更，PID 不变）。

## 4. b2（S2S / cluster 建链握手）

### 4.1 为什么下推到 gcluster（方案 B）

- cluster 的建链握手是 gcluster 内建能力（HSApply/HSAccepted/...），其协议与配置都在 gcluster；
  业务侧（ggskit / ggs）**拿不到**握手的收发点，无法在业务层插入版本校验。
- 若在本仓库「伪造」版本校验（例如建链后在业务层再探活），会与握手生命周期割裂、产生额外往返与竞态。
- 因此采用**方案 B：把版本协商下推到 gcluster 握手内建**，ggskit 与 ggs 只需**注入版本号**。

### 4.2 版本语义

`HandshakeConfig.Version uint32`：

- **`0` = 不启用版本校验**（兼容任意版本）。
- **非 0 = 启用校验**。
- **判定规则**：仅当**双方都为非 0 且不同**时判定为不兼容；任一方为 `0` 均视为兼容。

这样设计是为了**灰度平滑**：新旧节点混跑期，把新节点的版本设为 0 或让旧节点（无该字段，读到 0）天然免检，即可避免升级窗口内的误拒。

### 4.3 握手时序与不匹配处理

沿用 gcluster 既有的 active / passive 双路竞争，仅在各方向插入版本校验：

- 被动方（`onPassiveConn`）：读到 `HSApply` 后先校验 token，再校验 `hsApply.Version`；
  不兼容则回 `HSRejected(VersionMismatch)` 并关闭连接。
- 主动方（`activeEstablishHandshake`）：发送 `HSApply{Version}`，读到 `HSAccepted` 后
  依次校验 `NodeId` → `Token` → `resp.Version`；不兼容则回 `HSRejected(VersionMismatch)` 并以
  `ErrHandshakeVersionMismatch` 主动断开。
- 被动方回复握手被接受时：`HSAccepted{Version}` 带上本端版本。

### 4.4 分层改动

#### gcluster（已落地）

- 协议 [protos.proto](file:///Users/godyy/work/go/godyy/gcluster/net/internal/protocol/protos/protos.proto)：
  `HSApply` 增 `uint32 Version = 4`；`HSAccepted` 增 `uint32 Version = 3`；
  `HSRejectedReason` 增 `VersionMismatch = 3`。
- 配置 [handshake.go](file:///Users/godyy/work/go/godyy/gcluster/net/handshake.go)：
  `HandshakeConfig` 增 `Version uint32`；新增 `handshakeVersionCompatible` 兼容判定；
  `writeApply` / `writeAccepted` 透传版本。
- 建立 [service_establish.go](file:///Users/godyy/work/go/godyy/gcluster/net/service_establish.go)：
  上述主动 / 被动两个方向的版本校验。
- 错误 [error.go](file:///Users/godyy/work/go/godyy/gcluster/net/error.go)：
  新增 `ErrHandshakeVersionMismatch`。
- 日志 [log.go](file:///Users/godyy/work/go/godyy/gcluster/net/log.go)：
  新增 `lfdLocalVersion` / `lfdRemoteVersion`。
- 生成代码：`make -C net protos` 重生成；新增握手版本协商单测 `TestServiceHandshakeVersion`。
- 文档：[gcluster AGENTS.md](file:///Users/godyy/work/go/godyy/gcluster/AGENTS.md)「握手」章节已同步。

#### ggskit

- `infra/cluster` 的 `Config.Handshake` 已是 `gcluster/net.HandshakeConfig`，**零代码改动**，
  `Version` 随 `cfg.Core.Handshake` 直接透传；仅需把 gcluster 依赖升到 `v0.0.13`。
- 已升级 gcluster 依赖至 `v0.0.13` 并发布 `v0.2.26`。

#### 本仓库（ggs）

- 依赖：升至 `github.com/godyy/ggskit v0.2.26`（携带 `gcluster v0.0.13`），
  并 `go mod vendor` 同步 `vendor/`。gcluster 作为间接依赖由 ggskit 传递，无需手工 pin。
- 接线：`app/game`、`app/agent` 的 `startCluster` 从同一常量注入：
  `a.config.Cluster.Core.Handshake.Version = uint32(consts.ProtocolVersion)`，
  与 b1 共用 `consts.ProtocolVersion`，避免双源漂移。
- 如需按灰度临时关闭校验，可将配置 `[Cluster.Core.Handshake] Version` 显式设为 `0`（见 §5）；
  代码注入会覆盖配置值，如要完全交给配置，可改为仅在配置为 0 时注入默认值。

## 5. 灰度与升级策略

推荐两阶段：

1. **铺开新代码**：所有节点先升级到包含该字段的版本，`Version` 保持 `0`（兼容任意版本），
   此时不校验，混跑无影响。
2. **启用校验**：确认全网均为新代码后，将 `Version` 置为 `consts.ProtocolVersion` 后再发一轮。
   此时新旧配置混跑阶段：已启用方与未启用方（`0`）仍互相兼容；待全网启用后，不匹配即被拒绝。

> 若使用同构部署（整体替换、无混跑），可直接启用校验。

## 6. 与既有 Migration.ProtocolVersion 的关系

- `app/game` 已有**字符串型** `Migration.ProtocolVersion`（如 `"v1"`），用于 worker 迁移就绪校验，
  与 b2 的 S2S 版本属于**同类概念**（都在表达「协议代际」）。
- 当前二者**尚未统一**：b2 用的是 `consts.ProtocolVersion`（数值型）。
- 后续可在「迁移就绪」链路也复用同一数值版本，消除双源；该统一需单独拍板，不在本次改动范围。

## 7. 验证

gcluster：

```bash
make -C net protos                 # 重新生成握手 pb
go build ./... && go vet ./...     # 编译 / 静态检查
gofmt -l .                         # 格式
go test ./net/...                  # 含 TestServiceHandshakeVersion
```

`TestServiceHandshakeVersion` 覆盖：版本相等、版本不匹配、单侧为 0、双侧为 0 四种组合。

本仓库（版本注入后）：

```bash
go build ./...
go test ./...
```

## 8. 落地清单

| 项 | 状态 |
| --- | --- |
| b1：C2S 登录握手校验版本 | ✅ 已完成 |
| b2：gcluster 握手内建版本协商（含单测与文档） | ✅ 已完成（v0.0.13） |
| gcluster 文档同步 | ✅ 已完成 |
| ggskit 升级 gcluster 依赖至 v0.0.13（零代码改动），发布 v0.2.26 | ✅ 已完成 |
| ggs 升至 ggskit v0.2.26 + 注入 `Handshake.Version` | ✅ 已完成 |
| 与 `Migration.ProtocolVersion` 统一 | ⏳ 待拍板（可选） |
