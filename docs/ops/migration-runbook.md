# Actor 动态迁移 Runbook

> 配套：告警规则见 `docker/dev/monitoring/prometheus/rules/actor_migration.yml`；
> 端到端用例与验收标准见 `docs/dynamic_migration_e2e_test.md`；
> 自动化回归见 `app/client/internal/mode/migration_test.go`（`make test-integration`）。
>
> 迁移实现：`app/game/internal/app/migration.go`（HTTP 管理接口 + 状态机）与
> `internal/infra/actor/migration.go`（worker 就绪记录 / 迁移存储）。

## 1. 关键指标

仅 `app/game`（固定节点与 worker）暴露 `/metrics`（`EnableMetrics=true`）。统一命名空间为 `ggs`。

| 指标 | 类型 | 含义 |
| --- | --- | --- |
| `ggs_migration_action_total{action}` | Counter | 迁移运行时事件计数（见下表动作） |
| `ggs_migration_converged_seconds` | Histogram | 迁移收敛耗时（秒），仅收敛完成时采样 |

`action` 取值：`start` / `wait_for_slot` / `retry` / `takeover_success` / `takeover_failure` /
`forward_success` / `forward_failure` / `forward_busy` / `control_denied` / `converged` / `finalized`。

排查迁移进度还可直接读 Redis：

| Key | 类型 | 含义 |
| --- | --- | --- |
| `actor:migration:worker:<nodeId>` | Hash | worker 就绪记录（`instance_id` / `build_version` / `protocol_version` / `state` / `migration_id`） |
| `actor_reg:<category>:<id>` | Hash | Actor 运行时位置（`node_id` / `lease_id` / `revision`） |

`state` 取值：`standby`（未接入）/ `serving`（正常服务）/ `receiving`（作为迁移目标接收中）/ `draining`（作为源正在迁出）。

## 2. 告警含义与处置

| 告警 | 级别 | 含义 | 处置方向 |
| --- | --- | --- | --- |
| `ActorMigrationTakeOverFailure` | critical | 目标端接管/恢复失败 | 检查目标节点状态与日志，确认 actor 是否滞留在迁移态 |
| `ActorMigrationForwardFailure` | warning | 迁移期业务消息转发失败（有丢消息风险） | 检查源/目标连通性与 `actor_migration` 日志 |
| `ActorMigrationForwardBusy` | warning | 转发背压被拒 | 目标端过载，降低迁移并发 |
| `ActorMigrationControlDenied` | warning | 迁移控制包来源校验失败 | 核对迁移控制消息来源是否合法 |
| `ActorMigrationRetry` | warning | 频繁重试（槽位不足/目标未就绪） | 检查并发槽位与目标 `standby` 状态 |
| `ActorMigrationSlowConverge` | warning | 迁移收敛 P95 偏高 | 检查转发时延与落盘压力 |

**迁移并发调参**：`app/game` 配置 `[Migration]` 的 `MaxConcurrentActors`（单批迁移 Actor 数）与
`MaxConcurrentForwards`（并发转发上限）。频繁出现 `ActorMigrationForwardBusy` 时下调；吞吐吃紧时结合压测上调。

## 3. 滚动更新操作手册

目标：在不中断玩家请求的前提下，将某 worker 上的 Actor 迁走并下线该实例，再以新版本拉起。

以源 `w1`（serving）→ 目标 `w2`（standby）为例：

1. **确认目标就绪**：目标节点 `state=standby`，且 `/admin/migration` 无进行中的迁移。
2. **发起迁移**（对源 `w1` 调用）：
   ```bash
   curl -sS -X POST http://<w1-admin>/admin/migration/start \
     -H 'Authorization: Bearer <AdminToken>' -H 'Content-Type: application/json' \
     -d '{"targetNodeIds":["game-worker/w2"]}'
   # 期望 202 Accepted
   ```
   发起后源 `w1` 进入 `draining`，目标 `w2` 进入 `receiving`；迁移期源端仍驻留并**转发**业务流量。
3. **等待收敛**：轮询 `GET /admin/migration`，直至 `Converged=true`；目标 `w2` 转为 `serving`。
   同时确认 `ggs_migration_action_total{action="takeover_failure"|"forward_failure"}==0`。
4. **结束转发**：`POST /admin/migration/finish-forward`（期望 200）。
5. **收尾清理**：`POST /admin/migration/finalize`（期望 200），源端迁移状态被清理。
6. **下线实例**：停止 `w1`。优雅停机按「摘流 → 停 actor → 停存储」执行，
   其中 `stopWorkerReadiness` 以 `instance_id` CAS 删除就绪记录（未删则 `ReadinessTTL` 到期自然清理）。
7. **拉起新版本**：以新 `BuildVersion` 启动同节点；新实例以新 `instance_id` 覆盖就绪记录。
   已迁走的玩家在 Registry 中指向 `w2`，**不会被回迁**，新实例仅承接新流量。

> 关键不变量：迁移三阶段（接管 → 转发 → 清理）由**冻结计划**驱动、租约保证幂等；
> 停机 ≠ 迁移收敛。务必在 **finalize 完成后再停源实例**，避免转发窗口被提前打断。

## 4. 缩容 / 下线操作手册

缩容与滚动更新共用同一流程，差别仅在「下线后不再拉起」：

1. 选定待下线节点（源），确认其 `state=serving` 且承载的 Actor 已可迁走。
2. 选择目标节点（`standby`），按 §3.1~§3.5 迁移并 finalize。
3. 确认 `GET /admin/migration` 收敛、源端已无驻留 Actor（`TrackedActorCount` 反映计划内 Actor，
   收敛后应全部 `Phase=migrated`）。
4. 停止源实例。校验 `actor:migration:worker:<源>` 已删除或到期。
5. 缩容后如需模型「一个源迁至多个目标」（如 `w1 -> w2 + w4`），在 `start` 的 `targetNodeIds`
   传入多个目标即可，规划器按 Rendezvous 一致性哈希为每个 Actor 选定目标（与 agent 选点同算法）。

## 5. 排查步骤

1. **看事件计数**：`ggs_migration_action_total` 按 `action` 判断是接管、转发还是控制包出问题。
2. **看收敛耗时**：`ggs_migration_converged_seconds` 判断是否拖尾，结合 `forward_*` 与落盘队列。
3. **看就绪与位置**：直接读 Redis 的 `actor:migration:worker:<nodeId>` 与 `actor_reg:<cat>:<id>`，
   确认各节点 `state` 与 Actor `node_id` 是否符合预期（迁移中源端 `draining`、目标 `receiving`）。
4. **看日志**：搜索 `actor_migration` 相关日志，按 `trace_id` 串起迁移控制的完整链路。
5. **常见异常**：
   - `start` 返回 **400**：目标为空/自身/非 worker/节点不存在/非 `standby`/版本不兼容（校验在发起前完成，不改状态）。
   - `start` 返回 **409**：已有进行中的迁移或状态冲突。
   - 目标长期停留 `receiving`：多为转发/接管失败，检查 `takeover_failure` / `forward_failure`。

## 6. 本地启动与手动触发（dev）

```bash
docker compose -f docker/dev/docker-compose.yaml up -d
```

- 迁管理接口（仅 worker）：`http://localhost:22089`（w1）、`22090`（w2）、`22091`（w3）、`22092`（w4）。
- Bearer Token：dev 默认 `dev-migration-token`（`[Migration] AdminToken`）。
- Prometheus：http://localhost:9090 （`Alerts` 页可见 `ggs-actor-migration` 规则）。

自动化回归：

```bash
make test-integration   # 覆盖单目标迁移 / 一对多扩容 / 异常回滚 / 源下线 / 滚动更新
```
