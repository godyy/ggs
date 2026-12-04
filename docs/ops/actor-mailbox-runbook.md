# Actor 信箱积压 Runbook

> 配套：指标定义见 `docker/dev/monitoring/prometheus/rules/actor_mailbox.yml`，看板见 `docker/dev/monitoring/grafana/dashboards/actor_mailbox.json`。
> Panic 相关：告警规则见 `docker/dev/monitoring/prometheus/rules/actor_panic.yml`，看板见 `docker/dev/monitoring/grafana/dashboards/actor_panic.json`。

## 1. 关键指标

仅 `app/game` 暴露 `/metrics`（`EnableMetrics=true`）。统一命名空间为 `ggs`。

| 指标 | 类型 | 含义 |
| --- | --- | --- |
| `ggs_actor_amount` | Gauge | 当前存活 Actor 数（按 `category`） |
| `ggs_actor_mailbox_high_water_total` | Counter | 普通信箱越过水位线次数（`category`） |
| `ggs_actor_mailbox_full_total` | Counter | 普通信箱已满、消息被拒次数（`category`） |
| `ggs_actor_pri_mailbox_blocked_total` | Counter | 优先信箱阻塞次数（`category`） |
| `ggs_actor_mailbox_length` | Histogram | 普通信箱长度分布（仅在越线/复位时采样，`category`） |
| `ggs_actor_request_total` | Counter | 请求量（`category`=`req/rpc`、`message`=消息类型名） |
| `ggs_actor_request_duration_seconds` | Histogram | 请求处理耗时（`category`、`message`） |

**重要**：`ggs_actor_mailbox_length` 只在越过/回落水位线时采样，不是实时容量占比。因此告警以 `full` / `blocked` / `high_water` 事件为主，`length` 仅用于观察积压幅度。

**下游佐证（mongobd 后台队列）**：落盘走 mongobd 后台 worker 池，队列深度单独暴露——`ggs_mongobd_queue_length` / `ggs_mongobd_queue_capacity`（worker 待执行队列）与 `ggs_mongobd_callback_queue_length` / `ggs_mongobd_callback_queue_capacity`（回调队列）。前者积压说明 Mongo 执行慢、后者说明回调消费慢；看板见 `docker/dev/monitoring/grafana/dashboards/mongobd.json`。

## 2. 告警含义与处置

| 告警 | 级别 | 含义 | 处置方向 |
| --- | --- | --- | --- |
| `ActorMailboxFull` | critical | 普通信箱满，消息被拒（有丢消息风险） | 立即扩容 / 限流 / 排查消费阻塞 |
| `ActorPriMailboxBlocked` | warning | 优先信箱阻塞 | 排查高优先消息突发或消费变慢 |
| `ActorMailboxHighWater` | warning | 信箱越过水位线（提示性） | 结合慢日志判断是否消费变慢 |
| `ActorPanic` | critical | Actor 处理消息发生 panic | 按日志 `handler panic recovered` 的堆栈与 `trace_id` 定位缺陷 |

**Panic 处置**：`ActorPanic` 来自 `ggs_actor_action_total{action="panic"}`。业务 handler 的 panic 由 `internal/infra/actor/handler` 的 `recoverHandler` 兜底——记录带堆栈与 `trace_id` 的日志、向请求方回复 `ECInternalError`（不再等到 RPC 超时）并补报 panic 事件；框架层（`actorHandleMsg` 等）的 panic 经 `monitorActorPanic` 计入同一指标。看板见 `docker/dev/monitoring/grafana/dashboards/actor_panic.json`（Panic 总数 / 按 `category` 分布）。排查步骤：

1. 在「GGS Actor Panic」看板按 `category` 确认是哪些 Actor 类别、是否集中在单一类别。
2. 按 `category` 与时间窗搜日志 `handler panic recovered`，读取堆栈定位到具体代码。
3. 用日志的 `trace_id` 串起该请求的完整链路，确认触发条件与输入。
4. 修复缺陷；`ActorPanic` 恢复为 0 后告警自动 resolved。

## 3. 排查步骤

1. **确认类别**：用告警的 `category` 定位是哪些 Actor（`player` / `server` / `chatmgr`）。
2. **看请求分布**：看板「请求量 / 请求处理耗时 P99」按 `message` 找拖慢消费的消息类型（按消息类型归因）。
3. **看慢日志**：搜慢请求日志（`slow actor request`，阈值由 `[Actor] SlowRequestThreshold` 控制），日志自带 `id` 与 `trace_id`，可按 `message` 聚合，并用 `trace_id` 串起全链路。
4. **区分灌入突增 vs 消费变慢**：
   - 请求量上升且积压上升 → 灌入突增（扩容 / 限流）。
   - 请求量平稳但积压上升 → 消费变慢（下游 DB / 锁 / 计算），此时看 `GGS Mongobd 后台队列` 看板确认积压是否落在落盘队列（worker / 回调）。

## 4. 水位线调参

各 `category` 的信箱容量与触发/复位水位线集中在 `internal/infra/actor/actors/actors.go` 的 `mailboxParamsByCategory`，调整后重新编译即可。

注意：`player` 容量较小（10），触发线过高会漏报、过低会放大 `high_water` 噪声，调整需结合压测。

## 5. 本地启动（dev）

```bash
docker compose -f docker/dev/docker-compose.yaml up -d
```

- Prometheus：http://localhost:9090 （告警规则 Alerts 页）
- Grafana：http://localhost:3000 （匿名 Admin，Dashboard 目录 `GGS` → `GGS Actor 信箱积压` / `GGS Mongobd 后台队列` / `GGS Actor Panic`）

## 6. 复现压测（burst）

信箱积压需突发流量触发。用 `app/client` 的 `burst` 命令在**单连接**上连续发送 N 条请求、不等回复，制造目标 Actor 信箱积压：

```
burst <MsgName> <count> {json}
# 例: 连续发送 300 条 UseItemReq
burst UseItem 300 {"itemId":1001,"num":1}
```

启动 client 后进入 `statePlay`，执行上述命令即可。预期：

- 目标 worker 的 `ggs_actor_mailbox_high_water_total` / `ggs_actor_mailbox_full_total` 上升；
- 积压告警 `ActorMailboxHighWater` / `ActorMailboxFull` 转 `firing`（`increase()` 依赖前后两次抓取的增量，首次突发后需再跑一次或等抓取，才能观测到非零增量）；
- 看板「信箱越过水位线 / 满拒绝速率」出现曲线。

注意：首次创建 counter series 时，`increase()` 对「从无到有」的增量为 0，需至少两次抓取样本才会反映真实增量。
