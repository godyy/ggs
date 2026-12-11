// Package robot 实现压测用机器人池: 批量机器人登录进游, 并按固定速率发送请求.
package robot

import (
	"context"
	"crypto"
	"fmt"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godyy/ggs/app/client/internal/conf"
	"github.com/godyy/ggs/app/client/internal/mode"
	"github.com/godyy/ggs/app/client/internal/mode/internal/session"
	"github.com/godyy/ggs/app/client/internal/mode/internal/utils"
	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggs/internal/bench"
	pbc2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/c2s"
	"github.com/godyy/ggskit/utils/ctxutils"
	pkgerrors "github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

func init() {
	mode.RegisterMode("robot", func() mode.Mode {
		applyFlags()
		return &Pool{}
	})
}

const (
	// bootTimeout 单个机器人登录流程的超时.
	bootTimeout = 30 * time.Second
	// idleCheckInterval 未激活机器人轮询激活状态的间隔.
	idleCheckInterval = 50 * time.Millisecond
)

// Pool 机器人池.
type Pool struct {
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	signKey crypto.PrivateKey
	stats   *stats

	limiter   *rateLimiter // 全局速率限制器, 未启用时为 nil
	active    atomic.Int32 // 当前阶段允许发送的机器人数量(按索引)
	startedAt time.Time    // 压测开始时间

	rptMtx     sync.Mutex        // 保护 seriesRows
	seriesRows []bench.SeriesRow // 时序采样行
}

// Start 启动压测.
func (p *Pool) Start() {
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.startedAt = time.Now()
	p.stats = newStats()
	go p.run()
}

// Stop 停止压测.
func (p *Pool) Stop() {
	if p.cancel != nil {
		p.cancel()
	}
}

// run 加载密钥与请求模板, 创建机器人并等待压测结束.
func (p *Pool) run() {
	signKey, err := utils.LoadSignKey(conf.SignKeyPath)
	if err != nil {
		log.Fatalf("load sign key failed: %v", err)
	}
	p.signKey = signKey

	template, err := utils.BuildC2SReq(robotMessage, robotBody)
	if err != nil {
		log.Fatalf("build request message failed: %v", err)
	}

	// 全局速率限制器.
	if robotRate > 0 {
		p.limiter = newRateLimiter(robotRate)
	}

	go p.reportLoop()

	log.Printf("start load test: robots=%d interval=%s duration=%s message=%s bootConcurrency=%d bootInterval=%s rate=%.1f stages=%s",
		robotCount, robotInterval, robotDuration, robotMessage,
		robotBootConcurrency, robotBootInterval, robotRate, robotStage)

	// 登录并发信号量, 限制同时登录的机器人数量, 避免瞬时连接尖峰.
	bootSem := make(chan struct{}, robotBootConcurrency)

	if len(robotStages) > 0 {
		p.runStages(template, bootSem)
	} else {
		p.runFixed(template, bootSem)
	}

	// 结束压测: 通知所有机器人退出并等待收尾.
	p.cancel()
	p.wg.Wait()
	p.finalize()
	os.Exit(0)
}

// runFixed 固定并发压测: 一次性启动全部机器人, 持续 robotDuration.
func (p *Pool) runFixed(template proto.Message, bootSem chan struct{}) {
	p.active.Store(int32(robotCount))

launch:
	for i := 0; i < robotCount; i++ {
		// 错峰启动, 平滑登录流量.
		if robotBootInterval > 0 && i > 0 {
			select {
			case <-p.ctx.Done():
				break launch
			case <-time.After(robotBootInterval):
			}
		}
		p.wg.Add(1)
		go p.runRobot(i, template, bootSem)
	}

	timer := time.NewTimer(robotDuration)
	select {
	case <-timer.C:
	case <-p.ctx.Done():
	}
	timer.Stop()
}

// runStages 阶梯压测: 按阶段逐步提升并发, 每阶段结束记录一次时序采样.
func (p *Pool) runStages(template proto.Message, bootSem chan struct{}) {
	booted := 0
	for _, st := range robotStages {
		// 按需补齐机器人数量.
		for booted < st.concurrency {
			if booted > 0 && robotBootInterval > 0 {
				select {
				case <-p.ctx.Done():
					return
				case <-time.After(robotBootInterval):
				}
			}
			p.wg.Add(1)
			go p.runRobot(booted, template, bootSem)
			booted++
		}

		// 调整当前激活的机器人数量(可升可降).
		p.active.Store(int32(st.concurrency))
		log.Printf("stage start: concurrency=%d duration=%s", st.concurrency, st.duration)

		if !p.waitStage(st.duration) {
			return
		}
		p.recordSeries(fmt.Sprintf("stage-%d", st.concurrency))
	}
}

// waitStage 等待一个阶段结束, 压测被取消时返回 false.
func (p *Pool) waitStage(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-p.ctx.Done():
		return false
	}
}

// runRobot 启动单个机器人并循环发送请求.
func (p *Pool) runRobot(index int, template proto.Message, bootSem chan struct{}) {
	defer p.wg.Done()

	uid := fmt.Sprintf("%s%06d", robotUIDPrefix, index)

	// 限流登录阶段.
	select {
	case bootSem <- struct{}{}:
	case <-p.ctx.Done():
		return
	}
	sess, err := p.bootRobot(uid)
	<-bootSem
	if err != nil {
		log.Printf("robot %s boot failed: %v", uid, err)
		return
	}
	defer sess.Close()

	// 每个机器人使用独立的请求消息实例, 避免并发共享.
	req := proto.Clone(template)

	ticker := time.NewTicker(robotInterval)
	defer ticker.Stop()
	idleTicker := time.NewTicker(idleCheckInterval)
	defer idleTicker.Stop()

	for {
		// 压测结束或会话关闭则退出.
		select {
		case <-p.ctx.Done():
			return
		case <-sess.Done():
			log.Printf("robot %s session closed", uid)
			return
		default:
		}

		// 当前阶段未激活该机器人, 跳过发送避免空转.
		if int32(index) >= p.active.Load() {
			select {
			case <-p.ctx.Done():
				return
			case <-idleTicker.C:
			}
			continue
		}

		// 等待节拍: 有全局速率时按速率发放, 否则按每机器人间隔.
		if p.limiter != nil {
			if !p.limiter.wait(p.ctx) {
				return
			}
		} else {
			select {
			case <-p.ctx.Done():
				return
			case <-ticker.C:
			}
		}

		// 结果由 stats 观测者统计.
		_, _ = sess.SendReq(req)
	}
}

// bootRobot 完成 用户token -> 角色 -> 登录令牌 -> 网关连接 -> 登录 流程.
func (p *Pool) bootRobot(uid string) (*session.Session, error) {
	ctx, cancel := ctxutils.WithTimeout(context.Background(), bootTimeout)
	defer cancel()

	// 生成用户token.
	userToken, err := utils.GenUserToken(p.signKey, uid)
	if err != nil {
		return nil, pkgerrors.WithMessage(err, "gen user token")
	}

	// 确保角色存在.
	characterId, err := utils.EnsureCharacter(ctx, conf.LoginURLRoot, userToken, robotServerID)
	if err != nil {
		return nil, pkgerrors.WithMessage(err, "ensure character")
	}

	// 获取登录令牌.
	agentToken, err := utils.LoginCharacter(ctx, conf.LoginURLRoot, userToken, characterId)
	if err != nil {
		return nil, pkgerrors.WithMessage(err, "login character")
	}

	// 连接网关.
	sess, err := session.Dial(conf.AgentAddr, p.stats, nil, nil)
	if err != nil {
		return nil, pkgerrors.WithMessage(err, "dial agent")
	}

	// 登录游戏.
	if _, err := sess.SendReq(&pbc2s.LoginReq{Token: agentToken, ProtocolVersion: consts.ProtocolVersion}); err != nil {
		sess.Close()
		return nil, pkgerrors.WithMessage(err, "login")
	}

	return sess, nil
}

// reportLoop 周期性输出统计并记录时序采样.
func (p *Pool) reportLoop() {
	if robotReportEvery <= 0 {
		return
	}
	ticker := time.NewTicker(robotReportEvery)
	defer ticker.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			p.report()
			p.recordSeries("")
		}
	}
}

// report 输出当前统计快照.
func (p *Pool) report() {
	snap := p.stats.snapshot()
	log.Printf("stats: total=%d success=%d fail=%d timeout=%d qps=%.1f min=%s avg=%s p50=%s p95=%s p99=%s max=%s",
		snap.total, snap.success, snap.fail, snap.timeout, snap.qps,
		snap.min, snap.avg, snap.p50, snap.p95, snap.p99, snap.max)
}

// recordSeries 记录一行当前时序采样.
func (p *Pool) recordSeries(label string) {
	snap := p.stats.snapshot()

	p.rptMtx.Lock()
	p.seriesRows = append(p.seriesRows, bench.SeriesRow{
		Label:       label,
		ElapsedMs:   ms(snap.elapsed),
		Concurrency: p.active.Load(),
		Total:       snap.total,
		Success:     snap.success,
		Fail:        snap.fail,
		Timeout:     snap.timeout,
		QPS:         snap.qps,
		P50Ms:       ms(snap.p50),
		P95Ms:       ms(snap.p95),
		P99Ms:       ms(snap.p99),
	})
	p.rptMtx.Unlock()
}

// finalize 输出最终统计并将报告落盘.
func (p *Pool) finalize() {
	p.report()
	p.recordSeries("final")

	report := p.buildReport()

	if robotReportFile != "" {
		if err := bench.SaveJSON(robotReportFile, report); err != nil {
			log.Printf("save report failed: %v", err)
		} else {
			log.Printf("report saved to %s", robotReportFile)
		}
	}

	if robotReportCSV != "" {
		if err := bench.WriteCSV(robotReportCSV, report.Series); err != nil {
			log.Printf("save csv failed: %v", err)
		} else {
			log.Printf("csv saved to %s", robotReportCSV)
		}
	}
}

// buildReport 组装压测报告.
func (p *Pool) buildReport() *bench.Report {
	snap := p.stats.snapshot()

	meta := bench.Meta{
		StartedAt:  p.startedAt,
		FinishedAt: time.Now(),
		ServerID:   robotServerID,
		Robots:     robotCount,
		Interval:   robotInterval.String(),
		Duration:   robotDuration.String(),
		Message:    robotMessage,
		GlobalRate: robotRate,
	}
	for _, st := range robotStages {
		meta.Stages = append(meta.Stages, st.String())
	}

	p.rptMtx.Lock()
	series := make([]bench.SeriesRow, len(p.seriesRows))
	copy(series, p.seriesRows)
	p.rptMtx.Unlock()

	return &bench.Report{
		Meta:    meta,
		Summary: summaryFromSnapshot(snap),
		Series:  series,
	}
}

// summaryFromSnapshot 将内部快照转换为报告汇总指标.
func summaryFromSnapshot(snap snapshot) bench.Summary {
	return bench.Summary{
		Total:       snap.total,
		Success:     snap.success,
		Fail:        snap.fail,
		Timeout:     snap.timeout,
		SuccessRate: snap.successRate,
		QPS:         snap.qps,
		ElapsedMs:   ms(snap.elapsed),
		MinMs:       ms(snap.min),
		AvgMs:       ms(snap.avg),
		P50Ms:       ms(snap.p50),
		P95Ms:       ms(snap.p95),
		P99Ms:       ms(snap.p99),
		MaxMs:       ms(snap.max),
	}
}

// ms 将时长转换为毫秒(浮点).
func ms(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}
