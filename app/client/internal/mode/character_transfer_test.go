//go:build integration

// 玩家离线转服 E2E 集成测试, 以纯客户端形态覆盖 platform /character/transfer 闭环:
// 登录源逻辑服(触发落盘) -> 强制离线 -> 转服 -> 跨库复制 + 归属转移 -> 幂等重放,
// 以及在线角色拒绝转服与 per-UID 登录锁在 login / platform 之间的互斥.
//
// 依赖外部栈(默认对接 docker/dev/docker-compose.yaml), 配置与辅助函数复用 migration_test.go.
package mode_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/godyy/ggs/app/client/internal/mode/internal/utils"
	"github.com/godyy/ggs/internal/base/consts"
	actorinfra "github.com/godyy/ggs/internal/infra/actor"
	"github.com/godyy/ggs/internal/infra/actor/model"
	playerpkg "github.com/godyy/ggs/internal/infra/actor/model/player"
	pbc2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/c2s"
	mongomodels "github.com/godyy/ggs/internal/infra/mongo/models"
	ggsutils "github.com/godyy/ggs/internal/utils"
	goredis "github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// platformResp platform 通用响应体.
type platformResp struct {
	Code int             `json:"code"` // 0 表示成功, 非0 表示失败
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// decodePlatformResp 解析 platform 响应体.
func decodePlatformResp(t *testing.T, body string) platformResp {
	t.Helper()
	var r platformResp
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatalf("decode platform resp failed: %v body=%s", err, body)
	}
	return r
}

// deletePlayerRegistry 删除玩家 Actor 的运行时位置, 使角色在转服前置校验中视为离线.
func deletePlayerRegistry(t *testing.T, redisCli *goredis.Client, playerID int64) {
	t.Helper()
	key := fmt.Sprintf("actor_reg:%d:%d", actorinfra.CategoryPlayer.ActorCategory(), playerID)
	if err := redisCli.Del(context.Background(), key).Err(); err != nil {
		t.Fatalf("delete player %d registry failed: %v", playerID, err)
	}
}

// assertActorServer 断言玩家稳定归属(ServerStore)已指向期望逻辑服.
func assertActorServer(t *testing.T, redisCli *goredis.Client, playerID, want int64) {
	t.Helper()
	key := fmt.Sprintf("actor_server:%d:%d", actorinfra.CategoryPlayer.ActorCategory(), playerID)
	got, err := redisCli.Get(context.Background(), key).Int64()
	if err != nil {
		t.Fatalf("read actor server of player %d failed: %v", playerID, err)
	}
	if got != want {
		t.Fatalf("actor server = %d; 期望 %d", got, want)
	}
}

// playerDocName 读取指定逻辑服库中的玩家昵称, 返回昵称与是否存在.
func playerDocName(t *testing.T, mongoCli *mongo.Client, serverID, playerID int64) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	coll := mongoCli.Database(model.GameDBName(serverID)).Collection(playerpkg.DBColl)
	var doc persistedPlayer
	if err := coll.FindOne(ctx, bson.M{"_id": playerID}).Decode(&doc); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return "", false
		}
		t.Fatalf("query player %d@%d failed: %v", playerID, serverID, err)
	}
	return doc.Modules.Base.Name, true
}

// characterServerID 读取角色当前归属的逻辑服 ID.
func characterServerID(t *testing.T, mongoCli *mongo.Client, characterID int64) int64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	coll := mongoCli.Database(mongomodels.DBPlatform).Collection(mongomodels.CollCharacter)
	var doc mongomodels.Character
	if err := coll.FindOne(ctx, bson.M{"id": characterID}).Decode(&doc); err != nil {
		t.Fatalf("query character %d failed: %v", characterID, err)
	}
	return doc.ServerID
}

// transferOffline 执行离线转服. 每次尝试前清除 Registry 位置, 并对"在线"竞争重试, 降低用例抖动.
func transferOffline(t *testing.T, cfg migrationConfig, redisCli *goredis.Client, characterID, fromServerID, toServerID int64) platformResp {
	t.Helper()

	var last platformResp
	for i := 0; i < 20; i++ {
		deletePlayerRegistry(t, redisCli, characterID)
		_, body := postPlatformJSON(t, cfg, "/character/transfer", map[string]any{
			"character_id":   characterID,
			"from_server_id": fromServerID,
			"to_server_id":   toServerID,
		})
		last = decodePlatformResp(t, body)
		if last.Code == 0 {
			return last
		}
		// 仅对"角色在线"竞争重试; 其它错误直接失败.
		if strings.Contains(strings.ToLower(last.Msg), "online") {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		t.Fatalf("转服失败: code=%d msg=%s", last.Code, last.Msg)
	}
	t.Fatalf("转服重试后仍失败: code=%d msg=%s", last.Code, last.Msg)
	return last
}

// TestCharacterTransferE2E 覆盖离线转服闭环: 源库落盘 -> 转服 -> 目标库复制 + 归属转移 -> 幂等重放.
func TestCharacterTransferE2E(t *testing.T) {
	cfg := loadMigrationConfig(t)

	mongoCli := itMongo(t, cfg.mongoURI)
	redisCli := itRedis(t, cfg.redisAddr)
	ensureServer(t, cfg.itConfig, mongoCli)

	signKey, err := utils.LoadSignKey(cfg.signKeyPath)
	if err != nil {
		t.Fatalf("load sign key %s failed: %v", cfg.signKeyPath, err)
	}

	// 目标逻辑服使用独立库(game_<id+100>), 避免影响共享栈上的其它用例.
	fromServerID := cfg.serverID
	toServerID := cfg.serverID + 100

	// 步骤1: 登录玩家(源逻辑服)并触发异步落盘, 确保源库确实存在玩家数据.
	sess, characterID := loginPlayer(t, cfg, signKey, "transfer")
	name := fmt.Sprintf("xfer_%d", time.Now().UnixNano()%1_000_000)
	resp, err := sess.SendReq(&pbc2s.ModifyNameReq{Name: name})
	if err != nil {
		sess.Close()
		t.Fatalf("send modify name req failed: %v", err)
	}
	if r, ok := resp.(*pbc2s.ModifyNameResp); !ok || r.Name != name {
		sess.Close()
		t.Fatalf("unexpected modify name resp: %+v", resp)
	}
	waitPersistedName(t, mongoCli, fromServerID, characterID, name, 30*time.Second)

	// 步骤2: 关闭会话并清除 Registry 位置, 使角色满足离线转服前置.
	sess.Close()

	// 步骤3: 执行离线转服(源 -> 目标).
	if r := transferOffline(t, cfg, redisCli, characterID, fromServerID, toServerID); r.Code != 0 {
		t.Fatalf("转服失败: code=%d msg=%s", r.Code, r.Msg)
	}

	// 步骤4: 断言跨库复制: 目标库存在同一玩家数据(昵称一致).
	if got, ok := playerDocName(t, mongoCli, toServerID, characterID); !ok || got != name {
		t.Fatalf("目标库玩家数据 name=%q 存在=%v; 期望 %q", got, ok, name)
	}

	// 步骤5: 断言角色归属已更新为目标逻辑服.
	if got := characterServerID(t, mongoCli, characterID); got != toServerID {
		t.Fatalf("character server id = %d; 期望 %d", got, toServerID)
	}

	// 步骤6: 断言稳定归属(ServerStore)已转移到目标逻辑服.
	assertActorServer(t, redisCli, characterID, toServerID)

	// 步骤7: 幂等重放: 角色已归属目标, 再次转服应成功且归属不变.
	if r := transferOffline(t, cfg, redisCli, characterID, fromServerID, toServerID); r.Code != 0 {
		t.Fatalf("幂等转服失败: code=%d msg=%s", r.Code, r.Msg)
	}
	if got := characterServerID(t, mongoCli, characterID); got != toServerID {
		t.Fatalf("幂等转服后 character server id = %d; 期望 %d", got, toServerID)
	}
	assertActorServer(t, redisCli, characterID, toServerID)
}

// TestCharacterTransferOnlineRejected 覆盖在线角色拒绝转服, 且不产生任何副作用.
func TestCharacterTransferOnlineRejected(t *testing.T) {
	cfg := loadMigrationConfig(t)

	mongoCli := itMongo(t, cfg.mongoURI)
	redisCli := itRedis(t, cfg.redisAddr)
	ensureServer(t, cfg.itConfig, mongoCli)

	signKey, err := utils.LoadSignKey(cfg.signKeyPath)
	if err != nil {
		t.Fatalf("load sign key %s failed: %v", cfg.signKeyPath, err)
	}

	fromServerID := cfg.serverID
	toServerID := cfg.serverID + 100

	// 登录玩家并保持在线的运行时位置.
	sess, characterID := loginPlayer(t, cfg, signKey, "transferonline")
	defer sess.Close()
	waitPlayerRegistered(t, redisCli, characterID, 10*time.Second)

	status, body := postPlatformJSON(t, cfg, "/character/transfer", map[string]any{
		"character_id":   characterID,
		"from_server_id": fromServerID,
		"to_server_id":   toServerID,
	})
	r := decodePlatformResp(t, body)
	if status != http.StatusOK || r.Code == 0 {
		t.Fatalf("在线角色转服应失败: status=%d code=%d msg=%s", status, r.Code, r.Msg)
	}
	if !strings.Contains(strings.ToLower(r.Msg), "online") {
		t.Fatalf("错误信息应指示角色在线: %s", r.Msg)
	}

	// 无副作用: 角色归属与目标库均未发生变化.
	if got := characterServerID(t, mongoCli, characterID); got != fromServerID {
		t.Fatalf("拒绝转服后角色归属被修改: %d", got)
	}
	if _, ok := playerDocName(t, mongoCli, toServerID, characterID); ok {
		t.Fatal("拒绝转服后目标库不应存在玩家数据")
	}
}

// TestLoginLockSharedAcrossServices 覆盖转服 / 登录共用同一把 per-UID 登录锁:
// 外部持锁期间, login 签发 token 与 platform 转服均被阻塞失败; 释放后 login 恢复正常.
func TestLoginLockSharedAcrossServices(t *testing.T) {
	cfg := loadMigrationConfig(t)

	mongoCli := itMongo(t, cfg.mongoURI)
	redisCli := itRedis(t, cfg.redisAddr)
	ensureServer(t, cfg.itConfig, mongoCli)

	signKey, err := utils.LoadSignKey(cfg.signKeyPath)
	if err != nil {
		t.Fatalf("load sign key %s failed: %v", cfg.signKeyPath, err)
	}

	uid := fmt.Sprintf("it_lock_%d", time.Now().UnixNano())
	userToken, err := utils.GenUserToken(signKey, uid)
	if err != nil {
		t.Fatalf("gen user token failed: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	characterID, err := utils.EnsureCharacter(ctx, cfg.loginURLRoot, userToken, cfg.serverID)
	if err != nil {
		t.Fatalf("ensure character failed: %v", err)
	}

	// 锁 key 组装必须与共享前缀一致.
	lockKey := ggsutils.LoginLockKey(uid)
	if want := consts.LoginLockKeyPrefix + uid; lockKey != want {
		t.Fatalf("lock key = %q; 期望 %q", lockKey, want)
	}

	// 外部(模拟转服侧)先持有该锁.
	if ok, err := redisCli.SetNX(ctx, lockKey, "it-login-lock-holder", 30*time.Second).Result(); err != nil || !ok {
		t.Fatalf("hold login lock failed: ok=%v err=%v", ok, err)
	}

	// 持锁期间: login 签发 token 被阻塞至超时失败(证明 login 使用同一把锁).
	lockCtx, lockCancel := context.WithTimeout(context.Background(), 20*time.Second)
	_, loginErr := utils.LoginCharacter(lockCtx, cfg.loginURLRoot, userToken, characterID)
	lockCancel()
	if loginErr == nil {
		t.Fatal("外部持锁期间 login 应被阻塞失败")
	}

	// 持锁期间: platform 转服同样被阻塞至超时失败(证明 platform 使用同一把锁).
	_, body := postPlatformJSON(t, cfg, "/character/transfer", map[string]any{
		"character_id":   characterID,
		"from_server_id": cfg.serverID,
		"to_server_id":   cfg.serverID + 100,
	})
	r := decodePlatformResp(t, body)
	if r.Code == 0 || !strings.Contains(strings.ToLower(r.Msg), "lock") {
		t.Fatalf("外部持锁期间转服应因加锁失败: code=%d msg=%s", r.Code, r.Msg)
	}

	// 释放锁后, login 恢复正常(证明锁可正常释放且 key 一致).
	if err := redisCli.Del(ctx, lockKey).Err(); err != nil {
		t.Fatalf("release login lock failed: %v", err)
	}
	if _, err := utils.LoginCharacter(ctx, cfg.loginURLRoot, userToken, characterID); err != nil {
		t.Fatalf("释放锁后 login 应成功: %v", err)
	}
}
