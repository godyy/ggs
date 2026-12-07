//go:build integration

// Package mode_test 提供黄金链路集成测试, 以纯客户端形态覆盖:
// 登录 -> 进游 -> 玩法(改昵称) -> 异步落盘.
//
// 依赖外部栈(不复用进程内服务), 默认对接 docker/dev/docker-compose.yaml:
//   - login HTTP:      http://localhost:8080/api/v1
//   - platform HTTP:   http://localhost:8081/api/v1
//   - agent TCP:       localhost:21001
//   - mongodb:         mongodb://localhost:27017
//
// 地址可用环境变量覆盖, 详见 itConfig.
package mode_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/godyy/ggs/app/client/internal/mode/internal/session"
	"github.com/godyy/ggs/app/client/internal/mode/internal/utils"
	"github.com/godyy/ggs/internal/base/consts"
	playerpkg "github.com/godyy/ggs/internal/infra/actor/model/player"
	pbc2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/c2s"
	mongomodels "github.com/godyy/ggs/internal/infra/mongo/models"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// itConfig 集成测试对接的外部栈配置.
type itConfig struct {
	loginURLRoot    string // login HTTP 根地址
	platformURLRoot string // platform HTTP 根地址
	agentAddr       string // agent TCP 地址
	mongoURI        string // mongodb 连接串
	signKeyPath     string // 用户token签名私钥路径
	serverID        int64  // 测试区服ID
}

// loadITConfig 读取环境变量, 未设置时使用 dev 默认值.
func loadITConfig(t *testing.T) itConfig {
	t.Helper()

	serverID := int64(1)
	if v := os.Getenv("GGS_IT_SERVER_ID"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			t.Fatalf("invalid GGS_IT_SERVER_ID %q: %v", v, err)
		}
		serverID = id
	}

	signKeyPath := os.Getenv("GGS_IT_SIGN_KEY")
	if signKeyPath == "" {
		signKeyPath = filepath.Join(repoRoot(t), "configs", "secret_key", "auth_priv.pem")
	}

	return itConfig{
		loginURLRoot:    envOr("GGS_IT_LOGIN_URL", "http://localhost:8080/api/v1"),
		platformURLRoot: envOr("GGS_IT_PLATFORM_URL", "http://localhost:8081/api/v1"),
		agentAddr:       envOr("GGS_IT_AGENT_ADDR", "localhost:21001"),
		mongoURI:        envOr("GGS_IT_MONGO_URI", "mongodb://localhost:27017"),
		signKeyPath:     signKeyPath,
		serverID:        serverID,
	}
}

// envOr 返回环境变量值, 为空时回退默认值.
func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// repoRoot 从当前工作目录向上查找 go.mod, 定位仓库根目录.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("get wd failed: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

// TestGoldenPath 覆盖「登录 -> 进游 -> 玩法 -> 落盘」黄金链路.
func TestGoldenPath(t *testing.T) {
	cfg := loadITConfig(t)

	// 连接 mongodb, 用于前置校验与落盘断言.
	mongoCli, err := mongo.Connect(options.Client().ApplyURI(cfg.mongoURI))
	if err != nil {
		t.Fatalf("connect mongo failed: %v", err)
	}
	t.Cleanup(func() { _ = mongoCli.Disconnect(context.Background()) })

	pingCtx, pingCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer pingCancel()
	if err := mongoCli.Ping(pingCtx, nil); err != nil {
		t.Fatalf("ping mongo failed: %v", err)
	}

	// 确保目标区服存在(角色创建的前置校验依赖 platform.servers).
	ensureServer(t, cfg, mongoCli)

	// 加载签名私钥并生成用户token.
	signKey, err := utils.LoadSignKey(cfg.signKeyPath)
	if err != nil {
		t.Fatalf("load sign key %s failed: %v", cfg.signKeyPath, err)
	}
	uid := fmt.Sprintf("it_%d", time.Now().UnixNano())
	userToken, err := utils.GenUserToken(signKey, uid)
	if err != nil {
		t.Fatalf("gen user token failed: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 确保角色存在并换取登录令牌.
	characterID, err := utils.EnsureCharacter(ctx, cfg.loginURLRoot, userToken, cfg.serverID)
	if err != nil {
		t.Fatalf("ensure character failed: %v", err)
	}
	agentToken, err := utils.LoginCharacter(ctx, cfg.loginURLRoot, userToken, characterID)
	if err != nil {
		t.Fatalf("login character failed: %v", err)
	}

	// 连接网关并登录进游.
	sess, err := session.Dial(cfg.agentAddr, nil, nil, nil)
	if err != nil {
		t.Fatalf("dial agent %s failed: %v", cfg.agentAddr, err)
	}
	t.Cleanup(sess.Close)

	loginResp, err := sess.SendReq(&pbc2s.LoginReq{Token: agentToken, ProtocolVersion: consts.ProtocolVersion})
	if err != nil {
		t.Fatalf("send login req failed: %v", err)
	}
	resp, ok := loginResp.(*pbc2s.LoginResp)
	if !ok {
		t.Fatalf("unexpected login resp type %T", loginResp)
	}
	if resp.Character == nil || resp.Character.Base == nil {
		t.Fatalf("login resp missing character base: %+v", resp)
	}
	if resp.Character.Base.Id != characterID {
		t.Fatalf("login character id mismatch: got %d want %d", resp.Character.Base.Id, characterID)
	}

	// 玩法: 修改昵称, 触发异步落盘.
	newName := fmt.Sprintf("hero_%d", time.Now().UnixNano()%1_000_000)
	modifyResp, err := sess.SendReq(&pbc2s.ModifyNameReq{Name: newName})
	if err != nil {
		t.Fatalf("send modify name req failed: %v", err)
	}
	if resp, ok := modifyResp.(*pbc2s.ModifyNameResp); !ok || resp.Name != newName {
		t.Fatalf("unexpected modify name resp: %+v", modifyResp)
	}

	// 等待异步 persist 落盘并断言 mongodb 中的昵称.
	waitPersistedName(t, mongoCli, cfg.serverID, characterID, newName, 30*time.Second)
}

// ensureServer 确保 platform.servers 中存在目标区服记录.
// 记录缺失时通过 platform HTTP 接口创建, 忠实还原平台创建服务器链路.
func ensureServer(t *testing.T, cfg itConfig, mongoCli *mongo.Client) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	coll := mongoCli.Database(mongomodels.DBPlatform).Collection(mongomodels.CollServer)
	err := coll.FindOne(ctx, bson.M{"id": cfg.serverID}).Err()
	if err == nil {
		return // 已存在, 跳过创建.
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		t.Fatalf("query server failed: %v", err)
	}

	body := fmt.Sprintf(`{"id":%d,"name":"it-server-%d"}`, cfg.serverID, cfg.serverID)
	httpCli := &http.Client{Timeout: 10 * time.Second}
	resp, err := httpCli.Post(cfg.platformURLRoot+"/server/create", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("create server via platform failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		t.Fatalf("create server via platform status %d: %s", resp.StatusCode, string(data))
	}
}

// persistedPlayer 落盘玩家文档的最小投影.
type persistedPlayer struct {
	Modules struct {
		Base struct {
			Name string `bson:"name"`
		} `bson:"base"`
	} `bson:"modules"`
}

// waitPersistedName 轮询 mongodb, 直到玩家昵称落盘为期望值.
func waitPersistedName(t *testing.T, mongoCli *mongo.Client, serverID, characterID int64, want string, timeout time.Duration) {
	t.Helper()

	coll := mongoCli.Database(fmt.Sprintf("game_%d", serverID)).Collection(playerpkg.DBColl)
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		var doc persistedPlayer
		err := coll.FindOne(ctx, bson.M{"_id": characterID}).Decode(&doc)
		cancel()
		if err == nil {
			last = doc.Modules.Base.Name
			if last == want {
				return
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("player %d 未在 %s 内落盘昵称 %q, 实际 %q", characterID, timeout, want, last)
}
