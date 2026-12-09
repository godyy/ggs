//go:build integration

// 动态迁移 E2E 集成测试, 以纯客户端形态覆盖 docs/dynamic_migration_e2e_test.md 的核心用例:
// 玩家 A 登录至 w1 -> 触发 w1 -> w2 迁移 -> 校验 worker 接入隔离与状态流转 ->
// 迁移收敛后 Registry 指向 w2 -> finish-forward + finalize 收尾, 全程业务请求不中断.
//
// 依赖外部栈(默认对接 docker/dev/docker-compose.yaml):
//   - login HTTP:      http://localhost:8080/api/v1
//   - platform HTTP:   http://localhost:8081/api/v1
//   - agent TCP:       localhost:21001
//   - mongodb:         mongodb://localhost:27017
//   - redis:           localhost:6379
//   - w1 迁移管理口:   http://localhost:22089
//
// 前置 worker: w1=serving(迁移源)、w2=standby(迁移目标)、w3=serving(承接迁移期新玩家).
// 地址与令牌可用环境变量覆盖, 详见 migrationConfig.
package mode_test

import (
	"bytes"
	"context"
	"crypto"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godyy/ggs/app/client/internal/mode/internal/session"
	"github.com/godyy/ggs/app/client/internal/mode/internal/utils"
	"github.com/godyy/ggs/internal/base/consts"
	actorinfra "github.com/godyy/ggs/internal/infra/actor"
	pbc2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/c2s"
	mongomodels "github.com/godyy/ggs/internal/infra/mongo/models"
	"github.com/godyy/ggskit/infra/noderouter"
	goredis "github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// 动态迁移用例涉及的 worker 节点 ID(节点名为 workerID, 类别为 game-worker).
const (
	workerW1NodeID = consts.NodeGameWorker + "/w1"
	workerW2NodeID = consts.NodeGameWorker + "/w2"
	workerW3NodeID = consts.NodeGameWorker + "/w3"
	workerW4NodeID = consts.NodeGameWorker + "/w4"
	workerW5NodeID = consts.NodeGameWorker + "/w5"
)

// crossHostID 为第二物理服 ID, 用于跨服(host 级)迁移用例.
const crossHostID = int64(2)

// migrationConfig 迁移集成测试对接的外部栈配置.
type migrationConfig struct {
	itConfig
	redisAddr   string // redis 地址(读取 worker 就绪与 Actor Registry 状态)
	w1AdminURL  string // w1 迁移管理接口根地址
	adminToken  string // 迁移管理接口 Bearer Token
	w1Container string // w1 容器名(源下线用例停止/恢复 w1)
}

// loadMigrationConfig 读取环境变量, 未设置时使用 dev 默认值.
func loadMigrationConfig(t *testing.T) migrationConfig {
	t.Helper()
	return migrationConfig{
		itConfig:    loadITConfig(t),
		redisAddr:   envOr("GGS_IT_REDIS_ADDR", "localhost:6379"),
		w1AdminURL:  envOr("GGS_IT_MIGRATION_W1_URL", "http://localhost:22089"),
		adminToken:  envOr("GGS_IT_MIGRATION_ADMIN_TOKEN", "dev-migration-token"),
		w1Container: envOr("GGS_IT_W1_CONTAINER", "ggs_game_worker_w1"),
	}
}

// migrationSnapshot 对应 gactor ServiceMigrationSnapshot 的 JSON 投影(仅取断言所需字段).
type migrationSnapshot struct {
	Started            bool `json:"Started"`
	Converged          bool `json:"Converged"`
	TargetNodeID       string
	TrackedActorCount  int
	MigratedActorCount int
	Actors             []migrationActor
}

// migrationActor 对应 gactor ActorMigrationSnapshot 的 JSON 投影.
type migrationActor struct {
	UID struct {
		Category int
		ID       int64
	}
	TargetNodeID string
	Phase        string
}

// TestPlayerMigration 覆盖「登录 w1 -> 迁移 w2 -> 收尾」动态迁移核心链路.
func TestPlayerMigration(t *testing.T) {
	cfg := loadMigrationConfig(t)

	mongoCli := itMongo(t, cfg.mongoURI)
	redisCli := itRedis(t, cfg.redisAddr)
	ensureServer(t, cfg.itConfig, mongoCli)

	// 前置条件: w1=serving, w2=standby, w3=serving; 复位上一轮迁移残留.
	ensureWorkerStates(t, redisCli, map[string]actorinfra.WorkerAdmissionState{
		workerW1NodeID: actorinfra.WorkerStateServing,
		workerW2NodeID: actorinfra.WorkerStateStandby,
		workerW3NodeID: actorinfra.WorkerStateServing,
	})

	signKey, err := utils.LoadSignKey(cfg.signKeyPath)
	if err != nil {
		t.Fatalf("load sign key %s failed: %v", cfg.signKeyPath, err)
	}

	// 步骤1: 登录玩家 A, 重试直到落在迁移源 w1.
	sessA, playerA := loginPlayerOnWorker(t, cfg, signKey, redisCli, workerW1NodeID)
	defer sessA.Close()

	// 步骤2: 玩家 A 保持周期性心跳, 作为迁移期间的持续流量.
	hb, stopHB := startHeartbeat(sessA)
	defer stopHB()
	// 预热一段时间, 确保迁移窗口内确有在途心跳被观测.
	time.Sleep(300 * time.Millisecond)

	// 步骤3: 从 w1 发起迁移到 w2.
	status, body := postMigration(t, cfg, "/admin/migration/start", map[string]any{
		"targetNodeIds": []string{workerW2NodeID},
	})
	if status != http.StatusAccepted {
		t.Fatalf("start migration status=%d body=%s", status, body)
	}

	// 步骤4: 源同步进入 draining; 目标处于 receiving(或迁移极快已收敛为 serving).
	waitWorkerState(t, redisCli, workerW1NodeID, actorinfra.WorkerStateDraining, 5*time.Second)
	waitWorkerStateIn(t, redisCli, workerW2NodeID,
		[]actorinfra.WorkerAdmissionState{actorinfra.WorkerStateReceiving, actorinfra.WorkerStateServing}, 5*time.Second)

	// 步骤5: 目标收敛前新玩家不得落到源 w1(或非 serving 目标).
	sessB, playerB := loginPlayer(t, cfg, signKey, "b")
	defer sessB.Close()
	nodeB := waitPlayerRegistered(t, redisCli, playerB, 10*time.Second)
	if nodeB == workerW1NodeID {
		t.Fatalf("迁移期间新玩家 B 被分配到源 worker %s", nodeB)
	}
	if nodeB == workerW2NodeID {
		// 仅当目标已收敛为 serving 时允许接入.
		if st := workerState(t, redisCli, workerW2NodeID); st != actorinfra.WorkerStateServing {
			t.Fatalf("新玩家 B 被分配到非 serving 目标 %s(state=%s)", nodeB, st)
		}
	}

	// 步骤6: 轮询等待 gactor 迁移收敛.
	snap := waitMigrationConverged(t, cfg, 60*time.Second)
	if snap.TargetNodeID != workerW2NodeID {
		t.Fatalf("迁移目标=%s, 期望 %s", snap.TargetNodeID, workerW2NodeID)
	}
	if snap.MigratedActorCount < 1 {
		t.Fatalf("迁移已收敛但 MigratedActorCount=%d", snap.MigratedActorCount)
	}

	// 步骤7: 收敛后目标开放接入.
	waitWorkerState(t, redisCli, workerW2NodeID, actorinfra.WorkerStateServing, 15*time.Second)

	// 步骤8: 玩家 A 的 Registry 指向 w2, 心跳仍可用.
	waitPlayerRegistryNode(t, redisCli, playerA, workerW2NodeID, 15*time.Second)
	if _, err := sessA.SendReq(&pbc2s.HeartbeatReq{}); err != nil {
		t.Fatalf("迁移收敛后玩家 A 心跳失败: %v", err)
	}

	// 步骤9: 迁移收尾, finish-forward 与 finalize 均需 200.
	if status, body := postMigration(t, cfg, "/admin/migration/finish-forward", nil); status != http.StatusOK {
		t.Fatalf("finish-forward status=%d body=%s", status, body)
	}
	if status, body := postMigration(t, cfg, "/admin/migration/finalize", nil); status != http.StatusOK {
		t.Fatalf("finalize status=%d body=%s", status, body)
	}

	// 收尾后玩家 A 仍可服务, Registry 保持指向 w2.
	if _, err := sessA.SendReq(&pbc2s.HeartbeatReq{}); err != nil {
		t.Fatalf("收尾后玩家 A 心跳失败: %v", err)
	}
	waitPlayerRegistryNode(t, redisCli, playerA, workerW2NodeID, 5*time.Second)

	// 全程心跳无失败才视为会话与请求链路连续可用.
	stopHB()
	sent, failed, firstErr := hb.snapshot()
	if sent == 0 {
		t.Fatal("迁移期间未观测到任何心跳, 用例未有效覆盖持续流量")
	}
	if failed > 0 {
		t.Fatalf("迁移期间心跳失败 %d/%d, 首个错误: %v", failed, sent, firstErr)
	}
}

// itMongo 连接并 Ping mongodb.
func itMongo(t *testing.T, uri string) *mongo.Client {
	t.Helper()
	cli, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatalf("connect mongo failed: %v", err)
	}
	t.Cleanup(func() { _ = cli.Disconnect(context.Background()) })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := cli.Ping(ctx, nil); err != nil {
		t.Fatalf("ping mongo failed: %v", err)
	}
	return cli
}

// itRedis 连接并 Ping redis, 用于直读 worker 就绪与 Actor Registry 状态.
func itRedis(t *testing.T, addr string) *goredis.Client {
	t.Helper()
	cli := goredis.NewClient(&goredis.Options{Addr: addr})
	t.Cleanup(func() { _ = cli.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := cli.Ping(ctx).Err(); err != nil {
		t.Fatalf("ping redis %s failed: %v", addr, err)
	}
	return cli
}

// loginPlayer 用全新账号创建角色并登录, 返回会话与角色 ID.
func loginPlayer(t *testing.T, cfg migrationConfig, signKey crypto.PrivateKey, tag string) (*session.Session, int64) {
	t.Helper()

	uid := fmt.Sprintf("it_mig_%s_%d", tag, time.Now().UnixNano())
	userToken, err := utils.GenUserToken(signKey, uid)
	if err != nil {
		t.Fatalf("gen user token failed: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	characterID, err := utils.EnsureCharacter(ctx, cfg.loginURLRoot, userToken, cfg.serverID)
	if err != nil {
		t.Fatalf("ensure character failed: %v", err)
	}
	agentToken, err := utils.LoginCharacter(ctx, cfg.loginURLRoot, userToken, characterID)
	if err != nil {
		t.Fatalf("login character failed: %v", err)
	}

	sess, err := session.Dial(cfg.agentAddr, nil, nil, nil)
	if err != nil {
		t.Fatalf("dial agent %s failed: %v", cfg.agentAddr, err)
	}
	loginResp, err := sess.SendReq(&pbc2s.LoginReq{Token: agentToken, ProtocolVersion: consts.ProtocolVersion})
	if err != nil {
		sess.Close()
		t.Fatalf("send login req failed: %v", err)
	}
	resp, ok := loginResp.(*pbc2s.LoginResp)
	if !ok || resp.Character == nil || resp.Character.Base == nil {
		sess.Close()
		t.Fatalf("unexpected login resp: %+v", loginResp)
	}
	return sess, characterID
}

// loginPlayerOnWorker 重试登录, 直到玩家 Registry 位置落在期望 worker.
func loginPlayerOnWorker(t *testing.T, cfg migrationConfig, signKey crypto.PrivateKey, redisCli *goredis.Client, wantNodeID string) (*session.Session, int64) {
	t.Helper()

	const maxAttempts = 30
	for i := 0; i < maxAttempts; i++ {
		sess, playerID := loginPlayer(t, cfg, signKey, "a")
		nodeID := waitPlayerRegistered(t, redisCli, playerID, 10*time.Second)
		if nodeID == wantNodeID {
			return sess, playerID
		}
		sess.Close()
	}
	t.Fatalf("尝试 %d 次仍未能将玩家落到 %s", maxAttempts, wantNodeID)
	return nil, 0
}

// heartbeatStats 汇总周期心跳的发送与失败计数.
type heartbeatStats struct {
	mtx    sync.Mutex
	sent   int
	failed int
	err    error
}

// snapshot 返回当前心跳统计副本.
func (s *heartbeatStats) snapshot() (int, int, error) {
	s.mtx.Lock()
	defer s.mtx.Unlock()
	return s.sent, s.failed, s.err
}

// startHeartbeat 启动周期性心跳, 返回统计句柄与幂等停止函数.
func startHeartbeat(sess *session.Session) (*heartbeatStats, func()) {
	stats := &heartbeatStats{}
	done := make(chan struct{})
	finished := make(chan struct{})

	go func() {
		defer close(finished)
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				_, err := sess.SendReq(&pbc2s.HeartbeatReq{})
				stats.mtx.Lock()
				stats.sent++
				if err != nil {
					stats.failed++
					if stats.err == nil {
						stats.err = err
					}
				}
				stats.mtx.Unlock()
			}
		}
	}()

	var once sync.Once
	stop := func() {
		once.Do(func() {
			close(done)
			<-finished
		})
	}
	return stats, stop
}

// workerState 读取指定 worker 的接入状态.
func workerState(t *testing.T, redisCli *goredis.Client, nodeID string) actorinfra.WorkerAdmissionState {
	t.Helper()
	readiness, err := actorinfra.GetWorkerReadiness(context.Background(), redisCli, nodeID)
	if err != nil {
		t.Fatalf("读取 worker %s 就绪状态失败: %v", nodeID, err)
	}
	return readiness.State
}

// tryWorkerState 非致命地读取 worker 接入状态.
func tryWorkerState(redisCli *goredis.Client, nodeID string) (actorinfra.WorkerAdmissionState, error) {
	readiness, err := actorinfra.GetWorkerReadiness(context.Background(), redisCli, nodeID)
	if err != nil {
		return "", err
	}
	return readiness.State, nil
}

// waitWorkerState 轮询直到 worker 进入期望状态.
func waitWorkerState(t *testing.T, redisCli *goredis.Client, nodeID string, want actorinfra.WorkerAdmissionState, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last actorinfra.WorkerAdmissionState
	for time.Now().Before(deadline) {
		if st, err := tryWorkerState(redisCli, nodeID); err == nil {
			last = st
			if st == want {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("worker %s 未在 %s 内进入状态 %s, 实际 %s", nodeID, timeout, want, last)
}

// waitWorkerStateIn 轮询直到 worker 进入允许集合中的任一状态.
func waitWorkerStateIn(t *testing.T, redisCli *goredis.Client, nodeID string, allowed []actorinfra.WorkerAdmissionState, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last actorinfra.WorkerAdmissionState
	for time.Now().Before(deadline) {
		if st, err := tryWorkerState(redisCli, nodeID); err == nil {
			last = st
			for _, a := range allowed {
				if st == a {
					return
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("worker %s 未在 %s 内进入 %v 之一, 实际 %s", nodeID, timeout, allowed, last)
}

// playerRegistryNode 读取玩家 Actor 当前注册的节点 ID.
func playerRegistryNode(redisCli *goredis.Client, playerID int64) (string, error) {
	key := fmt.Sprintf("actor_reg:%d:%d", actorinfra.CategoryPlayer.ActorCategory(), playerID)
	nodeID, err := redisCli.HGet(context.Background(), key, "node_id").Result()
	if err != nil {
		return "", err
	}
	return nodeID, nil
}

// waitPlayerRegistered 轮询直到玩家 Actor 出现在 Registry, 返回其节点 ID.
func waitPlayerRegistered(t *testing.T, redisCli *goredis.Client, playerID int64, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if nodeID, err := playerRegistryNode(redisCli, playerID); err == nil && nodeID != "" {
			return nodeID
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("玩家 %d 未在 %s 内完成 Registry 注册", playerID, timeout)
	return ""
}

// waitPlayerRegistryNode 轮询直到玩家 Actor 的 Registry 位置指向期望节点.
func waitPlayerRegistryNode(t *testing.T, redisCli *goredis.Client, playerID int64, wantNodeID string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		if nodeID, err := playerRegistryNode(redisCli, playerID); err == nil {
			last = nodeID
			if nodeID == wantNodeID {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("玩家 %d 的 Registry 未在 %s 内指向 %s, 实际 %s", playerID, timeout, wantNodeID, last)
}

// postMigration 调用迁移管理接口, 返回状态码与响应体.
func postMigration(t *testing.T, cfg migrationConfig, path string, body any) (int, string) {
	t.Helper()

	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal migration body failed: %v", err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(http.MethodPost, cfg.w1AdminURL+path, reader)
	if err != nil {
		t.Fatalf("new migration request failed: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+cfg.adminToken)
	req.Header.Set("Content-Type", "application/json")

	cli := &http.Client{Timeout: 15 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("call %s failed: %v", path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

// getMigrationStatus 查询 w1 当前 gactor 迁移快照.
func getMigrationStatus(t *testing.T, cfg migrationConfig) (migrationSnapshot, error) {
	t.Helper()

	req, err := http.NewRequest(http.MethodGet, cfg.w1AdminURL+"/admin/migration", nil)
	if err != nil {
		return migrationSnapshot{}, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.adminToken)

	cli := &http.Client{Timeout: 15 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		return migrationSnapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		return migrationSnapshot{}, fmt.Errorf("migration status=%d body=%s", resp.StatusCode, string(data))
	}
	var snap migrationSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return migrationSnapshot{}, err
	}
	return snap, nil
}

// waitMigrationConverged 轮询迁移状态直到收敛.
func waitMigrationConverged(t *testing.T, cfg migrationConfig, timeout time.Duration) migrationSnapshot {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last migrationSnapshot
	for time.Now().Before(deadline) {
		snap, err := getMigrationStatus(t, cfg)
		if err == nil {
			last = snap
			if snap.Converged {
				return snap
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("迁移未在 %s 内收敛: %+v", timeout, last)
	return last
}

// ensureWorkerStates 先确认各 worker 已注册, 再强制复位迁移控制状态, 使用例获得干净前置.
// 迁移控制状态平时由 CAS 维护; 用例间直接覆盖可避免上一轮迁移残留(如源停留在 draining).
func ensureWorkerStates(t *testing.T, redisCli *goredis.Client, states map[string]actorinfra.WorkerAdmissionState) {
	t.Helper()
	ctx := context.Background()

	// 先确认 worker 存活(实例 ID 非空), 避免对未注册节点写入残缺记录.
	for nodeID := range states {
		waitWorkerRegistered(t, redisCli, nodeID, 30*time.Second)
	}
	// 再覆盖接入状态; 续期路径不写 state, 覆盖后保持稳定.
	for nodeID, state := range states {
		key := fmt.Sprintf("actor:migration:worker:%s", nodeID)
		if err := redisCli.HSet(ctx, key, "state", string(state), "migration_id", "").Err(); err != nil {
			t.Fatalf("复位 worker %s 状态失败: %v", nodeID, err)
		}
		waitWorkerState(t, redisCli, nodeID, state, 5*time.Second)
	}
}

// predictMigrationTarget 复刻迁移规划器(与 agent 选点一致的 Rendezvous), 预测玩家目标节点.
func predictMigrationTarget(targets []string, playerID int64) string {
	selector := noderouter.NewRendezvousSelector()
	selector.Set(map[string][]string{consts.NodeGameWorker: targets}, true)
	var key [8]byte
	binary.NativeEndian.PutUint64(key[:], uint64(playerID))
	selected := selector.Pick(consts.NodeGameWorker, key[:], 1)
	if len(selected) == 0 {
		return ""
	}
	return selected[0]
}

// loginPlayerAndLocate 登录新玩家并读取其 Registry 位置.
func loginPlayerAndLocate(t *testing.T, cfg migrationConfig, signKey crypto.PrivateKey, redisCli *goredis.Client, tag string) (*session.Session, int64, string) {
	t.Helper()
	sess, id := loginPlayer(t, cfg, signKey, tag)
	nodeID := waitPlayerRegistered(t, redisCli, id, 10*time.Second)
	return sess, id, nodeID
}

// waitWorkerRegistered 轮询直到 worker 完成注册(实例 ID 非空).
func waitWorkerRegistered(t *testing.T, redisCli *goredis.Client, nodeID string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if readiness, err := actorinfra.GetWorkerReadiness(context.Background(), redisCli, nodeID); err == nil && readiness.InstanceID != "" {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("worker %s 未在 %s 内完成注册", nodeID, timeout)
}

// waitWorkerKeyGone 轮询直到 worker readiness 记录被删除.
func waitWorkerKeyGone(t *testing.T, redisCli *goredis.Client, nodeID string, timeout time.Duration) {
	t.Helper()
	key := fmt.Sprintf("actor:migration:worker:%s", nodeID)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if n, err := redisCli.Exists(context.Background(), key).Result(); err == nil && n == 0 {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("worker %s readiness 记录未在 %s 内删除", nodeID, timeout)
}

// runDocker 执行 docker 子命令并校验退出码.
func runDocker(t *testing.T, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s 失败: %v, 输出: %s", strings.Join(args, " "), err, string(out))
	}
}

// fanOutPlayer 一对多迁移用例中受控的在线玩家.
type fanOutPlayer struct {
	id     int64
	sess   *session.Session
	hb     *heartbeatStats
	stopHB func()
	target string // rendezvous 预测的目标节点
}

// TestPlayerMigrationFanOut 覆盖「一个源迁移至多个目标」: 将 w1 上玩家按 Rendezvous 迁移至 w2、w4.
func TestPlayerMigrationFanOut(t *testing.T) {
	cfg := loadMigrationConfig(t)

	mongoCli := itMongo(t, cfg.mongoURI)
	redisCli := itRedis(t, cfg.redisAddr)
	ensureServer(t, cfg.itConfig, mongoCli)

	// 前置: w1=serving(源), w2=standby, w3=serving, w4=standby(目标).
	ensureWorkerStates(t, redisCli, map[string]actorinfra.WorkerAdmissionState{
		workerW1NodeID: actorinfra.WorkerStateServing,
		workerW2NodeID: actorinfra.WorkerStateStandby,
		workerW3NodeID: actorinfra.WorkerStateServing,
		workerW4NodeID: actorinfra.WorkerStateStandby,
	})

	signKey, err := utils.LoadSignKey(cfg.signKeyPath)
	if err != nil {
		t.Fatalf("load sign key %s failed: %v", cfg.signKeyPath, err)
	}

	targets := []string{workerW2NodeID, workerW4NodeID}

	// 采集足够多落在 w1 的玩家, 并确保 Rendezvous 结果同时覆盖两个目标.
	const (
		minPlayers  = 4
		maxPlayers  = 24
		maxAttempts = 80
	)
	var players []*fanOutPlayer
	covered := map[string]bool{}
	for attempts := 0; attempts < maxAttempts && len(players) < maxPlayers; attempts++ {
		sess, id, nodeID := loginPlayerAndLocate(t, cfg, signKey, redisCli, "fan")
		if nodeID != workerW1NodeID {
			sess.Close()
			continue
		}
		target := predictMigrationTarget(targets, id)
		hb, stopHB := startHeartbeat(sess)
		players = append(players, &fanOutPlayer{id: id, sess: sess, hb: hb, stopHB: stopHB, target: target})
		covered[target] = true
		if covered[workerW2NodeID] && covered[workerW4NodeID] && len(players) >= minPlayers {
			break
		}
	}
	defer func() {
		for _, p := range players {
			p.stopHB()
			p.sess.Close()
		}
	}()
	if !covered[workerW2NodeID] || !covered[workerW4NodeID] {
		t.Fatalf("未能采集到同时覆盖 %s 与 %s 的玩家, 当前覆盖=%v", workerW2NodeID, workerW4NodeID, covered)
	}
	if len(players) < minPlayers {
		t.Fatalf("采集到落在 %s 的玩家仅 %d 个, 不足 %d", workerW1NodeID, len(players), minPlayers)
	}
	time.Sleep(300 * time.Millisecond) // 预热持续流量.

	// 发起一对多迁移.
	status, body := postMigration(t, cfg, "/admin/migration/start", map[string]any{
		"targetNodeIds": targets,
	})
	if status != http.StatusAccepted {
		t.Fatalf("fan-out start migration status=%d body=%s", status, body)
	}

	// 源排空, 两个目标均进入 receiving(或迁移极快已收敛为 serving).
	waitWorkerState(t, redisCli, workerW1NodeID, actorinfra.WorkerStateDraining, 5*time.Second)
	waitWorkerStateIn(t, redisCli, workerW2NodeID,
		[]actorinfra.WorkerAdmissionState{actorinfra.WorkerStateReceiving, actorinfra.WorkerStateServing}, 5*time.Second)
	waitWorkerStateIn(t, redisCli, workerW4NodeID,
		[]actorinfra.WorkerAdmissionState{actorinfra.WorkerStateReceiving, actorinfra.WorkerStateServing}, 5*time.Second)

	// 迁移收敛前, 新玩家只能落到 serving 的 w3.
	sessB, _, nodeB := loginPlayerAndLocate(t, cfg, signKey, redisCli, "fanb")
	defer sessB.Close()
	if nodeB == workerW1NodeID {
		t.Fatalf("迁移期间新玩家被分配到源 worker %s", nodeB)
	}
	for _, target := range []string{workerW2NodeID, workerW4NodeID} {
		if workerState(t, redisCli, target) == actorinfra.WorkerStateReceiving && nodeB != workerW3NodeID {
			t.Fatalf("目标 %s 仍 receiving, 新玩家应落到 %s, 实际 %s", target, workerW3NodeID, nodeB)
		}
	}

	// 等待收敛: 混合目标时顶层 TargetNodeID 为空, 各 Actor 目标应分布在 w2/w4 且已完成迁移.
	snap := waitMigrationConverged(t, cfg, 60*time.Second)
	if snap.TargetNodeID != "" {
		t.Fatalf("混合目标迁移的顶层 TargetNodeID 应为空, 实际 %q", snap.TargetNodeID)
	}
	actorTarget := make(map[int64]string, len(snap.Actors))
	for _, a := range snap.Actors {
		if a.Phase != "migrated" {
			t.Fatalf("Actor %d 收敛后阶段应为 migrated, 实际 %s", a.UID.ID, a.Phase)
		}
		if a.TargetNodeID != workerW2NodeID && a.TargetNodeID != workerW4NodeID {
			t.Fatalf("Actor %d 目标 %s 不在 %v", a.UID.ID, a.TargetNodeID, targets)
		}
		actorTarget[a.UID.ID] = a.TargetNodeID
	}
	seenTargets := map[string]bool{}
	for _, p := range players {
		got, ok := actorTarget[p.id]
		if !ok {
			t.Fatalf("玩家 %d 不在迁移计划明细中", p.id)
		}
		if got != p.target {
			t.Fatalf("玩家 %d 迁移目标 %s 与预测 %s 不一致", p.id, got, p.target)
		}
		seenTargets[got] = true
	}
	if !seenTargets[workerW2NodeID] || !seenTargets[workerW4NodeID] {
		t.Fatalf("迁移计划未同时覆盖两个目标, 实际 %v", seenTargets)
	}

	// 收敛后两目标开放接入, 各玩家 Registry 指向其目标.
	waitWorkerState(t, redisCli, workerW2NodeID, actorinfra.WorkerStateServing, 15*time.Second)
	waitWorkerState(t, redisCli, workerW4NodeID, actorinfra.WorkerStateServing, 15*time.Second)
	for _, p := range players {
		waitPlayerRegistryNode(t, redisCli, p.id, p.target, 15*time.Second)
	}

	// 收尾.
	if status, body := postMigration(t, cfg, "/admin/migration/finish-forward", nil); status != http.StatusOK {
		t.Fatalf("fan-out finish-forward status=%d body=%s", status, body)
	}
	if status, body := postMigration(t, cfg, "/admin/migration/finalize", nil); status != http.StatusOK {
		t.Fatalf("fan-out finalize status=%d body=%s", status, body)
	}

	// 全程持续流量无失败.
	totalSent, totalFailed := 0, 0
	var firstErr error
	for _, p := range players {
		p.stopHB()
		sent, failed, err := p.hb.snapshot()
		totalSent += sent
		totalFailed += failed
		if firstErr == nil {
			firstErr = err
		}
	}
	if totalSent == 0 {
		t.Fatal("迁移期间未观测到任何心跳, 用例未有效覆盖持续流量")
	}
	if totalFailed > 0 {
		t.Fatalf("迁移期间心跳失败 %d/%d, 首个错误: %v", totalFailed, totalSent, firstErr)
	}
}

// TestPlayerMigrationInvalidTargets 覆盖迁移目标校验的异常分支: 均应返回 400 且不改变任何 worker 状态.
func TestPlayerMigrationInvalidTargets(t *testing.T) {
	cfg := loadMigrationConfig(t)
	redisCli := itRedis(t, cfg.redisAddr)

	// 复位到确定基线, 便于断言非法请求无副作用.
	ensureWorkerStates(t, redisCli, map[string]actorinfra.WorkerAdmissionState{
		workerW1NodeID: actorinfra.WorkerStateServing,
		workerW2NodeID: actorinfra.WorkerStateStandby,
		workerW3NodeID: actorinfra.WorkerStateServing,
		workerW4NodeID: actorinfra.WorkerStateStandby,
	})
	before := map[string]actorinfra.WorkerAdmissionState{}
	for _, nodeID := range []string{workerW1NodeID, workerW2NodeID, workerW3NodeID, workerW4NodeID} {
		if st, err := tryWorkerState(redisCli, nodeID); err == nil {
			before[nodeID] = st
		}
	}

	cases := []struct {
		name string
		body any
	}{
		{"空目标列表", map[string]any{"targetNodeIds": []string{}}},
		{"空节点ID", map[string]any{"targetNodeIds": []string{""}}},
		{"重复节点ID", map[string]any{"targetNodeIds": []string{workerW2NodeID, workerW2NodeID}}},
		{"目标为源节点", map[string]any{"targetNodeIds": []string{workerW1NodeID}}},
		{"目标非worker类别", map[string]any{"targetNodeIds": []string{consts.NodeGame + "/1"}}},
		{"目标不在线", map[string]any{"targetNodeIds": []string{consts.NodeGameWorker + "/offline"}}},
		{"目标非standby", map[string]any{"targetNodeIds": []string{workerW3NodeID}}},
		{"目标物理服不匹配", map[string]any{"targetNodeIds": []string{workerW5NodeID}, "targetHostId": 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, body := postMigration(t, cfg, "/admin/migration/start", tc.body)
			if status != http.StatusBadRequest {
				t.Fatalf("期望 400, 实际 %d body=%s", status, body)
			}
		})
	}

	// 非法请求不改变任何 worker 状态.
	for nodeID, want := range before {
		if st, err := tryWorkerState(redisCli, nodeID); err != nil || st != want {
			t.Fatalf("非法请求后 worker %s 状态发生变化: 期望 %s, 实际 %s(err=%v)", nodeID, want, st, err)
		}
	}
}

// TestPlayerMigrationSourceShutdown 覆盖源 worker 下线: 迁移收尾后停止 w1, 校验 readiness 清理与请求直达目标.
// 该用例依赖 docker CLI 控制 w1 容器, 不可用时跳过.
func TestPlayerMigrationSourceShutdown(t *testing.T) {
	cfg := loadMigrationConfig(t)
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("未找到 docker CLI, 跳过源下线用例")
	}

	mongoCli := itMongo(t, cfg.mongoURI)
	redisCli := itRedis(t, cfg.redisAddr)
	ensureServer(t, cfg.itConfig, mongoCli)

	// 前置: w1=serving(源), w2=standby(目标), w3=serving.
	ensureWorkerStates(t, redisCli, map[string]actorinfra.WorkerAdmissionState{
		workerW1NodeID: actorinfra.WorkerStateServing,
		workerW2NodeID: actorinfra.WorkerStateStandby,
		workerW3NodeID: actorinfra.WorkerStateServing,
	})
	// 无论成败, 结束前恢复 w1, 避免影响后续用例.
	t.Cleanup(func() { runDocker(t, "start", cfg.w1Container) })

	signKey, err := utils.LoadSignKey(cfg.signKeyPath)
	if err != nil {
		t.Fatalf("load sign key %s failed: %v", cfg.signKeyPath, err)
	}

	// 登录玩家 A 并保持周期心跳.
	sessA, playerA := loginPlayerOnWorker(t, cfg, signKey, redisCli, workerW1NodeID)
	defer sessA.Close()
	hb, stopHB := startHeartbeat(sessA)
	defer stopHB()
	time.Sleep(300 * time.Millisecond)

	// 迁移 w1 -> w2 并收尾.
	if status, body := postMigration(t, cfg, "/admin/migration/start", map[string]any{"targetNodeIds": []string{workerW2NodeID}}); status != http.StatusAccepted {
		t.Fatalf("start migration status=%d body=%s", status, body)
	}
	waitMigrationConverged(t, cfg, 60*time.Second)
	waitWorkerState(t, redisCli, workerW2NodeID, actorinfra.WorkerStateServing, 15*time.Second)
	if status, body := postMigration(t, cfg, "/admin/migration/finish-forward", nil); status != http.StatusOK {
		t.Fatalf("finish-forward status=%d body=%s", status, body)
	}
	if status, body := postMigration(t, cfg, "/admin/migration/finalize", nil); status != http.StatusOK {
		t.Fatalf("finalize status=%d body=%s", status, body)
	}
	waitPlayerRegistryNode(t, redisCli, playerA, workerW2NodeID, 15*time.Second)

	// 停止 w1, readiness 记录应被优雅停机删除或 TTL 到期.
	runDocker(t, "stop", cfg.w1Container)
	waitWorkerKeyGone(t, redisCli, workerW1NodeID, 25*time.Second)

	// 已迁移玩家仍可由 agent 直达 w2 服务, 源端不再承担转发.
	if _, err := sessA.SendReq(&pbc2s.HeartbeatReq{}); err != nil {
		t.Fatalf("w1 下线后玩家 A 心跳失败: %v", err)
	}
	sent, failed, firstErr := hb.snapshot()
	if sent == 0 || failed > 0 {
		t.Fatalf("w1 下线期间心跳异常: sent=%d failed=%d err=%v", sent, failed, firstErr)
	}
	waitPlayerRegistryNode(t, redisCli, playerA, workerW2NodeID, 5*time.Second)

	// 恢复 w1 并等待重新注册.
	runDocker(t, "start", cfg.w1Container)
	waitWorkerRegistered(t, redisCli, workerW1NodeID, 30*time.Second)
}

// waitWorkerInstanceChanged 轮询直到 worker 以新实例(instance_id 变化)重新注册.
func waitWorkerInstanceChanged(t *testing.T, redisCli *goredis.Client, nodeID, oldInstanceID string, timeout time.Duration) actorinfra.WorkerReadiness {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if rd, err := actorinfra.GetWorkerReadiness(context.Background(), redisCli, nodeID); err == nil && rd.InstanceID != "" && rd.InstanceID != oldInstanceID {
			return rd
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("worker %s 未在 %s 内以新实例重新注册(旧实例 %s)", nodeID, timeout, oldInstanceID)
	return actorinfra.WorkerReadiness{}
}

// TestWorkerRollingUpdate 覆盖滚动更新: 迁走源端玩家并收尾后, 重启源实例模拟新版本发布,
// 校验新实例以新 instance_id 重新注册并复位为 serving, 旧玩家不被回迁且不受源重启影响.
func TestWorkerRollingUpdate(t *testing.T) {
	cfg := loadMigrationConfig(t)
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("未找到 docker CLI, 跳过滚动更新用例")
	}

	mongoCli := itMongo(t, cfg.mongoURI)
	redisCli := itRedis(t, cfg.redisAddr)
	ensureServer(t, cfg.itConfig, mongoCli)

	// 前置: w1=serving(源), w2=standby(目标), w3=serving.
	ensureWorkerStates(t, redisCli, map[string]actorinfra.WorkerAdmissionState{
		workerW1NodeID: actorinfra.WorkerStateServing,
		workerW2NodeID: actorinfra.WorkerStateStandby,
		workerW3NodeID: actorinfra.WorkerStateServing,
	})
	// 无论成败, 结束前恢复 w1, 避免影响后续用例.
	t.Cleanup(func() { runDocker(t, "start", cfg.w1Container) })

	signKey, err := utils.LoadSignKey(cfg.signKeyPath)
	if err != nil {
		t.Fatalf("load sign key %s failed: %v", cfg.signKeyPath, err)
	}

	// 记录滚动更新前的 w1 实例 ID, 作为"新实例"断言基线.
	before, err := actorinfra.GetWorkerReadiness(context.Background(), redisCli, workerW1NodeID)
	if err != nil {
		t.Fatalf("读取 w1 就绪记录失败: %v", err)
	}
	if before.InstanceID == "" {
		t.Fatal("w1 实例 ID 为空, 前置不满足")
	}

	// 玩家 A 落在 w1 并保持周期心跳.
	sessA, playerA := loginPlayerOnWorker(t, cfg, signKey, redisCli, workerW1NodeID)
	defer sessA.Close()
	hb, stopHB := startHeartbeat(sessA)
	defer stopHB()
	time.Sleep(300 * time.Millisecond)

	// 迁移 w1 -> w2 并收尾, 使 w1 无玩家驻留, 可安全滚动更新.
	if status, body := postMigration(t, cfg, "/admin/migration/start", map[string]any{"targetNodeIds": []string{workerW2NodeID}}); status != http.StatusAccepted {
		t.Fatalf("start migration status=%d body=%s", status, body)
	}
	waitMigrationConverged(t, cfg, 60*time.Second)
	waitWorkerState(t, redisCli, workerW2NodeID, actorinfra.WorkerStateServing, 15*time.Second)
	if status, body := postMigration(t, cfg, "/admin/migration/finish-forward", nil); status != http.StatusOK {
		t.Fatalf("finish-forward status=%d body=%s", status, body)
	}
	if status, body := postMigration(t, cfg, "/admin/migration/finalize", nil); status != http.StatusOK {
		t.Fatalf("finalize status=%d body=%s", status, body)
	}
	waitPlayerRegistryNode(t, redisCli, playerA, workerW2NodeID, 15*time.Second)

	// 重启 w1 模拟滚动发布新版本: 新实例重新注册, 并以启动参数把接入状态复位为 serving.
	runDocker(t, "restart", cfg.w1Container)
	after := waitWorkerInstanceChanged(t, redisCli, workerW1NodeID, before.InstanceID, 40*time.Second)
	if after.State != actorinfra.WorkerStateServing {
		t.Fatalf("滚动更新后 w1 状态=%s, 期望 serving", after.State)
	}

	// 已迁移玩家 A 不受源重启影响: 心跳直达 w2, Registry 仍指向 w2.
	if _, err := sessA.SendReq(&pbc2s.HeartbeatReq{}); err != nil {
		t.Fatalf("w1 滚动更新后玩家 A 心跳失败: %v", err)
	}
	sent, failed, firstErr := hb.snapshot()
	if sent == 0 || failed > 0 {
		t.Fatalf("滚动更新期间心跳异常: sent=%d failed=%d err=%v", sent, failed, firstErr)
	}
	waitPlayerRegistryNode(t, redisCli, playerA, workerW2NodeID, 5*time.Second)
}

// TestPlayerMigrationCrossHost 覆盖跨物理服(host 级)迁移:
// 源物理服(host=1)的 w1 上玩家整机迁往目标物理服(host=2)的 w5, 全程业务不中断.
// 玩家数据仍按其逻辑服(ServerStore 归属)存储于 game_<逻辑服ID>, 故搬迁无需跨库搬数据.
func TestPlayerMigrationCrossHost(t *testing.T) {
	cfg := loadMigrationConfig(t)

	mongoCli := itMongo(t, cfg.mongoURI)
	redisCli := itRedis(t, cfg.redisAddr)
	ensureServer(t, cfg.itConfig, mongoCli)

	// 前置: w1=serving(host=1 源), w5=standby(host=2 目标); 复位上一轮迁移残留.
	ensureWorkerStates(t, redisCli, map[string]actorinfra.WorkerAdmissionState{
		workerW1NodeID: actorinfra.WorkerStateServing,
		workerW5NodeID: actorinfra.WorkerStateStandby,
	})
	// 无论成败, 结束前复位两端状态, 避免影响后续用例.
	t.Cleanup(func() {
		ensureWorkerStates(t, redisCli, map[string]actorinfra.WorkerAdmissionState{
			workerW1NodeID: actorinfra.WorkerStateServing,
			workerW5NodeID: actorinfra.WorkerStateStandby,
		})
	})

	signKey, err := utils.LoadSignKey(cfg.signKeyPath)
	if err != nil {
		t.Fatalf("load sign key %s failed: %v", cfg.signKeyPath, err)
	}

	// 步骤1: 玩家 A 落到源物理服(host=1)的 w1, 保持周期心跳作为迁移期流量.
	sessA, playerA := loginPlayerOnWorker(t, cfg, signKey, redisCli, workerW1NodeID)
	defer sessA.Close()
	hb, stopHB := startHeartbeat(sessA)
	defer stopHB()
	time.Sleep(300 * time.Millisecond)

	// 步骤2: 从 w1 发起跨物理服迁移到 w5, 并声明目标物理服为 host=2.
	status, body := postMigration(t, cfg, "/admin/migration/start", map[string]any{
		"targetNodeIds": []string{workerW5NodeID},
		"targetHostId":  crossHostID,
	})
	if status != http.StatusAccepted {
		t.Fatalf("cross-host start migration status=%d body=%s", status, body)
	}

	// 步骤3: 源排空; 目标进入接收(或迁移极快已收敛为 serving).
	waitWorkerState(t, redisCli, workerW1NodeID, actorinfra.WorkerStateDraining, 5*time.Second)
	waitWorkerStateIn(t, redisCli, workerW5NodeID,
		[]actorinfra.WorkerAdmissionState{actorinfra.WorkerStateReceiving, actorinfra.WorkerStateServing}, 5*time.Second)

	// 步骤4: 等待跨物理服迁移收敛.
	snap := waitMigrationConverged(t, cfg, 60*time.Second)
	if snap.TargetNodeID != workerW5NodeID {
		t.Fatalf("跨服迁移目标=%s, 期望 %s", snap.TargetNodeID, workerW5NodeID)
	}
	if snap.MigratedActorCount < 1 {
		t.Fatalf("跨服迁移已收敛但 MigratedActorCount=%d", snap.MigratedActorCount)
	}

	// 步骤5: 收敛后目标开放接入, 玩家 A 的 Registry 指向 host=2 的 w5.
	waitWorkerState(t, redisCli, workerW5NodeID, actorinfra.WorkerStateServing, 15*time.Second)
	waitPlayerRegistryNode(t, redisCli, playerA, workerW5NodeID, 15*time.Second)

	// 步骤6: 迁移收敛后玩家 A 仍可服务(数据按逻辑服归属落盘, 不随物理服变化).
	if _, err := sessA.SendReq(&pbc2s.HeartbeatReq{}); err != nil {
		t.Fatalf("跨服迁移收敛后玩家 A 心跳失败: %v", err)
	}

	// 步骤7: 迁移收尾.
	if status, body := postMigration(t, cfg, "/admin/migration/finish-forward", nil); status != http.StatusOK {
		t.Fatalf("cross-host finish-forward status=%d body=%s", status, body)
	}
	if status, body := postMigration(t, cfg, "/admin/migration/finalize", nil); status != http.StatusOK {
		t.Fatalf("cross-host finalize status=%d body=%s", status, body)
	}
	waitPlayerRegistryNode(t, redisCli, playerA, workerW5NodeID, 5*time.Second)

	// 全程心跳无失败才视为跨物理服迁移不影响在线会话.
	stopHB()
	sent, failed, firstErr := hb.snapshot()
	if sent == 0 {
		t.Fatal("跨服迁移期间未观测到任何心跳, 用例未有效覆盖持续流量")
	}
	if failed > 0 {
		t.Fatalf("跨服迁移期间心跳失败 %d/%d, 首个错误: %v", failed, sent, firstErr)
	}
}

// TestServerMapMigrateHost 覆盖物理服合服搬迁的映射层: 经 platform 批量改归属到目标物理服.
// 结束时精确还原原归属, 避免影响共享栈上的其他用例.
func TestServerMapMigrateHost(t *testing.T) {
	cfg := loadMigrationConfig(t)
	mongoCli := itMongo(t, cfg.mongoURI)
	ensureServer(t, cfg.itConfig, mongoCli)

	// 记录原归属, 结束前用 set-host 精确还原.
	origHost := serverHost(t, mongoCli, cfg.serverID)
	t.Cleanup(func() {
		postPlatformJSON(t, cfg, "/server/set-host", map[string]any{
			"id": cfg.serverID, "host_id": origHost,
		})
	})

	// 先把逻辑服置于源物理服(恒等映射), 使批量搬迁确定性生效.
	if status, body := postPlatformJSON(t, cfg, "/server/set-host", map[string]any{
		"id": cfg.serverID, "host_id": cfg.serverID,
	}); status != http.StatusOK {
		t.Fatalf("set-host status=%d body=%s", status, body)
	}
	if got := serverHost(t, mongoCli, cfg.serverID); got != cfg.serverID {
		t.Fatalf("set-host 后归属=%d, 期望 %d", got, cfg.serverID)
	}

	// 批量搬迁: 源物理服(host=1) -> 目标物理服(host=2).
	status, body := postPlatformJSON(t, cfg, "/server/migrate-host", map[string]any{
		"from_host_id": cfg.serverID, "to_host_id": crossHostID,
	})
	if status != http.StatusOK {
		t.Fatalf("migrate-host status=%d body=%s", status, body)
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Affected int64 `json:"affected"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("decode migrate-host resp failed: %v body=%s", err, body)
	}
	if resp.Data.Affected < 1 {
		t.Fatalf("migrate-host affected=%d, 期望 >=1", resp.Data.Affected)
	}

	// 权威归属已切到目标物理服.
	if got := serverHost(t, mongoCli, cfg.serverID); got != crossHostID {
		t.Fatalf("migrate-host 后归属=%d, 期望 %d", got, crossHostID)
	}
}

// serverHost 读取逻辑服当前归属的物理服 ID(权威来源 platform.servers).
func serverHost(t *testing.T, mongoCli *mongo.Client, serverID int64) int64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	coll := mongoCli.Database(mongomodels.DBPlatform).Collection(mongomodels.CollServer)
	var doc struct {
		HostID int64 `bson:"hostId"`
	}
	if err := coll.FindOne(ctx, bson.M{"id": serverID}).Decode(&doc); err != nil {
		t.Fatalf("query server %d host failed: %v", serverID, err)
	}
	return doc.HostID
}

// postPlatformJSON 以 JSON 调用 platform HTTP 接口, 返回状态码与响应体.
func postPlatformJSON(t *testing.T, cfg migrationConfig, path string, body any) (int, string) {
	t.Helper()

	data, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal platform body failed: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, cfg.platformURLRoot+path, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("new platform request failed: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	cli := &http.Client{Timeout: 15 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("call platform %s failed: %v", path, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(respBody)
}
