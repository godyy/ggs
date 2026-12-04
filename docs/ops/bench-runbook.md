# 压测与基准 Runbook

> 执行：`app/client -mode robot`；报告结构：`internal/bench`；门禁工具：`internal/tools/benchcheck`；阈值：`bench/thresholds.json`；产物目录：`bench/`。

## 1. 前置

先起本地依赖与服务（`login` 负责角色与令牌，`agent` 是机器人接入的网关）：

```bash
docker compose -f docker/dev/docker-compose.yaml up -d

go run ./app/platform
go run ./app/login
go run ./app/game -env-server-id=1
go run ./app/agent -env-server-id=1
```

机器人使用与 `run_client` 相同的密钥：`./configs/secret_key/auth_priv.pem`（可通过 `make secret_key` 生成）。

## 2. 快速开始

```bash
make run_robot              # 压测, 结果落盘 bench/last.json + bench/last.csv
make bench-update-baseline  # 确认无回退后, 将 last.json 固化为 baseline.json
make bench-verify           # 校验阈值 + 与基线做回归比对, 不通过则非 0 退出
```

`bench-verify` 读取 `bench/last.json`、`bench/baseline.json`、`bench/thresholds.json`。基线缺失时仅做绝对阈值校验并提示跳过回归比对。

## 3. 压测参数

通用参数（同 `run_client`）：`-login-url-root`、`-agent-addr`、`-sign-key-path`、`-mode robot`。

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `-robot-count` | 1 | 机器人数量；阶梯模式下忽略，自动取各阶段最大并发 |
| `-robot-server-id` | 必填 | 目标区服 ID |
| `-robot-uid-prefix` | `robot` | 机器人 UID 前缀 |
| `-robot-interval` | `1s` | 单机器人发请求间隔（≈ 单机器人 QPS）；启用全局速率时忽略 |
| `-robot-duration` | `30s` | 压测时长；阶梯模式下忽略 |
| `-robot-message` | `Heartbeat` | 压测的 c2s 请求消息名（可省略 `Req` 后缀） |
| `-robot-body` | `{}` | 请求消息 JSON 体 |
| `-robot-report-every` | `5s` | 控制台统计与周期采样间隔 |
| `-robot-boot-concurrency` | 10 | 同时登录的机器人数量上限 |
| `-robot-boot-interval` | `10ms` | 机器人错峰启动间隔 |
| `-robot-rate` | 0 | 全局目标请求速率（QPS），0 表示不启用 |
| `-robot-stage` | 空 | 阶梯计划，形如 `10:30s,50:30s,100:60s` |
| `-robot-report-file` | 空 | 报告 JSON 落盘路径 |
| `-robot-report-csv` | 空 | 时序 CSV 落盘路径 |

示例：

```bash
# 100 机器人, 每 100ms 发一次, 跑 60s
go run ./app/client -mode robot \
  -login-url-root http://localhost:8080/api/v1 -agent-addr localhost:21001 \
  -sign-key-path ./configs/secret_key/auth_priv.pem \
  -robot-server-id 1 -robot-count 100 -robot-interval 100ms -robot-duration 60s \
  -robot-report-file ./bench/last.json -robot-report-csv ./bench/last.csv

# 阶梯并发: 10 -> 50 -> 100, 各持续 30s
make run_robot robot_stage=10:30s,50:30s,100:30s
```

## 4. 报告解读

`bench/last.json` 结构：

- `meta`：压测参数与起止时间。
- `summary`：汇总指标——总数 / 成功 / 失败 / 超时 / 成功率 / QPS / 耗时，以及延迟 `min`、`avg`、`p50`、`p95`、`p99`、`max`（均以毫秒计）。
- `series`：时序采样行，每行含 `label`（周期采样为空，阶梯阶段为 `stage-N`，收尾为 `final`）、`elapsedMs`、`concurrency` 与当时的累计指标，用于观察各阶段/时间段的变化。

`bench/last.csv` 是同 `series` 的表格化输出，便于画图或二次分析。

## 5. 阈值与门禁

`bench/thresholds.json`：

| 字段 | 含义 |
| --- | --- |
| `maxP99LatencyMs` | P99 延迟上限（毫秒），`<=0` 不校验 |
| `maxFailRate` | 失败率上限（失败 + 超时）/ 总数，`<=0` 不校验 |
| `minQPS` | QPS 下限，`<=0` 不校验 |
| `maxP99RegressionRatio` | P99 相对基线最大涨幅（需基线），`<=0` 不校验 |
| `maxQPSDropRatio` | QPS 相对基线最大跌幅（需基线），`<=0` 不校验 |

`benchcheck` 逐项比对，任一违规即打印差异并以非 0 退出，适合作为 CI 门禁。压测数据受本机性能影响较大，建议回归项以**相对基线比例**为主、绝对阈值设得宽松些，避免误报。

## 6. 基线维护

- 生成：在**无已知回退**的一次运行后执行 `make bench-update-baseline`。
- 更新：改动影响性能时应重跑并更新基线，同时在 MR 说明中记录原因与前后数值。
- 环境：基线与运行环境强相关，请固定软硬件与机器人参数后再比对。

## 7. 注意事项

- **登录尖峰**：机器人池一次性登录会瞬时打满网关↔game 的会话待发队列，日志可能出现 `send packet: pending packets queue full`。可通过 `-robot-boot-concurrency` / `-robot-boot-interval` 削峰，或调大 `[Cluster.Core.Session] PendingPacketQueueSize`（dev 配置现为 1024）。
- **全局速率 vs 单机间隔**：设置 `-robot-rate` 后，所有机器人共用令牌桶限速，`-robot-interval` 不再生效；两者按需二选一。
- **阶梯模式**：并发可升可降；降阶段时多余机器人保留会话但暂停发送（按索引门槛）。
