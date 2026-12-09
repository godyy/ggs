package actor

import (
	"context"
	"fmt"
	"time"

	"github.com/godyy/gactor"
	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggs/internal/base/nodeutil"
	"github.com/godyy/ggs/internal/infra/actor/protocol/registry/c2s"
	"github.com/godyy/ggs/internal/infra/actor/protocol/registry/s2s"
	"github.com/godyy/ggskit/infra/actor"
	"github.com/godyy/ggskit/infra/cluster"
	"go.uber.org/zap"
)

// ProtoRegistry Actor协议注册表.
var ProtoRegistry = &actor.ProtoRegistry{
	C2S: c2s.Registry,
	S2S: s2s.Registry,
}

// NewCodec 创建Actor编码器.
func NewCodec() *Codec {
	codec, _ := actor.NewCodec(&actor.CodecConfig{
		ProtoRegistry: ProtoRegistry,
	})
	return codec
}

// CreateRegistry 创建Actor注册表函数映射.
func CreateRegistry(cfg *RegistryConfig) (*Registry, error) {
	return actor.NewRegistry(cfg)
}

// CreateServerStore 创建Actor服务器存储函数映射.
func CreateServerStore(cfg *ServerStoreConfig) (*ServerStore, error) {
	return actor.NewServerStore(cfg)
}

// serverHostResolveTimeout 逻辑服->物理服 映射解析超时.
const serverHostResolveTimeout = time.Second

// ServerHostResolver 解析 逻辑服 -> 物理服 的映射.
type ServerHostResolver interface {
	// ServerHost 返回逻辑服对应的物理服ID; ok=false 表示无映射.
	ServerHost(ctx context.Context, logicalServerID int64) (hostID int64, ok bool, err error)
}

// RouterConfig Actor路由配置.
type RouterConfig struct {
	ServerStore *ServerStore
	// ServerHost 逻辑服->物理服 映射解析; 为 nil 时按恒等映射(逻辑服即物理服).
	ServerHost ServerHostResolver
}

// NewRouter 创建Actor路由.
func NewRouter(cfg RouterConfig) *Router {
	serverStore := cfg.ServerStore
	serverHost := cfg.ServerHost
	router, _ := actor.NewRouter(actor.RouterConfig{
		NodeGroup:      getNodeGroup,
		ActorFixedNode: getActorFixedNode,
		ActorNodeGroup: func(uid actor.ActorUID) (group string, ok bool) {
			return getActorNodeGroup(uid, serverStore, serverHost)
		},
	})
	return router
}

// getNodeGroup 获取节点分组.
func getNodeGroup(node *cluster.Node) (string, bool) {
	if node == nil {
		return "", false
	}
	switch node.Category {
	case consts.NodeGame:
		return makeFixedNodeGroup(node.ServerId), true
	case consts.NodeGameWorker:
		// worker 按其所属物理服(ServerId)分组, 便于按逻辑服路由与跨服迁移。
		if node.ServerId <= 0 {
			return "", false
		}
		return MakeWorkerNodeGroup(node.ServerId), true
	default:
		return "", false
	}
}

// getActorFixedNode 获取 Actor 固定节点.
func getActorFixedNode(uid gactor.ActorUID) (string, bool) {
	switch Category(uid.Category) {
	case CategoryServer:
		return cluster.MakeNodeID(consts.NodeGame, nodeutil.MakeServerNodeName(uid.ID)), true
	case CategoryChatMgr:
		return cluster.MakeNodeID(consts.NodeGame, nodeutil.MakeServerNodeName(uid.ID)), true
	case CategoryWorldChatMgr:
		// 世界聊天管理为全局单例, 固定运行在 world 节点; 节点名由 Actor ID 推导.
		return cluster.MakeNodeID(consts.NodeWorld, nodeutil.MakeServerNodeName(uid.ID)), true
	default:
		return "", false
	}
}

// getActorNodeGroup 获取Actor节点分组.
func getActorNodeGroup(uid gactor.ActorUID, serverStore *ServerStore, serverHost ServerHostResolver) (string, bool) {
	switch Category(uid.Category) {
	case CategoryPlayer:
		// 玩家有稳定区服归属(逻辑服), 经映射落到其归属物理服的 worker 分组内。
		serverID, ok := getActorServerID(uid, serverStore)
		if !ok {
			return "", false
		}
		hostID, ok, err := resolveHost(serverHost, serverID)
		if err != nil {
			logger.Get().Error("resolve server host failed",
				zap.Int64("logicalServerId", serverID),
				zap.Error(err))
			return "", false
		}
		if !ok {
			logger.Get().Info("server host not mapped", zap.Int64("logicalServerId", serverID))
			return "", false
		}
		return MakeWorkerNodeGroup(hostID), true
	default:
		return "", false
	}
}

// resolveHost 将逻辑服ID解析为物理服ID; resolver 为 nil 时按恒等映射(逻辑服即物理服).
func resolveHost(resolver ServerHostResolver, logicalID int64) (hostID int64, ok bool, err error) {
	if resolver == nil {
		return logicalID, true, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), serverHostResolveTimeout)
	defer cancel()
	return resolver.ServerHost(ctx, logicalID)
}

// getActorServerID 获取 Actor 所属服务器ID.
func getActorServerID(uid gactor.ActorUID, serverStore *ServerStore) (int64, bool) {
	switch Category(uid.Category) {
	case CategoryServer:
		return uid.ID, true
	case CategoryPlayer:
		serverID, ok, err := serverStore.GetActorServer(uid)
		if err != nil || !ok || serverID <= 0 {
			// 打印错误日志，方便排查获取玩家Actor所属服务器ID失败的问题
			if err != nil {
				logger.Get().Error("get actor server failed",
					zap.String("category", Category(uid.Category).String()),
					zap.Int64("actorId", uid.ID),
					zap.Error(err))
			}
			return 0, false
		}
		return serverID, true
	case CategoryChatMgr:
		return uid.ID, true
	case CategoryWorldChatMgr:
		return uid.ID, true
	default:
		return 0, false
	}
}

func makeFixedNodeGroup(serverID int64) string {
	return fmt.Sprintf("%s/%d", consts.NodeGame, serverID)
}

// MakeWorkerNodeGroup 返回物理服 hostID 对应的 Player worker 分组名。
// game 侧(节点归组/Actor 归组)与 agent 侧(选点)共用, 保证分组键一致。
func MakeWorkerNodeGroup(hostID int64) string {
	return fmt.Sprintf("%s/%d", consts.NodeGameWorker, hostID)
}
