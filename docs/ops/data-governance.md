# 数据治理（X-2）实施计划

> 范围：玩家数据结构版本化与升级迁移、备份恢复、脏数据修复工具。
> 对应 `docs/服务器架构发展建议.md` §X-2。
> 实现完成后，需将本计划中的**通用约定**同步沉淀到 `AGENTS.md`（见末尾「§8 后续：AGENTS.md 沉淀」）。

---

## 1. 现状与可复用地基

- 玩家模型已有版本位：`internal/infra/actor/model/player/player.go` 的 `Version`，登录时写
  `consts.VersionInit=1`，但**没有升级函数**。
- `internal/infra/actor/model/chat/room.go` 已有成熟范式：`RoomVersionCur` + `fixVersionFuncs`
  + `FixVersion()`，在 `app/game/internal/systems/chat.go` 加载后调用。
- 加载路径 `persist.LoadModel` 只做反序列化，无迁移钩子；`InitPlayer` 只在未初始化时初始化。
- 存储：`game_<逻辑服ID>` 的 `players` / `chatrooms` / `singletons`；平台侧 `platform` 库。
- 工具体系已有范式：`internal/tools/<name>/main.go` + Makefile 目标。
- gdconf 约定：配置**只增不删**，下线走标记字段。迁移函数可直接读当前 gdconf，无需版本对齐；
  判定「配置是否已下线」用标记字段，不用「是否存在」。

## 2. 总体思路

单一事实源 + 三段式：

```
版本常量 + FixPlan + ApplyFixes(通用循环)  ──┬─→ 在线：Actor.OnStart 加载后 FixVersion（变更才写回）
（internal/infra/actor/model/version.go）   └─→ 离线：dbrepair 工具复用同一函数（scan / fix / verify）
备份恢复 ─→ mongodump/mongorestore 封装（整库灾备） + 可选单玩家 JSONL 导出
```

核心原则：**升级函数只写一份**，在线与离线工具共用；模块只需填写「版本常量 + FixPlan + 一行
FixVersion + 具体 fix 函数」，工作流本身零重复。

---

## 3. 通用版本迁移抽象

### 3.1 抽象层

新增 `internal/infra/actor/model/version.go`：

```go
// Versioned 嵌入到需要版本迁移的模型中, 自带版本字段与 bson tag.
// 模型只需 inline 嵌入, 无需再单独声明 Version 字段.
type Versioned struct {
    Version int32 `bson:"version"`
}

// FixPlan 版本迁移计划, 每个模块持有一个包级实例.
// T 为模型指针类型, 便于 fix 函数直接操作模型.
type FixPlan[T any] struct {
    Cur   int32                       // 当前最新版本号
    Fixes map[int32]func(T) bool      // key = 目标版本号(执行后 Version 变为 key)
}

// ApplyFixes 通用版本迁移循环.
// 从当前版本逐档递增到 Cur, 每档调用对应 fix;
// 返回是否发生任何变更(供调用方决定是否写回).
func ApplyFixes[T any](v *Versioned, target T, plan FixPlan[T]) bool
```

`ApplyFixes` 天然覆盖所有边界：

| 场景 | 行为 |
| --- | --- |
| `Version == Cur` | 循环不进，`fixed=false`，不写回 |
| 跨多版本（V1 → VCur） | 逐档递增，每档 fix 按序执行 |
| `Version > Cur`（代码回滚） | 循环不进，不修改、不覆盖，仅由调用方告警 |
| 某版本号无 fix | 跳过，版本号照样递增（结构性占位版本） |

### 3.2 模块套用方式

以 player 为例：

```go
// 1. 嵌入 Versioned, 不再单独声明 Version 字段
type Model struct {
    model.ModelWithModules[int64] `bson:",inline"`
    model.Versioned               `bson:",inline"`
}

// 2. 版本常量(模块自治)
const (
    PlayerVersionInit = 1
    PlayerVersionXxx  = 2
    PlayerVersionCur  = PlayerVersionXxx
)

// 3. 迁移计划(包级 var, 无需注册中心)
var playerFixPlan = model.FixPlan[*Model]{
    Cur: PlayerVersionCur,
    Fixes: map[int32]func(*Model) bool{
        PlayerVersionXxx: fixPlayerXxx,
    },
}

// 4. 一行包装
func (p *Model) FixVersion() bool {
    return model.ApplyFixes(&p.Versioned, p, playerFixPlan)
}

// 5. 具体 fix 函数(唯一需要模块自己实现的业务逻辑)
func fixPlayerXxx(p *Model) bool { ... }
```

### 3.3 chat.Room 兼容

`Room` 已有自有 `Version` 字段与 `FixVersion`。**推荐统一范式**：把 `Room.Version` 替换为嵌入
`model.Versioned`，`FixVersion` 改为调用 `ApplyFixes`。序列化结果不变（字段名仍为 `version`），
行为等价。

### 3.4 调用方约定（OnStart）

各 Actor 的 `OnStart` 里统一一行：

```go
if p.Model.FixVersion() {
    p.SetAllDirty()   // 仅变更时置脏, 走延迟保存
}
```

---

## 4. 实施阶段与清单

### 阶段 0：约定先行（已完成）

- **文档**：本文件 `docs/ops/data-governance.md`（即当前文档）。
- 约定要点：
  - 版本纪律：`Version` 只前进不回退；`Version > Cur`（代码回滚场景）容忍不覆盖，仅告警。
  - fix 函数规约：幂等、空跑返回 false、不依赖外部 IO、可独立单测。
  - 写回策略：仅 `fixed==true` 时置脏；走延迟保存避免写放大。
  - 在线/离线并发：结构迁移建议停机或条件更新；纯字段回填可在线。
  - 操作流程：`scan(只读) → backup → fix(apply) → verify`。

### 阶段 1：玩家结构版本化与升级迁移（子项 A）（已完成）

| 项 | 文件 | 内容 |
| --- | --- | --- |
| 1.1 | `internal/infra/actor/model/version.go`（新） | `Versioned` 结构体 + `FixPlan[T]` + `ApplyFixes[T]` 通用循环 |
| 1.2 | `internal/infra/actor/model/player/player.go`（改） | `Version` 字段替换为嵌入 `model.Versioned` |
| 1.3 | `internal/infra/actor/model/player/migrate.go`（新） | 版本常量 + `playerFixPlan` + 一行 `FixVersion` + 具体 fix 函数 |
| 1.4 | `internal/infra/actor/actors/player.go`（改） | `OnStart` 中 `if p.Model.FixVersion() { p.SetAllDirty() }` |
| 1.5 | `internal/infra/actor/model/chat/room.go`（改） | 迁移到 `Versioned` + `ApplyFixes` 统一范式 |
| 1.6 | `internal/infra/actor/model/version_test.go`（新） | `ApplyFixes` 通用边界单测（==Cur / 跨多版本 / >Cur 回滚 / 无 fix 占位 / nil fix / fix 返回 false） |
| 1.7 | `internal/infra/actor/model/player/migrate_test.go`（新） | player `FixVersion` 单测（AtCur / AboveCur / 无 fix 递增 / Version 字段提升） |

实现要点：

- `ApplyFixes` 统一处理版本递增、nil fix 跳过、`fixed` 聚合、回滚容错（`Version > Cur` 不进循环）；
- 模块只需填写版本常量 + `FixPlan` + 一行 `FixVersion` + 具体 fix 函数，工作流零重复；
- chat.Room 迁移前后行为等价（版本递增逻辑、`fixRoomAddHistoryID` 不变），bson 字段名仍为 `version`；
- 写回仅在 `fixed==true` 时 `SetAllDirty()`，走现有延迟保存避免写放大；
- 验证：`go build ./...`、`go vet ./internal/infra/actor/...`、`go test ./...` 全绿。

### 阶段 2：脏数据巡检 / 修复工具（子项 C）

**新建** `internal/tools/dbrepair/main.go`。

| 参数 | 说明 |
| --- | --- |
| `-db` | 库名，如 `game_1` |
| `-coll` | 集合，`players` / `chatrooms` |
| `-mode` | `scan`（默认，只读报告）/ `fix`（写回）/ `verify`（校验） |
| `-apply` | 显式允许写库（fix 模式必带，否则 dry-run） |
| `-backup-out` | 写回前导出受影响文档到 JSONL |
| `-player-id` | 单玩家过滤（可选） |
| `-limit` | 处理条数上限（可选） |
| `-gdconf-version` | 加载的 gdconf 版本（默认 `dev`） |

执行流程：

```
加载当前 gdconf
  → 遍历集合文档
  → bson 反序列化为 model
  → 调用 FixVersion() / Validate()
  → scan: 仅报告 fixed/invalid 计数
  → fix: 条件更新 {_id, version:<旧>} $set<变更字段>
  → verify: 重新读取校验 version == Cur && Validate 通过
```

- **复用阶段 1 的 fixFuncs**，不重写一份迁移逻辑。
- 写回走**条件更新**避免与在线 Actor 竞争；建议结构迁移时该逻辑服停机。
- 输出 JSON 报告（仿 benchcheck 风格），便于 CI 巡检。
- chatrooms 直接调用已有 `Room.FixVersion()`。

Makefile 目标：

```makefile
dbrepair:
	go run ./internal/tools/dbrepair $(ARGS)
```

### 阶段 3：备份恢复（子项 B）

- **3.1 整库灾备（推荐，零代码）**：新建 `scripts/backup.sh` / `scripts/restore.sh`，封装
  `mongodump` / `mongorestore`，按逻辑服库粒度 `--db game_<server_id>`。
  Makefile 目标：`backup-server server_id=1`、`restore-server server_id=1 file=...`。
- **3.2 单玩家快照（可选，按需）**：扩展 `dbrepair` 的 `-backup-out` 直接输出 JSONL，不单独起工具。
  跨库复制可参考 `app/platform/internal/infra/repo/player.go`。

### 阶段 4：验证

| 验证项 | 命令/方式 |
| --- | --- |
| 迁移单测 | `go test ./internal/infra/actor/model/...` |
| 工具构建 | `go build ./internal/tools/dbrepair` |
| 全量回归 | `go test ./...` |
| 集成扫描 | 起 dev 环境后 `go run ./internal/tools/dbrepair -db game_1 -coll players -mode scan` |
| 全量编译 | `go build ./...` |

---

## 5. 落地顺序

```
阶段0 约定文档
  → 阶段1 版本化 + 通用抽象 + 在线钩子 + 单测
  → 阶段2 dbrepair 工具(scan → fix → verify)
  → 阶段3 备份脚本
```

阶段 1 与阶段 2 强耦合（共用 fixFuncs），建议连续交付；阶段 3 可独立并行。

## 6. 风险与注意

- **写放大**：`FixVersion` 写回可能触发全量 upsert，需延迟保存 + 仅 `fixed` 时置脏。
- **在线/离线并发**：结构迁移必须停机或条件更新；纯回填可在线。
- **不可逆**：迁移只前进，必须「先备份后 apply」。
- **gdconf 依赖**：迁移函数统一读当前 gdconf；判定配置下线用标记字段而非存在性，避免误修。

## 7. 待定决策点

1. 是否抽 `ApplyFixes` 泛化助手（本计划已采用，默认做）。
2. 备份粒度：整库 B1 优先，B2 单玩家导出是否本期做。
3. 是否给 player 增加 `Validate()` 与 scan 联动。
4. chat.Room 是否本期统一到 `Versioned` + `ApplyFixes` 范式（建议做，但可延后）。

---

## 8. AGENTS.md 沉淀（阶段 1 完成后已执行）

阶段 1 功能实现并验证通过后，已将以下通用约定写入 `AGENTS.md`：

1. **§3.9 数据模型版本迁移**（新增）：核心抽象（`model.Versioned` / `model.FixPlan[T]` / `model.ApplyFixes`）、模块套用范式、版本纪律、fix 函数规约、在线升级钩子、离线工具复用、bson 兼容性。
2. **§11 完成前检查**（补充）：新增 3 条检查项——模型结构改动是否走 `Versioned` + `FixPlan` + `ApplyFixes`；`OnStart` 是否调用 `FixVersion()` 且仅变更时 `SetAllDirty()`；修复工具是否复用 `FixVersion()` 并遵循 `scan → backup → fix(-apply) → verify` 流程。
