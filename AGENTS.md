# AGENTS.md

## 1. 核心定位

本仓库是具体的多服务 Go 游戏后端，模块名：`github.com/godyy/ggs`，Go 版本：`1.25.0`。

主要依赖（均以 vendor 方式引入）：

- `github.com/godyy/gactor v0.4.23`：Actor 运行时。
- `github.com/godyy/ggskit v0.2.26`：通用工具包（`base` / `infra` / `utils`）。
- `github.com/godyy/gcluster` / `gnet` / `gmpsc` / `gtimewheel` / `gevent` / `grendezvous` / `glog`：集群、网络、无锁队列、时间轮、事件、一致性哈希、日志。

项目概览见 `README.md`，架构分析见 `docs/服务器架构分析报告.md`，发展建议见 `docs/服务器架构发展建议.md`。

通用游戏服工具已经抽离到 `github.com/godyy/ggskit`。当前仓库只应承载：

- 各服务启动与接线
- 项目共享 Actor 定义、模型、协议
- 具体业务 handler / system / repo
- 针对本项目的轻量封装

不要在本仓库重新实现 `ggskit` 已拥有的通用能力，例如 actor registry、actor router、cluster service、DB client、protocol registry 基础能力等。

当前项目中，`server`（逻辑服）与物理服（host）是多对一关系：逻辑服经 `internal/infra/servermap` 解析到归属物理服，物理服上承载一个固定 game 节点与若干 Player worker。玩家数据仍按逻辑服归属存储（`game_<逻辑服ID>`），物理服只决定运行位置，因此合服（host 级搬迁）只需切换归属并迁移 worker，不搬数据（见 §3.7）。

---

## 2. 目录边界

### 2.1 服务层

- `app/agent`
  - 客户端网关。
  - 校验登录 token，选择 game 节点，把客户端请求转发到玩家 Actor。
  - 通过 `ggskit/infra/cluster` 参与集群。

- `app/game`
  - 游戏运行时。
  - 承载游戏核心业务逻辑相关 Actor, 目前暂时简单定义了`Server`和`Player`。
  - 将项目 Actor 定义装配到 `ggskit/infra/actor.Service`。
  - 单物理服内有 `fixed` 与 `worker` 两种角色: `fixed` 承载固定节点 Actor(`Server` 等), `worker` 承载 `Player` 并支持动态迁移(见 §3.7)。

- `app/login`
  - HTTP 登录 / 角色服务。
  - 负责角色列表、创建、登录与登录 token 签发。
  - 使用 Redis / Mongo / actor registry / `ServerStore`，但不加入 cluster, 可以看作是支持负载均衡的微服务。

- `app/platform`
  - HTTP 平台服务, 对接平台相关业务。
  - 目前只简单实现了创建服务元数据的业务，预注册固定节点 `Server` Actor，后续会根据需求扩展其他业务。
  - 提供逻辑服归属写入(`/server/set-host`)与物理服合服搬迁(`/server/migrate-host`)。
  - 提供 gdconf 版本发现（`/gdconf/versions`）与热加载入口（`/server/reload-gdconf`）。

- `app/world`
  - 全局单例服务(节点类别 `world`, 节点名由 `WorldServerID` 推导, 见 §3.1)。
  - 承载跨服全局业务, 目前实现世界聊天: 中心化 `WorldChatMgr` Actor(类别 `world_chat_mgr`)、世界聊天室单例、世界频道发送/广播/历史。
  - 世界聊天室数据落 world 私有库(`consts.WorldDBName` = `world`)的 `chatrooms` 集合, 与 game 的 `game_<逻辑服ID>` 解耦。
  - 与 game 同属 cluster, 经固定节点路由(`CategoryWorldChatMgr -> world/<WorldServerID>`)。

- `app/client`
  - 本地客户端 / 机器人工具。
  - 交互式 CLI 基于 `github.com/chzyer/readline`，支持多级自动补全（命令/参数）。
  - protobuf JSON 输入/模板使用 `google.golang.org/protobuf/encoding/protojson`（例如 `sendreq`），可通过 `EmitUnpopulated` 输出 0 值字段。
  - `burst <MsgName> <count> {json}`：单连接连续发送 N 条相同请求、不等待回复，用于突发压测（制造目标 Actor 信箱积压）。

各服务自己的接线、handler、配置封装、服务私有 infra 放在：

```text
app/<service>/internal
```

### 2.2 根级共享层

旧的共享 `app/internal` 已迁移到根级 `internal/`。根级 `internal/` 是项目共享层，不是通用基础设施层。

- `internal/base`
  - 项目常量（含登录锁前缀 `LoginLockKeyPrefix`、token 防重放 key 前缀 `TokenJtiKeyPrefix` 等结构 / 基础设施常量）、生命周期钩子注册表（泛化 `Hook`）、logger 初始化（业务层 / 底层框架分层等级）、packet helper、令牌桶限流器（`ratelimit`）。可调业务阈值不放此处，改由 `gdconf` 全局配置表承载（见 §3.8）。

- `internal/infra/actors`
  - 项目 Actor 类别、Define、模型、持久化接入。

- `internal/infra/mongo`
  - 项目共享 Mongo 模型与 repo。

- `internal/infra/mongobd`
  - 对 `ggskit/infra/mongobd` 的项目封装，增加后台消费者处理，并注册后台队列深度指标（`ggs_mongobd_*`，区分 worker 待执行队列与回调队列）。

- `internal/infra/monitor`
  - 监控 / 探针的轻量路由适配。

- `internal/infra/servermap`
  - 逻辑服(logicalServerId) -> 物理服(hostId) 映射解析；Mongo 为权威来源，Redis 仅存版本号驱动进程内缓存失效。

- `internal/models`
  - 项目共享业务模型，例如登录 token 载荷。

- `internal/gdconf`
  - 由导表工具（`gexcels`）生成的游戏配置代码与加载逻辑（以 MongoDB 为数据源）。
  - 约定：除 `*_ext.go` 外，其余文件均为生成物，不要手工编辑；需要变更时走重新生成流程。

- `internal/protocol`
  - `.proto` 源文件、生成代码、协议注册表、生成工具。

- `internal/tools`
  - 跨切面生成 / 校验工具（`benchcheck` / `gen_gdconf` / `gen_user_token` / `gen_errcode`）。
  - `dbrepair`：数据修复工具，扫描 / 修复 / 校验 `game_<逻辑服ID>` 库中需要版本迁移的文档。复用模型自身的 `FixVersion()`（不实现第二套迁移逻辑），支持 `scan`（只读报告）/ `fix`（写回，需 `-apply`）/ `verify`（校验 version==Cur）三模式，写回走条件更新（`filter: {_id, version:<旧>}`）避免与在线 Actor 竞争，`-backup-out` 可导出修复前快照。入口 `make dbrepair ARGS="..."`。
  - actor 协议专属工具（`gen_pidlock` / `gen_register`）仍在 `internal/infra/actor/protocol/tools`，不要混放。

- `internal/utils`
  - 项目共享工具，例如节点构造（`utils.MakeServerNodeName` / `utils.NewServerNode` / `utils.NewWorkerNode`）、Gin / HTTP helper、gdconf 版本库名拼装（`utils.GdConfDBName`）、登录锁 key 拼装（`utils.LoginLockKey`）、服务端校验纯函数（`utils/validate`：`RuneLen` / `RuneLenIn` / `NotBlank` / `Visible` / `InRange`）。令牌桶限流器位于 `internal/base/ratelimit`（`Limiter` + `IPManger`，无新依赖，供 HTTP 限流 / agent 消息频率限制复用）。

- `scripts`
  - 仓库级运维脚本，不与特定服务耦合。
  - `backup.sh` / `restore.sh`：封装 `mongodump` / `mongorestore` 的整库备份恢复工具。**脚本与库类型解耦**，接受 `-db <任意库名>`（如 `game_1` / `world` / `platform`），输出 gzip 压缩的 BSON 归档。Makefile 便捷目标：通用 `make backup-db db=...` / `make restore-db db=... file=... [drop=true]`；game 库 `make backup-server server_id=1` / `make restore-server server_id=1 file=...`（内部推导 `game_<server_id>`）。`drop=true` 先删集合再恢复，默认仅 upsert。

### 2.3 `ggskit` 边界

以下能力属于 `ggskit`：

- `actor.Registry` / `actor.ServerStore` / `actor.Router`
- `actor.Service` / `actor.Client` / `actor.Codec`
- `cluster.Service`
- 启动/停机编排 `infra/app`（有序 `Task` 列表，启动 fail-fast、停机 best-effort）
- Redis / Mongo client
- env / flags / logger / auth / codec / protocol 基础能力
- 链路追踪 `trace`（128 位 TraceID）与 Actor 日志辅助（`LogFieldTraceID` / `LogWithTraceID` / `ActorLogWithTraceID` / `ContextLogWithTraceID`）
- 通用 monitor / probe 基础能力

注：`ggskit/infra/actor` 是对 `gactor` 的工程化封装，新增通用能力优先在此层做语法糖封装（参考 `ContextSugarUtil` / `ActorSugarUtil`），不要改动底层 `gactor`。

判断规则：

- 服务专属策略：放在 `app/<service>/internal`。
- 多服务共享但只属于本项目：放在根级 `internal/`。
- 可复用于多个游戏项目的通用能力：放在 `ggskit`。

---

## 3. 硬约束

### 3.1 节点命名

必须保持：

```text
服务器节点: NodeName = strconv.FormatInt(ServerId, 10)   # 示例 game/101
worker 节点: NodeName = workerID, ServerId = hostId      # 示例 game-worker/w1
NodeID   = category/nodeName
```

规则：

- 服务器节点(fixed 类别`game` / `agent` / `login` / `world` 等)的 `NodeName` 必须且只能由 `ServerId` 推导。
- worker 节点(`game-worker`)的 `NodeName` 为 `workerID`，其 `ServerId` 承载所属物理服(hostId)。
- 不要重新引入手工配置服务器节点的 `NodeName`。
- 节点构造优先使用 `internal/utils`（`utils/node.go`）：
  - `MakeServerNodeName(serverId)`
  - `NewServerNode(category, serverId, addr)`
  - `NewWorkerNode(workerID, hostID, addr)`

### 3.2 Actor 位置与归属

必须区分：

- `Registry`：回答 Actor 当前在哪里。
- `ServerStore`：回答 Actor 归属于哪个服务器。

规则：

- `Registry` 只负责运行时位置。
- `ServerStore` 只负责稳定归属关系。
- 不要给 `ServerStore` 增加 TTL / lease 语义。
- 不要把 `ServerStore` 当作节点可用性来源。
- Redis client 缺失属于接线错误，应在构造期 fail-fast。

当前接入点：

- `app/login/internal/app/actor.go`：构造 registry 与 server store。
- `app/login/internal/handlers/character.go`：角色创建后写入玩家归属。
- `app/game/internal/app/actor.go`：fallback 路由时从 `ServerStore` 读取玩家归属。
- `app/platform/internal/app/actor.go`：构造 registry，用于预注册固定 `Server` Actor。
- `app/world/internal/app/actor.go`：构造 registry / router，注册固定节点 `WorldChatMgr` Actor。

### 3.3 Actor 路由优先级

路由优先级固定为：

1. `ActorFixedNode`
2. `ActorNodeGroup`

不要改变这个顺序。

本仓库负责的路由策略主要在：

- `internal/infra/actor/component.go`
  - `getNodeGroup`
  - `getActorFixedNode`
  - `getActorNodeGroup`
  - `getActorServerID`
  - `MakeWorkerNodeGroup`
  - 服务接线在 `app/<service>/internal/app` 把 `ServerStore` / `ServerHost` 注入 `actor.NewRouter`。

- `app/agent/internal/infra/router/nodeselector.go`
  - 网关侧 game 节点选择逻辑。

规则：

- 固定节点策略必须优先于分组路由。
- Player 归组需经 逻辑服->物理服 映射解析到归属物理服的 worker 分组（`MakeWorkerNodeGroup(hostID)`）；game 侧(节点/Actor 归组)与 agent 侧(选点)共用同一分组键。
- 服务特有路由策略放在服务接线或回调中。
- 不要在本仓库伪造通用 router / selector 抽象。
- 不要重建与底层 selector / router 重复的缓存，除非有明确必要。

### 3.4 构造期校验

项目约定：

- 必填依赖优先在构造阶段校验。
- 缺少必填依赖时返回 error，尽早失败。
- 不要用运行期 nil guard 掩盖错误接线。
- 构造期非法参数错误倾向于直接 `errors.New`。
- 需要嵌套上下文 error 时，优先使用 `pkgerrors.WithMessage` / `WithMessagef`，但不要过度包装简单透传错误。

### 3.5 Actor 迁移与租约

规则：

- `Registry` 的租约（lease）承载**迁移代际**：`TakeOverActor` 必须基于 `SourceLeaseId` 原子接管，代际不匹配返回 `ErrLeaseMismatch`。
- 迁移分三阶段：**接管** → **转发（`migrated` 态）** → **清理**。迁移期源端 Actor 仍驻留并转发流量，`OnStop(ActorStopReasonMigrated)` 表示源端交接完成。
- 业务 `OnMigrateOut` / `OnMigrateIn` 必须**幂等**（迁移可能重试，规划基于冻结计划）。
- **停机 ≠ 迁移收敛**：停机是 Actor 生命周期终止，迁移收敛指流量与状态已切到目标。
- 默认 `RegistryTTL=60s`、`KeepAliveInterval=TTL/3`；调整时需与 Actor 回收（`RecycleTime`）保留时间余量，避免「已回收但注册仍在」的窗口。

### 3.6 泛型与上下文使用

规则：

- 泛型只作为边界处的**类型安全外壳**（handler 包装、模型基类、`CtxK` / `CbCtx`），不要为「性能特化」引入泛型；运行时核心保持接口化。
- 热点路径优先使用 Actor 内状态，不要用 `CtxK` 传递 / 暂存大对象；必须用时传指针，避免每次存取的装箱与小对象分配。
- `CtxK` 的 key 判等基于内部指针身份，**必须全局唯一并复用同一实例**（通常在包级 `var` 定义一次）。
- 异步回调上下文用 `CbCtx` 相关 API（`CbCtxK`）承载，异步 RPC 经 `RPCResp.Ctx()` 取回，用完释放。

### 3.7 逻辑服与物理服

`server`(逻辑服, logicalServerId) 与物理服(hostId)是多对一：逻辑服经 `internal/infra/servermap` 解析归属物理服，物理服承载一个固定 game 节点与若干 Player worker。

规则：

- 玩家数据按逻辑服归属存储(`game_<逻辑服ID>`)，与物理服解耦；搬迁只改归属并迁移 worker，不搬数据。
- 映射权威来源为 Mongo(`platform.servers.hostId`)，`hostId` 未设置时按恒等映射回退(`hostId = id`)；Redis 仅存版本号(`servermap:version`)驱动进程内缓存失效，不要在本仓库另建映射缓存。
- 合服(host 级)搬迁 = `platform` `/server/migrate-host` 批量改归属 + 复用 gactor 整机迁移，把源物理服 worker 上全部玩家迁到目标物理服 worker。
- 玩家**转服**(改逻辑服归属) = `platform` `/character/transfer`（仅离线）：玩家数据跨库复制(`game_<源>` → `game_<目标>`，按 `_id` upsert) + `ServerStore` 归属转移 + `Character.ServerID` 条件更新；转服全程持 per-UID 登录锁（与登录握手 / 签发 token 互斥，见 §5.14）。在线跨服迁移(热迁移中改 serverID)受 gactor 能力限制, 明确不做(见 §5.14)。
- agent 无 Mongo，物理服经登录 token 的 `HostId` 下发；`HostId <= 0` 时回退 `serverId`。
- worker 迁移管理接口(`/admin/migration/*`)仅 worker 角色暴露；跨物理服迁移经 `targetHostId` 声明目标物理服，与目标节点物理服(`node.ServerId`)不一致时拒绝。

### 3.8 常量与工具库边界

**常量归属（关键约束）**：按「是否允许配置调整」决定落点——

- **可配置更改**的常量（运营 / 环境可调，如聊天内容长度 / 发言间隔 / 名称与聊天室名长度 / 道具数量上限等业务阈值）→ 放 `gdconf` 配置表：全局项放 `Global` 表，经 `gdconf.Global()` 读取，随 gdconf 热加载生效（源头 `excels/*.xlsx`，不放 `consts`）。
- **全局固定不变**的常量（结构 / 基础设施，如 key 前缀、库名、固定 ID、协议版本等）→ 放对应位置的 `consts` 库。

规则：

- 所有 `consts` 包**只提供常量定义**（`const` / 包级 `var` 只读字面量），**不提供任何方法 / 函数**。
- 基于常量实现的派生逻辑（key / 库名 / 节点名等的拼装、转换、解析）必须定义在对应位置的 `utils` 库下，例如 `internal/utils`（`utils.LoginLockKey` / `utils.GdConfDBName` / `utils.MakeServerNodeName`）。
- 常量与派生方法禁止同包混放；`consts` 包不得 import 业务包。
- `consts` 分两层，按作用域放置，不要混放：
  - **仓库全局通用**：`internal/base/consts`（跨服务共享的结构 / 基础设施常量）；
  - **各 app 内部共享**：`app/<service>/internal/base/consts`（仅该服务使用的常量）。
- 每个 `consts` 包内**按领域分文件组织**，同一领域的常量聚合到同一文件，严禁把所有常量堆进单个 `consts.go`。领域示例：`timeout.go`（通用时长）/ `net.go`（网络连接）/ `actor.go`（Actor 运行时）/ `cluster.go`（集群节点）/ `world.go`（世界服务）/ `gdconf.go`（导表）/ `auth.go`（登录 / 令牌）/ `version.go`（版本 / 协议）。
- 领域文件只依据「作用域一致 + 语义内聚」划分，不为少量常量额外拆文件；新增常量按其领域归入既有文件，无匹配领域时再新建领域文件。

### 3.9 数据模型版本迁移

**目的**：玩家 / 房间等持久化数据结构随版本演进时，保证旧数据可平滑升级到最新结构，不依赖人工修库。

**核心抽象**（位于 `internal/infra/actor/model/version.go`）：

- `model.Versioned`：内嵌结构体，提供 `Version int32` 字段（bson tag `version`）。需要版本迁移的模型必须 `bson:",inline"` 嵌入它，**不要再单独声明 `Version` 字段**。
- `model.FixPlan[T]`：`{ Cur int32; Fixes map[int32]func(T) bool }`，每个模块持有一个包级实例，`Fixes` 的 key 为目标版本号。
- `model.ApplyFixes(v *Versioned, target T, plan FixPlan[T]) bool`：通用迁移循环，从当前版本逐档递增到 `Cur`，每档调用对应 fix，返回是否发生变更。

**模块套用范式**（只需填写差异部分）：

```go
// 1. 嵌入 Versioned
type Model struct {
    model.ModelWithModules[int64] `bson:",inline"`
    model.Versioned               `bson:",inline"`
}

// 2. 版本常量（模块自治，初始版本对齐 consts.VersionInit）
const (
    XxxVersionInit = 1
    // XxxVersionAddField = 2
    XxxVersionCur  = XxxVersionInit
)

// 3. 迁移计划
var xxxFixPlan = model.FixPlan[*Model]{
    Cur:   XxxVersionCur,
    Fixes: map[int32]func(*Model) bool{},
}

// 4. 一行包装
func (m *Model) FixVersion() bool {
    return model.ApplyFixes(&m.Versioned, m, xxxFixPlan)
}

// 5. 具体 fix 函数（唯一需要模块自己实现的业务逻辑）
```

**版本纪律**：

- `Version` 只前进不回退。
- `Version > Cur`（代码回滚场景）时 `ApplyFixes` 不进循环、不修改、不覆盖，仅由调用方告警。
- 某版本号无对应 fix 时跳过，版本号照常递增（结构性占位版本）。

**fix 函数规约**：

- 必须**幂等**：执行两次结果一致。
- **空跑返回 false**：数据已满足目标结构时不改动、返回 false。
- 不依赖外部 IO（不读 DB / 不发 RPC）。
- 若需读取配置，**直接读当前 gdconf**（配置只增不删、下线走标记字段，判定用标记而非存在性）。
- 可独立单测。

**在线升级钩子**：

- Actor `OnStart` 加载模型后必须调用 `m.FixVersion()`，**仅当返回 true 时** `SetAllDirty()` 触发延迟保存（避免无变更写放大）。
- 放在 `OnStart`（而非登录 / 业务 handler），覆盖所有加载路径，含迁移入 `OnMigrateIn` 前的加载。

**离线工具复用**：

- 脏数据修复工具（`internal/tools/dbrepair`）必须复用模型的 `FixVersion()`，**不得实现第二套迁移逻辑**，避免在线 / 离线漂移。
- 工具操作流程：`scan(只读报告) → backup → fix(显式 -apply 才写库) → verify`；结构迁移建议对应逻辑服停机或用条件更新（`filter: {_id, version:<旧>}`）避免与在线 Actor 竞争。

**bson 兼容性**：嵌入 `model.Versioned` 后字段名仍为 `version`，与历史数据兼容；替换自有 `Version` 字段时确保无同名字段冲突。

---

## 4. 关键流程

### 4.1 角色登录链路

1. 客户端调用 `login` HTTP API 获取登录 token。（`login` 签发 token 前会获取 per-UID 登录锁 `utils.LoginLockKey`，与 `agent` 握手 / 转服互斥，避免签发基于陈旧归属的 token。）
2. 客户端连接 `agent`，发送 `LoginReq`。
3. `agent` 校验 token，并获取同一把 per-UID 分布式登录锁。
4. `agent` 查询 actor registry，获取玩家 Actor 位置。
5. 若位置缺失或失效，`agent` 基于登录 token 的 `hostId`(物理服) + `playerId` 选择归属物理服的 Player worker。
6. `agent` 更新玩家 Actor 位置到 registry。
7. `agent` 连接玩家 Actor，转发登录 / 玩法流量。
8. `game` 初始化玩家状态并返回响应。

> 登录锁统一由 `internal/utils.LoginLockKey(uid)` 拼装（前缀 `agent_login_lock:` 定义在 `internal/base/consts.LoginLockKeyPrefix`），`agent` / `login` / `platform` 三方共用，禁止各自拼接；离线转服复用该锁（见 §5.14）。

### 4.2 平台创建服务器链路

1. `platform` 在 MongoDB 创建服务器记录，`hostId` 默认恒等映射(`= id`)，合服时经 `/server/migrate-host` 调整。
2. 从 `game/<serverId>` 推导 `NodeId`。
3. 在 registry 中预注册对应的 `Server` Actor。

`Server` Actor 是固定节点 Actor，其归属由 server ID 直接推导，不依赖 `ServerStore`。

### 4.3 跨服聊天链路

1. `game` 启动后, 本节点 `ChatMgr` 定期向 `world` 的 `WorldChatMgr` 发送 `WorldChatRegisterReq` 注册参与服清单(集群无节点枚举 API, 故由各参与服主动注册; `game` 停机时 Cast `WorldChatUnregisterNtf` 注销)。
2. 客户端在世界频道发消息, `game` 侧 `Player` 将 `SendChatMsgReq` 经固定节点路由(`CategoryWorldChatMgr -> world/<WorldServerID>`)转发给 `WorldChatMgr`。
3. `WorldChatMgr` 落库 world 私有库(`consts.WorldDBName` 的 `chatrooms` 集合), 并向所有已注册参与服的 `ChatMgr` Cast `WorldChatMsgNtf`。
4. 各 `game` 收到 `WorldChatMsgNtf` 后本地广播给本节点全部在线玩家(`Broadcast.Send2AllOnlinePlayers`)。
5. 拉取历史时, `Player` 将 `ChatHistoryReq` 路由到 `WorldChatMgr`(世界频道) 或本区服 `ChatMgr`(其它频道), 由 `ChatMgr` 统一返回。

---

## 5. 常见改动落点

### 5.1 新增玩家玩法消息

- Proto：`internal/protocol/protos/c2s` 或 `internal/protocol/protos/s2s`
- Game handler：`app/game/internal/handlers/player`
- 领域编排：`app/game/internal/systems`
- 共享 Actor / 类别 / 模型：`internal/infra/actors`

修改 proto 后执行：

```bash
make protos
```

### 5.2 新增 login / platform HTTP API

- Handler：`app/<service>/internal/handlers`
- 路由注册：沿用该服务现有 handler init/setup 模式
- 服务私有 repo：`app/<service>/internal/infra/repo`
- 多服务共享模型 / repo：`internal/infra/mongo`

### 5.3 修改 Actor 路由行为

优先级：

1. 先改 `internal/infra/actor/component.go` 的路由回调（`getNodeGroup` / `getActorFixedNode` / `getActorNodeGroup` / `getActorServerID`）。
2. 再看 `app/agent/internal/infra/router/nodeselector.go` 的网关选择逻辑。
3. 只有确实属于通用能力时，才改 `ggskit`。

### 5.4 修改 cluster 行为

- 服务接线：
  - `app/game/internal/app/cluster.go`
  - `app/agent/internal/app/cluster.go`
  - `app/world/internal/app/cluster.go`

- 通用 cluster 内核：改 `ggskit`，不要在本仓库本地化实现。
- S2S 握手协议版本：在 `startCluster` 中由 `consts.ProtocolVersion` 注入 `Core.Handshake.Version`
  （与 C2S 登录握手共用同一常量，避免双源漂移；`0` 表示不校验）。方案见 `docs/ops/protocol-version-negotiation.md`。

### 5.5 修改节点构造

优先只改：

```text
internal/utils/node.go
```

这是高风险区域：服务器节点必须保持 `ServerId -> NodeName -> NodeID` 约定，worker 节点保持 `workerID -> NodeName`、`hostId -> ServerId`。

### 5.6 修改 Actor 归属映射

- login 写入路径：`app/login/internal/handlers/character.go`
- game 读取与 fallback 路由：`internal/infra/actor/component.go`
- 服务接线：`app/<service>/internal/app/actor.go`
- `ServerStore` 通用语义：属于 `ggskit`

如果归属来源变化，写入路径和 fallback 读取路径必须一起更新。

### 5.7 修改登录 token 共享载荷

- 共享载荷定义：`internal/models`
- 载荷含 `ServerID`(逻辑服) 与 `HostId`(物理服，由登录服务按 `servermap` 解析写入)。
- token 生成 / 校验使用：各服务 handler 或 hook
- `login` 签发 token 前须先获取 per-UID 登录锁（`utils.LoginLockKey`），与 `agent` 握手 / 离线转服互斥；否则转服期间可能读到旧 `ServerID` 并签发指向旧物理服的 token（见 §5.14）。
- 修改时保持 `agent` 预期的 token 结构兼容（`HostId <= 0` 时 `agent` 回退 `serverId`）。

### 5.8 修改导表配置（gdconf）

- 代码位置：`internal/gdconf`
- 数据源：MongoDB（game 启动时会加载）
- 版本：配置表以 MongoDB database 为版本单位，库名由 `utils.GdConfDBName(version)` 拼装为 `gdconf_<版本>`（前缀 `consts.GdConfDBPrefix`）；导表工具与运行时共用同一拼装逻辑，各版本 database 并存。
- 热加载：`platform` `/server/reload-gdconf` 扇出各 `Server` Actor，经 S2S `ReloadGDConfReq` 按 `version` 热加载（空则重载当前版本），更新与回滚统一；版本列表由 `/gdconf/versions` 直连 Mongo 返回。
- 修改流程：优先修改导表源（默认 `../ggs_excels`），然后执行：

```bash
make gen_gdconf ver=<版本>
```

### 5.9 修改日志与链路追踪（traceId / serverId）

- 链路追踪 ID：`ggskit/base/trace`（W3C 风格 128 位随机 TraceID，无采样）。
- 跨 Actor / 节点透传：S2S 负载头为 `[PID 4B][TraceID 16B][proto]`；`Context` / `CbCtx` 承载 traceId，异步 RPC / AsyncCall 回调恢复时还原发起时 traceId，定时器回调注入新 root。
- 出站消息（RPC / Cast / Reply / AsyncCall）必须走 `internal/infra/actor` 语法糖，由语法糖自动携带 traceId，不要绕过。
- 日志实例：`internal/infra/actor` 的 `ActorSugared` / `CActorSugared` 的 `Log()` 按 traceId 缓存并统一嵌入 `id` / `trace_id` 字段；业务日志统一用 `actor.ActorLog` / `actor.CtxLog` / `<actor>.Log()`，不要再直接 `logger.Get()`。
- 日志等级分层：`internal/base/logger` 从同一 base logger 派生两个实例——业务层 `Get()` 与底层框架 `GetFramework()`，等级分别取自 `Config.Level` / `Config.FrameworkLevel`（用 `zap.IncreaseLevel` 抬高）；gactor / gcluster 相关组件用 `GetFramework()`，业务日志用 `Get()` / 语法糖日志。
- `serverId` 字段按作用域分层注入，不要一刀切塞进 `internal/base/logger`：与区服 1:1 的进程（`game` fixed 节点、`agent`）经 `logger.Init(cfg, fields...)` 注入进程级全局字段；可跨区服的 `game` worker 中 `serverId` 非进程常量，改由 `Log()` 对实现了 `ServerIDCarrier` 的 Actor（如 `Player`）在 Actor 级注入。
- 跨 goroutine（如 `persist` 后台回调、`mongobd` 消费协程）需在 Actor goroutine 内提前派生带 `trace_id` 的 logger，避免读取到错误的 ambient traceId。

### 5.10 新增启动 / 停机步骤

- 编排库：`ggskit/infra/app`（`Task{Name, Run}` 有序列表）
- 服务接线：`app/<service>/internal/app/app.go` 的 `Start()` / `Stop()` 任务列表
- 模块级钩子：`internal/base/lifecycle`，各模块在 `init` 中 `Register(lifecycle.BeforeStart, cb)` 注册

约定：

- 启动步骤按依赖顺序排列（基础设施 → actor → cluster → http）。
- 停机步骤与启动大致逆序，遵循「先摘流（http / listen / readiness）→ 停 actor → 停存储 → 停 cluster」。
- 启动 fail-fast，停机 best-effort；停机步骤内部不做中断，错误经编排器 `OnError` 通告。
- 流程函数在调用 `Start` / `Stop` 时传入，不在库内预先注册。

### 5.11 新增 / 修改监控指标与告警

指标落点按归属选择：

- Actor 通用指标（数量 / 定时器 / RPC / Cast / 迁移 / 信箱积压）：属于通用能力，改 `ggskit/infra/actor/metrics`（实现 gactor 的 `ServiceMonitor` / `ServiceMailboxMonitor` 等），不要在本仓库本地化实现。
- 信箱容量与触发/复位水位线参数：`internal/infra/actor/actors/actors.go` 的 `mailboxParamsByCategory`（按 `category` 配置）。
- 请求量 / 处理耗时：`internal/infra/monitor`（`RequestObserver`），由 `internal/infra/actor` 在回复时回调采集。
- 慢请求日志：`internal/infra/actor/init.go` 的 `SlowRequestThreshold`，请求回复时耗时超阈值记 `slow actor request` 慢日志（含 `category` / `message` / `duration`，自带 `id` / `trace_id`）；`app/game` 侧对应 `[Actor] SlowRequestThreshold` 配置（见 §7）。
- `mongobd` 后台队列深度：`internal/infra/mongobd/metrics.go`（`GaugeFunc` 抓取时读 `QueueStats()` / 回调队列长度）。
- panic 上报：`internal/infra/actor` 的 `PanicObserver` / `ReportPanic`（业务层 recover 拦截后补报；见 §5.9）。

接线与配套：

- 注册表在 `app/<service>/internal/app` 的 `metrics` 启动步骤统建，Actor / 请求 / mongobd 指标共用同一注册表暴露 `/metrics`，由 `EnableMetrics` 开关控制。
- 告警规则 / 看板放 `docker/dev/monitoring/prometheus/rules/*.yml` 与 `docker/dev/monitoring/grafana/dashboards/*.json`（目录整体挂载，新增文件即被加载）；`app/game` 运维手册见 `docs/ops/actor-mailbox-runbook.md`。

### 5.12 修改逻辑服↔物理服映射（合服搬迁）

- 解析器：`internal/infra/servermap`（Mongo 权威 + Redis 版本号 `servermap:version`）。
- 权威 repo：`internal/infra/mongo/repo/server.go`（`SetServerHost` / `MigrateHost`）。
- 写入路径：`app/platform/internal/handlers/server.go`（`/server/set-host` 单条归属 / `/server/migrate-host` 按物理服批量搬迁）。
- 透传路径：`app/login/internal/handlers/character.go` 将 `HostId` 写入登录 token；`app/agent/internal/infra/agent/hook_login.go` 按 `HostId` 选点。
- game 路由：`internal/infra/actor/component.go` 的 `getActorNodeGroup` / `resolveHost`。

变更映射来源时，写入路径与各读取路径（login token / agent 选点 / game 路由）必须一起更新。

### 5.13 新增 / 修改跨服玩法（world 服务）

- 服务骨架：`app/world`（`main.go` + `internal/app` 接线；全局单例，`NodeName` 由 `ServerID` 推导）。
- 中心化 Actor：`internal/infra/actor/actors/worldchatmgr.go`（`CategoryWorldChatMgr`，固定节点路由到 `world/<WorldServerID>`）。
- 服务内 handler / 编排：`app/world/internal/handler` / `app/world/internal/systems`。
- 参与服侧接入：`game` 侧 `systems.Chat` 路由 + handler（世界频道发送 / 历史 / 消息广播）。
- 跨服协议：`internal/infra/actor/protocol/protos/s2s`（C2S 玩家可见消息仍在 `c2s`）；改协议后执行 `make protos`。
- 数据落库：world 私有库（`consts.WorldDBName`），与 `game_<逻辑服ID>` 解耦。

跨服扇出没有集群级节点枚举 API，统一走「参与服主动注册清单」（见 §4.3）。

### 5.14 玩家转服（离线）

转服 = 改变玩家的**逻辑服归属**（`serverID`），与合服搬迁（物理服维度、不搬数据，见 §5.12）不同。

- 接口：`platform` `POST /character/transfer`（`{character_id, from_server_id, to_server_id}`）。
- 编排：`app/platform/internal/handlers/character_transfer.go`（步骤：参数校验 → 读取角色 → 幂等判断 → 归属校验 → 获取登录锁 → 在线校验 → 跨库复制 → 归属转移 → 角色归属条件更新）；路由与 handler 在 `app/platform/internal/handlers/character.go`。
- 请求 / 响应模型：`app/platform/internal/models/httpproto/character.go`。
- **并发保护（关键）**：转服复用 agent 登录握手 / login 签发 token 的**同一把 per-UID 登录锁**（`internal/utils.LoginLockKey`，key 前缀 `internal/base/consts.LoginLockKeyPrefix` = `agent_login_lock:`），`platform` 经 `character.AccountID → Account.UID` 解析锁 key。转服持有该锁期间，玩家无法完成登录握手、也无法签发基于旧归属的 token；**持锁后再校验离线**，覆盖「读取角色 ~ 加锁」之间玩家上线的窗口（见 §4.1）。`platform` 经 `app.RedisClient()` 暴露 Redis；`login` 侧 `handleCharacterLogin` 同锁（见 §5.7）。
- 跨库复制：`app/platform/internal/infra/repo/player.go`（[`game_<源>`](file:///Users/godyy/work/go/godyy/ggs/app/platform/internal/infra/repo/player.go) → `game_<目标>`，读源文档原样按 `_id` upsert，幂等）。
- 库名拼装：`internal/infra/actor/model/db.go` 的 `GameDBName(serverID)`（避免硬编码 `game_%d`）。
- 账号反查：`internal/infra/mongo/repo/account.go` 的 `GetAccountByID`（解析登录锁 key 所需 UID）。
- 角色归属 repo：`internal/infra/mongo/repo/character.go` 的 `UpdateCharacterServerID`（条件更新，仅当当前归属为 `fromServerID` 时改，返回是否更新，用于并发 / 幂等判断）。
- 稳定归属：`ServerStore`（`ggskit`），`platform` 经 `app.ActorServerStore()` 暴露。
- 在线判定：以 `Registry` 的运行时位置判断角色是否在线（存在有效位置即拒绝转服），**持锁后校验**；不做强制删位置（`UnregisterActor` 需 NodeId+LeaseId 匹配，`platform` 无租约）。
- 单测：`app/platform/internal/handlers/character_transfer_test.go`（注入 fakes，覆盖参数校验 / 归属不符 / 在线拒绝 / 加锁失败 / 成功步骤顺序与持锁释放 / 幂等不取锁 / 复制失败 / 并发更新失败）。
- 集成测试（`//go:build integration`）：`app/client/internal/mode/character_transfer_test.go`（离线转服 E2E：源库落盘 → 转服 → 跨库复制 + 归属转移 + 幂等重放；在线拒绝转服；per-UID 登录锁在 login / platform 间互斥）。

约束：

- 仅支持**离线转服**；在线跨服迁移（热迁移中修改 `serverID`）明确不做（受 gactor 能力限制，`ServiceMigrationPlanner` 只能按 Actor 选目标节点、无法指定目标逻辑服）。
- 转服流程幂等：重复执行时，若角色已归属目标逻辑服，仅校正稳定归属后返回。
- 转服必须与登录互斥：转服 / 登录握手 / 签发 token 三者共用 per-UID 登录锁（`utils.LoginLockKey`），锁 key 禁止在各服务重复拼装；转服持锁期间跨库复制可能超过锁过期时间，需后台续租（`redisLoginLock`）。

### 5.15 安全与限流

安全改动落点

- **token 防重放（jti）：`app/agent/internal/infra/agent/hook_login.go`：`parseLoginToken` 委托纯函数 `doParseLoginToken(tokenKey, stage, token)` 解析 JWT 的 `jti` / `exp`，登录流程中经 Redis `SETNX token_jti:<jti>`（TTL = token 剩余有效期）标记一次性使用，重放返回 `ECInvalidToken` 并断开；建立 Player 连接前失败释放 jti 允许重试，连接成功后保留至自然过期；Redis 异常降级放行不阻塞登录。配置开关 `[Security] EnableJtiReplayProtection`。
  - key 前缀见 `internal/base/consts.TokenJtiKeyPrefix`，禁止各服务重复拼装。
  - `doParseLoginToken` 提取为不依赖 Agent / app / logger 的纯函数，便于 fuzz 测试。
- **agent 连接限流**：`app/agent/internal/app/listen.go` 的 `connLimiter`（全局最大连接数 `MaxConnections` + 单 IP 最大连接数 `MaxConnsPerIP`，`<=0` 表示不限制），`handleConn` 入口 `acquire`、`defer release`；`acquire` 采用 Add-then-check-rollback，单 IP 计数归零后从 `sync.Map` 删除避免内存泄漏；超限关闭连接。配置段 `[Conn]`。
- **HTTP 层限流**：`app/login/internal/handlers/middleware/ratelimit.go` 与 `app/platform/internal/handlers/ratelimit.go` 各有 `RateLimit` Gin 中间件，按 IP 令牌桶（`internal/base/ratelimit.IPManger`），配置段 `[RateLimit]`（`Enable`/`Rate`/`Burst`），超限返回 429；限流器用 `sync.Once` 懒加载保证并发安全。
- **agent 消息频率限制**：`app/agent/internal/infra/agent/agent.go` 的 `Agent.rateLimiter`，`readLoop` 每收一条消息 `Allow()`，超限断开；配置段 `[MsgRateLimit]`。
- **聊天防刷**：`app/game/internal/systems/chat.go` 的 `PlayerSendMsg` 入口校验内容长度（`gdconf.Global().ChatMsgMaxLen`）与发言间隔（`gdconf.Global().ChatMinInterval`，`Player.LastChatAt`），超限返回 `ECChatContentTooLong` / `ECChatTooFrequent`（错误码 2015/2016，见 §6 错误码段位）。
- **协议 fuzz 测试**：对三个协议解析入口编写 Go fuzz test，验证任意输入不会导致 panic / 越界 / 死循环：
  - `codecc2s.DecodeMessage` — `internal/infra/actor/protocol/registry/c2s/decode_fuzz_test.go`
  - `PacketReadWriterWithCryptor.ReadAndDecryptPacket` — `internal/base/net/packet_fuzz_test.go`（`net.Pipe` + mock decryptor）
  - `doParseLoginToken` — `app/agent/internal/infra/agent/login_fuzz_test.go`
- **服务端权威校验**：在各 handler 入口对客户端输入做最小必要校验（不信任客户端字段），通用纯函数见 `internal/utils/validate`（`RuneLen` / `RuneLenIn` 按**字符数**计长度，`NotBlank` / `Visible` 拒绝空串与不可见字符，`InRange` 数值范围）：
  - 道具：`app/game/internal/handler/player/item.go` 的 `handleUseItem` 校验数量上限（`gdconf.Global().ItemUseNumMax`）与道具存在性（`gdconf.TblItem().ByID`），超限 / 不存在返回 `ECInvalidParam` / `ECItemNotExists`。
  - 玩家名称：`handleModifyName` 校验非空 + 长度（`gdconf.Global().PlayerNameMinRune` / `PlayerNameMaxRune`）+ 可见字符，返回 `ECInvalidParam`。
  - 聊天室名称：`handleCreateGroupChatRoom` 校验群名长度（`gdconf.Global().ChatRoomNameMaxRune`）+ 可见字符，返回 `ECInvalidParam`。
  - 聊天内容长度按字符数（`validate.RuneLen`）而非字节数，避免中文被高估。
  - 上述可调阈值统一放 `gdconf` 全局配置表（`Global` 表，源头 `excels/Global.xlsx`），不放 `internal/base/consts`（见 §3.8）。

---

## 6. 协议与生成代码

协议目录：

```text
internal/protocol
├── protos      # 可编辑 .proto 源文件
├── pb          # 生成代码，不手工编辑
├── registry    # 协议注册表，部分文件为生成物
└── tools       # 生成工具
```

Actor 协议（C2S/S2S）目录：

```text
internal/infra/actor/protocol
├── protos      # 可编辑 .proto 源文件
├── pb          # 生成代码，不手工编辑
├── registry
│   ├── c2s            # C2S 注册表（包含生成的 register.go）
│   ├── s2s            # S2S 注册表（包含生成的 register.go）
│   ├── descriptor.pb  # 协议描述符集（--include_source_info，供 gen_errcode 取枚举注释）
│   └── pid.lock.json  # 协议 PID / 字段签名锁（向后兼容基线）
└── tools       # 生成工具（gen_register / gen_pidlock）
```

规则：

- 修改 `.proto` 源文件，不直接改 `.pb.go`。
- 不直接改带有 `Code generated ... DO NOT EDIT.` 的文件。
- 修改协议后执行 `make protos`（同时刷新 PID 锁与 `docs/ops/error-codes.md`）。
- 保持 C2S / S2S 注册与 proto 定义一致。
- 协议向后兼容：禁止删除 / 改名 / 重编号已有消息、字段、枚举值（会静默改变 PID 或字段签名）。改协议后执行 `make check-proto-compat` 校验。规则见 `docs/ops/protocol-compat.md`；版本协商见 `docs/ops/protocol-version-negotiation.md`。

### 错误码登记

错误码分两类载体，均纳入集中登记与 CI 门禁（汇总见 `docs/ops/error-codes.md`）：

- **Actor 协议侧**：proto 枚举 `common.ErrCode`（`internal/infra/actor/protocol/protos/common/error.proto`）。
  - 各系统占用独立**段位**（通用 `[0,999]` / 道具 `[1000,1999]` / 聊天 `[2000,2999]`），值必须落在段位内且全局唯一。
  - 新增系统需在 `error.proto` 追加段位注释，并同步 `docs/ops/error-codes.md` 的段位表与工具 `internal/tools/gen_errcode` 的 `errCodeSegments`。
- **HTTP 服务侧**：各服务 `app/<service>/internal/base/errs/errcode.go`（`const` 块 + `errCodeStrings` 映射）。
  - 各服务为**独立命名空间**（跨服务可重叠）；服务内要求值唯一，且每个 `const` 与 `errCodeStrings` 一一对应。

约定：

- `docs/ops/error-codes.md` 为**工具生成物**，不要手工编辑；随 `make protos` 刷新，生成工具 `internal/tools/gen_errcode`。
- 校验错误码登记（值唯一、落段位、`const` 与映射一致）执行 `make check-errcode`（CI 同名步骤）。

### gdconf（导表生成代码）

目录：`internal/gdconf`

规则：

- 文件头包含 `Code generated by gexcels; DO NOT EDIT.` 的文件不要手工编辑。
- 允许手工扩展的代码只放在 `*_ext.go`。
- 需要更新时，执行 `make gen_gdconf` 重新生成并格式化代码。

### gdconf 加载后处理函数（AfterLoad）

用途：在配置表加载完成后，构建二级索引 / 派生数据（例如按等级分组、按 id 建反查表等），避免运行期反复扫描。

约定：

- 只能写在 `internal/gdconf/*_ext.go` 中。
- 通过 `RegisterAfterLoadFunc(tableName, func() error { ... }, priority)` 注册。
- 会在 `gdconf.Load(...)` 完成所有表加载后执行；如果走 `gdconf.LoadTable(...)`，只会执行被加载表的 after-load（按 `priority` 从小到大执行）。

推荐写法：

```go
package gdconf

import "sync/atomic"

var levelOfItems atomic.Value

func init() {
	RegisterAfterLoadFunc(TblNameItem, func() error {
		v := make(map[int32][]*Item)
		for _, item := range TblItem().All() {
			v[item.Level] = append(v[item.Level], item)
		}
		levelOfItems.Store(v)
		return nil
	}, 0)
}

func GetLevelOfItems(level int32) []*Item {
	return levelOfItems.Load().(map[int32][]*Item)[level]
}
```

注意点：

- after-load 里只做“纯计算 + 存结果”，不要做网络 IO 或依赖不稳定外部资源。
- 数据结构需并发安全：推荐 `atomic.Value` / `atomic.Pointer` 持有只读 map/slice，写一次后只读访问。
- `priority` 越小越先执行；当多个表之间存在派生依赖时，用 `priority` 明确顺序。

---

## 7. 配置与启动

配置模式：

- 各服务配置结构：`app/<service>/internal/base/config`
- 服务 env 封装：`app/<service>/internal/base/env`
- 通用 flags / env 基础能力：来自 `ggskit`

约定：

- `-config-path` 指定 TOML 配置。
- `agent` 和 `game` 要求 `env-server-id`。
- `world` 为全局单例，要求 `-env-server-id=1`（必须等于 `consts.WorldServerID`，否则构造期 fail-fast），gdconf 版本经 `-env-gdconf-version` 指定（默认 `dev`）。
- `game` 派生 DB 名：`game_<serverId>`。
- `world` 私有 DB 名：`world`（`consts.WorldDBName`）。
- `game` 的 gdconf 版本经 `-env-gdconf-version` 指定（默认 `dev`），版本库名为 `gdconf_<version>`（前缀见 `consts.GdConfDBPrefix`，由 `utils.GdConfDBName` 拼装）。
- `game` 的 `[Actor] SlowRequestThreshold` 控制慢请求日志阈值（`<=0` 关闭，见 §5.11）。
- **安全与限流配置**：
  - agent `[Security] EnableJtiReplayProtection`：token 防重放开关（dev / docker dev 默认开启）。
  - agent `[Conn] MaxConnections` / `MaxConnsPerIP`：全局最大连接数与单 IP 最大连接数（`<=0` 不限制，默认 10000 / 50）。
  - login / platform `[RateLimit] Enable` / `Rate` / `Burst`：HTTP 层按 IP 令牌桶限流（默认 Enable=true, Rate=10/s, Burst=20）。
  - agent `[MsgRateLimit] Enable` / `Rate` / `Burst`：单连接消息频率限制（默认 Enable=true, Rate=20/s, Burst=50）。
  - 聊天防刷 / 名称 / 聊天室名 / 道具数量等可调阈值来自 `gdconf` 全局配置表（`gdconf.Global()`：`ChatMsgMaxLen` / `ChatMinInterval` / `ChatRoomNameMaxRune` / `PlayerNameMinRune` / `PlayerNameMaxRune` / `ItemUseNumMax`），随 gdconf 热加载。
- registry / `ServerStore` 复用服务现有 Redis client，不新增重复客户端或配置源。
- 服务启动 / 停机流程由 `ggskit/infra/app` 编排，步骤在 `app/<service>/internal/app/app.go` 显式声明，不预先注册。

---

## 8. 验证建议

优先做贴近改动区域的验证。

当前本仓库较有价值的测试区域：

- `app/agent/internal/infra/router/*_test.go`
- `internal/infra/mongobd/*_test.go`
- `internal/infra/servermap/*_test.go`
- `internal/infra/actor/*_test.go`
- `app/game/internal/app/migration_test.go`
- 协议解析 fuzz：`internal/infra/actor/protocol/registry/c2s/decode_fuzz_test.go` / `internal/base/net/packet_fuzz_test.go` / `app/agent/internal/infra/agent/login_fuzz_test.go`

常用命令：

```bash
go test ./...
go test ./app/agent/internal/infra/router ./internal/infra/mongobd
```

运行协议 fuzz 测试（仅 seed corpus，不做实际模糊）：

```bash
go test -run='Fuzz' ./internal/infra/actor/protocol/registry/c2s/... ./internal/base/net/... ./app/agent/internal/infra/agent/...
```

实际模糊测试（指定时长）：

```bash
go test -fuzz=FuzzDecodeMessage -fuzztime=30s ./internal/infra/actor/protocol/registry/c2s/...
go test -fuzz=FuzzReadAndDecryptPacket -fuzztime=30s ./internal/base/net/...
go test -fuzz=FuzzDoParseLoginToken -fuzztime=30s ./app/agent/internal/infra/agent/...
```

如果改了协议：

```bash
make protos                 # 重新生成协议、PID 锁与错误码登记文档
make check-proto-compat     # 校验协议向后兼容
make check-errcode          # 校验错误码登记
go test ./...
```

如果改了接线或启动逻辑，应验证对应应用能用 dev 配置和预期 flag 启动。

本地依赖：

- Redis
- MongoDB
- etcd

本地环境：

```bash
docker compose -f docker/dev/docker-compose.yaml up -d
```

常用启动命令：

```bash
go run ./app/platform
go run ./app/login
go run ./app/game -env-server-id=1
go run ./app/agent -env-server-id=1
go run ./app/world -env-server-id=1
make run_client
```

压测与基准：

```bash
make run_robot             # 机器人压测, 结果落盘 bench/last.json + bench/last.csv
make bench-update-baseline # 将最近一次结果固化为基线 bench/baseline.json
make bench-verify          # 校验结果是否满足阈值, 并与基线做回归比对
```

压测参数、报告字段与门禁阈值说明见 `docs/ops/bench-runbook.md`。

---

## 9. 高风险区域

以下区域不要轻易修改：

- `internal/utils/node.go`
- `internal/infra/actors`
- `app/game/internal/app/actor.go`
- `app/game/internal/app/cluster.go`
- `app/agent/internal/infra/router/nodeselector.go`
- `internal/protocol/pb`
- `internal/protocol/registry/*_register.go`

风险原因：

- 影响多个服务共享行为。
- 承载节点身份、路由、Actor 定义或协议兼容性。
- 小改动可能破坏启动、路由、注册或协议解码。

如果必须修改：

- 控制改动范围。
- 保持既有不变量。
- 增加贴近改动点的验证。

---

## 10. 风格约定

- 保持共享层薄，不要过度设计。
- 命名追求精确且精简。
- 优先直接数据流，避免不必要抽象。
- 通用策略放 `ggskit`，项目策略放本仓库。
- 服务业务优先放服务内，不要过早上提到根级 `internal/`。
- 不要把服务特有策略塞进通用基础设施。
- 不要用宽泛运行期 fallback 掩盖接线错误。
- 如果下层已经持有事实来源，不要重复缓存状态。
- 业务日志统一携带 `trace_id`（`ActorLog` / `CtxLog` / `<actor>.Log()`），跨 Actor 出站走 `internal/infra/actor` 语法糖透传 traceId。
- 同步 Actor handler 的 panic 由 `internal/infra/actor/handler` 的 dispatch 层统一 `recover`（回复 `ECInternalError` + 经 `PanicObserver` 上报），新增 handler 不要自行 `recover`；异步 handler 回调路径的 panic 目前不由该层覆盖。

---

## 11. 完成前检查

提交或结束任务前确认：

- 改动落点是否正确：服务层、根级 `internal/`，还是 `ggskit`？
- 是否保持服务器节点 `NodeName = ServerId`、worker 节点 `NodeName = workerID` 的推导规则？
- 是否保持固定节点优先于分组路由？
- 是否保持 `Registry` 与 `ServerStore` 职责分离？
- 逻辑服↔物理服映射是否保持 Mongo 权威 + Redis 版本号，且写入路径与各读取路径（login token / agent 选点 / game 路由）一致？
- 是否避免直接修改生成协议文件？
- 如果改了接线，是否验证启动或相关集成行为？
- 如果改动看起来通用，是否确认它是否应该放到 `ggskit`？
- 是否避免新增宽泛运行期兜底逻辑？
- 若改动涉及 Actor 迁移，`OnMigrateOut` / `OnMigrateIn` 是否保持幂等？
- 是否避免在热点路径用 `CtxK` 暂存大对象，或引入无必要的泛型特化？
- 新增 / 修改日志是否使用带 `trace_id` 的日志实例？出站消息是否经语法糖透传 traceId？
- 新增 / 修改 Actor handler 是否避免自行 `recover`（panic 已由 handler 层统一兜底并上报）？
- 新增启动 / 停机逻辑是否经 `ggskit/infra/app` 编排，且停机遵循「先摘流 → 停 actor → 停存储」？
- `consts` 包是否只含常量定义（无任何方法 / 函数），基于常量的派生方法是否放在对应 `utils` 库？
- `consts` 包内是否按领域分文件组织（未把所有常量堆进单个 `consts.go`），新增常量是否归入对应领域文件？
- 常量归属是否正确：可配置更改的放配置表（`gdconf.Global()`），全局固定不变的才放 `consts`（见 §3.8）？
- 若改动涉及持久化数据模型结构：是否嵌入 `model.Versioned`（而非自有 `Version` 字段）？是否通过 `model.FixPlan` + `model.ApplyFixes` 实现迁移（不自行写 for 循环）？fix 函数是否幂等、空跑返回 false、不依赖外部 IO？
- Actor `OnStart` 是否在加载模型后调用 `FixVersion()`，且仅在返回 true 时 `SetAllDirty()`（见 §3.9）？
- 脏数据修复工具是否复用模型的 `FixVersion()`（不另起一套迁移逻辑）？写库前是否经过 `scan → backup → fix(-apply) → verify` 流程？
- 备份恢复脚本是否与库类型解耦（接受 `-db <任意库名>`，不硬编码 `game_` 前缀）？game 库便捷封装（`backup-server` / `restore-server`）是否在 Makefile 层推导 `game_<server_id>`，而非脚本内拼接？
