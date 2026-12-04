package robot

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/godyy/ggskit/base/flags"
)

var (
	robotCount           int           // 机器人数量
	robotServerID        int64         // 目标区服ID
	robotUIDPrefix       string        // 机器人用户ID前缀
	robotInterval        time.Duration // 单个机器人发请求间隔
	robotDuration        time.Duration // 压测时长
	robotMessage         string        // 压测请求消息名
	robotBody            string        // 压测请求消息JSON体
	robotReportEvery     time.Duration // 统计输出间隔
	robotBootConcurrency int           // 同时登录的机器人数量上限
	robotBootInterval    time.Duration // 机器人错峰启动间隔
	robotRate            float64       // 全局目标请求速率(QPS), 0 表示不启用
	robotStage           string        // 阶梯压测计划, 形如 "10:30s,50:30s,100:60s"
	robotReportFile      string        // 报告 JSON 落盘路径, 空表示不落盘
	robotReportCSV       string        // 时序 CSV 落盘路径, 空表示不落盘
	robotStages          []stage       // 解析后的阶梯计划
)

// stage 阶梯压测的一个阶段: 目标并发与持续时长.
type stage struct {
	concurrency int
	duration    time.Duration
}

// String 返回阶段的字符串表示.
func (s stage) String() string {
	return fmt.Sprintf("%d:%s", s.concurrency, s.duration)
}

// parseStages 解析阶梯计划, 形如 "10:30s,50:30s,100:60s".
func parseStages(s string) ([]stage, error) {
	var stages []stage
	for _, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		parts := strings.SplitN(item, ":", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid stage %q, expect concurrency:duration", item)
		}

		concurrency, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil {
			return nil, fmt.Errorf("invalid stage concurrency %q: %w", parts[0], err)
		}
		if concurrency <= 0 {
			return nil, fmt.Errorf("stage concurrency must be positive: %q", item)
		}

		duration, err := time.ParseDuration(strings.TrimSpace(parts[1]))
		if err != nil {
			return nil, fmt.Errorf("invalid stage duration %q: %w", parts[1], err)
		}
		if duration <= 0 {
			return nil, fmt.Errorf("stage duration must be positive: %q", item)
		}

		stages = append(stages, stage{concurrency: concurrency, duration: duration})
	}
	if len(stages) == 0 {
		return nil, fmt.Errorf("no valid stage in %q", s)
	}
	return stages, nil
}

func init() {
	flags.Int("robot-count", 1, "robot count")
	flags.Int64("robot-server-id", 0, "robot target server id")
	flags.String("robot-uid-prefix", "robot", "robot uid prefix")
	flags.Duration("robot-interval", time.Second, "per robot request interval")
	flags.Duration("robot-duration", 30*time.Second, "load test duration")
	flags.String("robot-message", "Heartbeat", "c2s request message name")
	flags.String("robot-body", "{}", "c2s request message json body")
	flags.Duration("robot-report-every", 5*time.Second, "stats report interval")
	flags.Int("robot-boot-concurrency", 10, "max concurrent robot boots")
	flags.Duration("robot-boot-interval", 10*time.Millisecond, "interval between robot startups")
	flags.Float64("robot-rate", 0, "global target request rate (qps), 0 to disable")
	flags.String("robot-stage", "", "staged plan, e.g. \"10:30s,50:30s,100:60s\"")
	flags.String("robot-report-file", "", "report json output path, empty to disable")
	flags.String("robot-report-csv", "", "report series csv output path, empty to disable")
	flags.AddParsedFunc(applyFlags)
}

func applyFlags() {
	robotCount, _ = flags.GetValue[int]("robot-count")
	if robotCount <= 0 {
		log.Fatal("-robot-count must be positive")
	}

	robotServerID, _ = flags.GetValue[int64]("robot-server-id")
	if robotServerID <= 0 {
		log.Fatal("-robot-server-id must be positive")
	}

	robotUIDPrefix, _ = flags.GetValue[string]("robot-uid-prefix")

	robotInterval, _ = flags.GetValue[time.Duration]("robot-interval")
	if robotInterval <= 0 {
		log.Fatal("-robot-interval must be positive")
	}

	robotDuration, _ = flags.GetValue[time.Duration]("robot-duration")
	robotMessage, _ = flags.GetValue[string]("robot-message")
	robotBody, _ = flags.GetValue[string]("robot-body")
	robotReportEvery, _ = flags.GetValue[time.Duration]("robot-report-every")

	robotBootConcurrency, _ = flags.GetValue[int]("robot-boot-concurrency")
	if robotBootConcurrency <= 0 {
		log.Fatal("-robot-boot-concurrency must be positive")
	}

	robotBootInterval, _ = flags.GetValue[time.Duration]("robot-boot-interval")

	robotRate, _ = flags.GetValue[float64]("robot-rate")
	if robotRate < 0 {
		log.Fatal("-robot-rate must not be negative")
	}

	robotReportFile, _ = flags.GetValue[string]("robot-report-file")
	robotReportCSV, _ = flags.GetValue[string]("robot-report-csv")

	robotStage, _ = flags.GetValue[string]("robot-stage")
	if robotStage != "" {
		stages, err := parseStages(robotStage)
		if err != nil {
			log.Fatalf("parse -robot-stage failed: %v", err)
		}
		robotStages = stages

		// 阶梯模式下机器人数量取各阶段的最大并发, -robot-duration 不再生效.
		maxConcurrency := 0
		for _, st := range stages {
			if st.concurrency > maxConcurrency {
				maxConcurrency = st.concurrency
			}
		}
		robotCount = maxConcurrency
		log.Printf("-robot-stage enabled, override robot-count=%d and ignore -robot-duration", robotCount)
	}
}
