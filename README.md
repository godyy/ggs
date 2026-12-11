# ggs

多服务 Go 游戏后端，模块名 `github.com/godyy/ggs`，Go 版本 `1.25.0`。

本仓库基于自研 Actor 运行时 `gactor` 与通用工具包 `ggskit` 构建，目标形态是「单玩家强状态、弱锁、可横向扩缩容」的游戏服务器。

> 详细的架构分析见 [服务器架构分析报告.md](docs/服务器架构分析报告.md)；面向 AI/协作的开发约束见 [AGENTS.md](AGENTS.md)。

---

## 服务

| 服务 | 类型 | 职责 |
| --- | --- | --- |
| `app/agent` | 网关 | 校验登录 token，选择 game 节点，将客户端请求转发到玩家 Actor；通过 `ggskit/infra/cluster` 参与集群 |
| `app/game` | 运行时 | 承载游戏核心业务 Actor（`Server` / `Player`），将项目 Actor 定义装配到 `ggskit/infra/actor.Service` |
| `app/login` | HTTP | 角色列表 / 创建 / 登录与登录 token 签发；使用 Redis / Mongo / actor registry / `ServerStore`，但不加入集群 |
| `app/platform` | HTTP | 平台业务，实现创建服务元数据并预注册固定 `Server` Actor，提供逻辑服归属写入（`/server/set-host`）、物理服合服搬迁（`/server/migrate-host`）与玩家离线转服（`/character/transfer`），以及 gdconf 版本发现（`/gdconf/versions`）与热加载入口（`/server/reload-gdconf`） |
| `app/world` | 全局单例 | 承载跨服全局业务：中心化 `WorldChatMgr` Actor（类别 `world_chat_mgr`）实现世界频道发送 / 广播 / 历史，数据落 world 私有库（`world`），经固定节点路由参与集群 |
| `app/client` | CLI | 本地客户端 / 机器人工具，支持多级自动补全与 protobuf JSON 输入；`client` 模式内置 `burst` 连续发送压测命令，`robot` 模式提供机器人池压测与基准报告 |

---

## 架构分层

```
底层框架（vendor，通用）     gactor / gnet / gcluster / gmpsc / gtimewheel / gevent / grendezvous / glog
        │
应用工具包（可复用）         ggskit  base(基础能力) / infra(基础设施) / utils(纯函数工具)
        │
项目共享层（本项目共用）      internal/  base / infra/actor / infra/mongo / gdconf / protocol ...
        │
服务层（各自接线）            app/<service>/internal
```

判断规则：服务专属策略放 `app/<service>/internal`；多服务共享但只属于本项目放根级 `internal/`；可复用于多个游戏项目的通用能力放 `ggskit`。

---

## 目录结构

```text
app/
├── agent/           # 客户端网关
├── game/            # 游戏运行时
├── login/           # HTTP 登录 / 角色服务
├── platform/        # HTTP 平台服务
├── world/           # 全局单例服务（跨服业务，如世界聊天）
└── client/          # 本地客户端 / 机器人
internal/
├── base/            # 项目常量、生命周期、logger、packet、令牌桶限流器 ratelimit
├── infra/
│   ├── actor/       # 项目 Actor 基座：泛型基类、语法糖、CtxK/CbCtx、持久化、migration
│   ├── actors/      # 项目 Actor 类别、Define、模型
│   ├── mongo/       # 共享 Mongo 模型与 repo
│   ├── mongobd/     # 后台批量写盘封装 + 队列深度指标
│   ├── servermap/   # 逻辑服↔物理服映射解析（Mongo 权威 + Redis 版本号驱动缓存失效）
│   └── monitor/     # 监控 / 探针适配
├── models/          # 共享业务模型（如登录 token 载荷）
├── gdconf/          # 导表生成配置（MongoDB 数据源）
├── protocol/        # .proto 源、生成代码、注册表、工具
├── tools/           # 跨切面生成 / 校验工具（gen_errcode / gen_gdconf / benchcheck / dbrepair 等）
└── utils/           # 共享工具（Gin / HTTP helper、登录锁 key 拼装、gdconf 版本库名拼装）
scripts/             # 仓库级运维脚本（backup.sh / restore.sh 整库备份恢复，与库类型解耦）
```

---

## 核心机制

- **Actor 运行时**：每个 Actor 一个独立 goroutine，内部状态天然串行化。邮箱按**优先级分层**，消息语义分 **RPC**（请求/响应）、**Cast**（单向）、**Forward**（转发）。
- **持久化**：内存态修改打**脏标记** → `DelaySave` 延迟保存 → 落盘走 `mongobd` 后台 worker 池批量写，避免阻塞 Actor 主循环。
- **Actor 路由**：固定节点策略 `ActorFixedNode` **优先于**分组路由 `ActorNodeGroup`；未注册 Actor 由 `grendezvous` 一致性哈希选择节点。
- **集群**：`gcluster` 提供节点间长连接通信，服务发现由 etcd（`ggskit/infra/cluster`）负责。
- **Actor 迁移**：三阶段（接管 → 转发 → 清理），规划函数基于**冻结计划**、租约保证幂等，支持动态扩容/缩容。跨物理服(host 级)合服搬迁复用该整机迁移：逻辑服(`LogicalServerId`)与物理服(`HostId`)多对一，玩家数据仍按其逻辑服归属存 `game_<逻辑服ID>`，搬迁只需把归属(`internal/infra/servermap`，Mongo 权威 + Redis 版本号驱动进程内缓存失效)批量切到目标物理服，无需跨库搬数据。
- **泛型**：仅作为边界处的**类型安全外壳**（handler 包装、模型基类、`CtxK`/`CbCtx`），运行时核心保持接口化，对性能无实质影响。
- **可观测性**：Actor 日志按 **traceId 调用链**串联（`base/trace` 生成 128 位 TraceID，随 S2S 负载头在 Actor/节点间透传，异步回调还原、定时器新建 traceId），并按作用域注入 `serverId`（与区服 1:1 的 `game` fixed 节点 / `agent` 走进程级全局字段，可跨区服的 `game` worker 由实现了 `ServerIDCarrier` 的 Actor 在日志级注入），日志等级按业务层 / 底层框架分层（`logger.Get()` 与 `logger.GetFramework()` 各自独立）；并暴露 Prometheus 指标（`/metrics`：Actor/定时器数量、信箱积压（越过水位线 / 满 / 优先信箱阻塞 / 长度）、RPC/Cast 事件、迁移事件、panic 事件、请求量与处理延迟、`mongobd` 后台队列深度），超阈值（`[Actor] SlowRequestThreshold`）的慢请求记 `slow actor request` 慢日志。业务 handler 的 panic 由 `internal/infra/actor/handler` 在 dispatch 层统一 `recover`：向请求方回复 `ECInternalError`、记录带堆栈与 `trace_id` 的日志并上报 panic 事件（配套 `ActorPanic` 告警与看板）。
- **启动/停机编排**：`ggskit/infra/app` 以有序 `Task` 列表编排流程——启动 **fail-fast**（任一步骤出错即中断），停机 **best-effort**（出错仅通告不中断）；各服务在接线处显式声明流程，模块级前后置钩子经 `internal/base/lifecycle` 注册。
- **配置热加载**：`gdconf` 配置以 MongoDB database 为版本单位，版本库名由 `utils.GdConfDBName(version)` 拼装为 `gdconf_<版本>`（前缀见 `consts.GdConfDBPrefix`），对外只暴露 `version`；`platform` `/server/reload-gdconf` 扇出各 `Server` Actor，经 S2S `ReloadGDConfReq` 按目标版本热加载，更新与回滚统一，`/gdconf/versions` 直连 Mongo 返回可用版本列表。
- **离线转服**：`platform` `/character/transfer` 改变玩家逻辑服归属（`serverID`）——玩家数据跨库复制（`game_<源>` → `game_<目标>`，按 `_id` upsert）+ `ServerStore` 归属转移 + `Character.ServerID` 条件更新，幂等且仅允许离线角色。**转服与登录互斥**：转服复用 agent 登录握手 / login 签发 token 的同一把 per-UID 登录锁（`internal/utils.LoginLockKey`），并在持锁后再校验离线，避免转服期间玩家并发上线导致「在线玩家在旧服 / 归属已新服」的数据错位。
- **安全与限流**：登录 token 防重放（agent 侧以 JWT `jti` 为 key 经 Redis `SETNX` 标记一次性使用，重放返回 `ECInvalidToken`，Redis 异常降级放行）；agent 连接限流（全局最大连接数 + 单 IP 最大连接数）；HTTP 层按 IP 令牌桶限流（login / platform 共用 `internal/base/ratelimit`，`sync.Once` 懒加载）；agent 单连接消息频率限制（`[MsgRateLimit]`）；聊天防刷（内容长度上限 `gdconf.Global().ChatMsgMaxLen` 与发言最小间隔 `gdconf.Global().ChatMinInterval`，超限返回 `ECChatContentTooLong` / `ECChatTooFrequent`）；服务端权威校验（handler 入口对客户端输入做最小必要校验，通用纯函数 `internal/utils/validate`，覆盖道具存在性 / 数量上限、名称与聊天室名长度、不可见字符、聊天内容按字符数计长；可调阈值统一来自 `gdconf` 全局配置表 `Global`）。

---

## 依赖

主要 Go 依赖（均以 vendor 方式引入）：

- [gactor](https://github.com/godyy/gactor) `v0.4.23` — Actor 运行时
- [ggskit](https://github.com/godyy/ggskit) `v0.2.26` — 通用工具包
- `gcluster` / `gnet` / `gmpsc` / `gtimewheel` / `gevent` / `grendezvous` / `glog`

本地中间件依赖：

- Redis
- MongoDB
- etcd

---

## 快速开始

启动本地依赖：

```bash
docker compose -f docker/dev/docker-compose.yaml up -d
```

启动服务：

```bash
go run ./app/platform
go run ./app/login
go run ./app/game -env-server-id=1
go run ./app/agent -env-server-id=1
go run ./app/world -env-server-id=1
make run_client
```

配置：

- 通过 `-config-path` 指定 TOML 配置。
- `agent` 与 `game` 要求 `-env-server-id`。
- `world` 为全局单例，要求 `-env-server-id=1`（须等于 `consts.WorldServerID`，否则构造期 fail-fast），gdconf 版本经 `-env-gdconf-version` 指定（默认 `dev`）。
- `game` 派生 DB 名：`game_<serverId>`；`world` 私有 DB 名：`world`。
- `game` 的 gdconf 版本经 `-env-gdconf-version` 指定（默认 `dev`），版本库名为 `gdconf_<version>`。

---

## 测试

```bash
go test ./...
go test ./app/agent/internal/infra/router ./internal/infra/mongobd
```

修改协议后：

```bash
make protos                  # 重新生成协议、PID 锁与错误码登记文档
make check-proto-compat      # 校验协议向后兼容（禁止删除/改名/重编号等破坏性变更）
make check-errcode           # 校验错误码（值唯一、落段位、const 与映射一致）
go test ./...
```

修改导表配置后：

```bash
make gen_gdconf ver=<版本>   # 写入 gdconf_<版本> 库, ver 默认 dev
```

压测与基准：

```bash
make run_robot              # 机器人压测, 结果落盘 bench/last.json + bench/last.csv
make bench-update-baseline  # 将最近一次结果固化为基线
make bench-verify           # 校验阈值并与基线做回归比对
```

---

## 文档

- [AGENTS.md](AGENTS.md) — 目录边界、硬约束、常见改动落点、风格约定
- [服务器架构分析报告.md](docs/服务器架构分析报告.md) — 底层框架、应用层组件、泛型与性能分析
- [服务器架构发展建议.md](docs/服务器架构发展建议.md) — 后续迭代路线图与实施清单
- [协议向后兼容规则](docs/ops/protocol-compat.md) — 协议破坏性变更约定与 PID 锁门禁
- [协议版本协商](docs/ops/protocol-version-negotiation.md) — C2S / S2S 建链握手版本校验方案
- [错误码登记](docs/ops/error-codes.md) — 错误码段位约定与集中登记（工具生成）
- [Actor 信箱积压 Runbook](docs/ops/actor-mailbox-runbook.md) — 信箱积压指标、告警处置与压测复现
- [压测与基准 Runbook](docs/ops/bench-runbook.md) — 机器人压测参数、报告解读、基线固化与门禁校验
