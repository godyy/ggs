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

### 阶段 2：脏数据巡检 / 修复工具（子项 C）（已完成）

**文件**：

- `internal/tools/dbrepair/main.go`：入口，参数解析、信号处理、流程编排。
- `internal/tools/dbrepair/model.go`：模型适配层，`modelTarget` 接口屏蔽 player / chatroom 构造与反序列化差异（player 必须用 `player.New` 构造使 `Modules` 携带 registry）。
- `internal/tools/dbrepair/repair.go`：核心流程，`scan` / `fix` / `verify` 三模式 + 条件更新写回 + JSONL 备份。
- `internal/tools/dbrepair/report.go`：报告结构与 JSON 输出。

| 参数 | 说明 |
| --- | --- |
| `-mongo-uri` | mongo 连接地址（必填） |
| `-db` | 库名，如 `game_1`（必填） |
| `-coll` | 集合，`players` / `chatrooms`（必填） |
| `-mode` | `scan`（默认，只读报告）/ `fix`（写回）/ `verify`（校验） |
| `-apply` | 显式允许写库（fix 模式必带，否则 dry-run） |
| `-backup-out` | 写回前导出受影响文档到 JSONL（fix -apply 时生效） |
| `-player-id` | 单玩家过滤（仅 players） |
| `-limit` | 处理条数上限（0 = 不限制） |
| `-gdconf-version` | 加载的 gdconf 版本（默认 `dev`） |
| `-gdconf-uri` | gdconf 所在 mongo（默认同 `-mongo-uri`） |

执行流程：

```
加载当前 gdconf(gdconf_<version>)
  → 遍历集合文档(cursor BatchSize=256)
  → bson 反序列化为 model(player 用 player.New 构造使 Modules 携带 registry)
  → classify: not_init / above_cur / unchanged / fixed
  → scan:   报告分类计数与明细
  → fix:    fixed 且 -apply 时, 备份原始文档到 -backup-out(JSONL),
            条件更新 filter={_id, version:<旧>} ReplaceOne 全量写回;
            MatchedCount==0 记 skipped(冲突)
  → verify: 重新加载后断言 version == Cur
```

实现要点：

- **复用模型 `FixVersion()`**：不实现第二套迁移逻辑，在线与离线完全一致。
- **分类函数 `classify`**：统一处理 not_init（player `Version==0`）、above_cur（`Version > Cur`，代码回滚不处理）、unchanged（`Version == Cur`）、fixed（`Version < Cur`，需迁移）。
- **写回用 `ReplaceOne` 全量替换**：player 的 modules 是嵌套结构，增量 `$set` 复杂；工具低频操作可接受写放大。
- **条件更新防竞争**：`filter = {_id, version: oldVersion}`，匹配数为 0 说明被在线 Actor 改过，记 skipped 不重试。
- **gdconf 加载失败不降级**：迁移函数可能依赖配置，直接 fatal。
- **报告输出到 stdout（JSON）**，错误/进度到 stderr，便于管道处理；明细最多保留 1000 条避免过大。
- chatrooms 直接调用已有 `Room.FixVersion()`。

冒烟验证（dev 环境 game_1）：

- `scan players`：total=N, unchanged=N（新数据均为 Cur=1），无 fixed/above_cur/not_init。
- `verify players`：verify_pass=N。
- `fix players`（dry-run）：dry_run=true, unchanged=N, written=0。
- `scan chatrooms`：total=9, unchanged=9。

Makefile 目标：

```makefile
dbrepair:
	go run ./internal/tools/dbrepair $(ARGS)
```

### 阶段 3：备份恢复（子项 B）（已完成）

- **3.1 整库灾备**：`scripts/backup.sh` / `scripts/restore.sh`，封装 `mongodump` / `mongorestore`，
  按指定库名导出 / 导入 BSON 归档（gzip 压缩）。**脚本与库类型解耦**，可备份 `game_<id>` / `world` / `platform` 等任意库。
  - 依赖 `mongodump` / `mongorestore` 在宿主机 PATH 中（dev 环境可经 `docker exec ggs_mongodb` 使用容器内工具）。
  - Makefile 目标（两层）：
    - 通用（任意库）：
      - `make backup-db db=game_1 [mongo_uri=...] [out_dir=./backups]` → `./backups/game_1_<timestamp>.bson.gz`
      - `make restore-db db=game_1 file=... [drop=true]`
    - game 库便捷封装（server_id → game_<server_id>）：
      - `make backup-server server_id=1`
      - `make restore-server server_id=1 file=... [drop=true]`
  - `drop=true` 会先删集合再恢复，默认仅 upsert。
- **3.2 单玩家快照**：复用 `dbrepair` 的 `-backup-out` 参数，写回前导出受影响文档为 JSONL，不单独起工具。

冒烟验证（docker ggs_mongodb 容器内）：

- `mongodump --db game_1 --gzip --archive`：成功导出 2163 文档（players 2152 + chatrooms 9 + singletons 2）。
- `mongorestore --nsInclude game_1.* --gzip --archive --drop`：2163 文档恢复成功，0 失败。
- `make backup-db db=world` / `make backup-server server_id=2`：命令组装正确，分别导出 `world` / `game_2`。

### 阶段 4：验证

| 验证项 | 命令/方式 | 结果 |
| --- | --- | --- |
| 迁移单测 | `go test ./internal/infra/actor/model/...` | 通过 |
| 工具构建 | `go build ./internal/tools/dbrepair` | 通过 |
| 静态检查 | `go vet ./internal/tools/dbrepair` | 通过 |
| 代码格式 | `gofmt -l internal/tools/dbrepair/` | 无输出 |
| 全量编译 | `go build ./...` | 通过 |
| 全量回归 | `go test ./internal/infra/actor/...` | 通过 |
| 集成扫描 | `dbrepair -db game_1 -coll players -mode scan` | total=N, unchanged=N |
| 集成校验 | `dbrepair -db game_1 -coll players -mode verify` | verify_pass=N |
| 集成 dry-run | `dbrepair -db game_1 -coll players -mode fix` | dry_run=true, written=0 |
| chatrooms 扫描 | `dbrepair -db game_1 -coll chatrooms -mode scan` | total=9, unchanged=9 |
| 备份脚本参数校验 | `scripts/backup.sh`（无参数） | 退出 1，提示必填参数 |
| 恢复脚本参数校验 | `scripts/restore.sh`（无参数） | 退出 1，提示必填参数 |
| 整库备份 | `mongodump --db game_1 --gzip --archive`（容器内） | 2163 文档导出成功 |
| 整库恢复 | `mongorestore --nsInclude game_1.* --gzip --archive --drop` | 2163 文档恢复，0 失败 |
| Makefile 目标组装 | `make backup-server server_id=1` | 正确组装命令（mongodump 需宿主机安装） |

---

## 5. 落地顺序

```
阶段0 约定文档（已完成）
  → 阶段1 版本化 + 通用抽象 + 在线钩子 + 单测（已完成）
  → 阶段2 dbrepair 工具(scan → fix → verify)（已完成）
  → 阶段3 备份脚本（已完成）
```

X-2 全部阶段已交付。阶段 1 与阶段 2 强耦合（共用 fixFuncs），阶段 3 独立。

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
