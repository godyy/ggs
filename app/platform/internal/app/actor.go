package app

import (
	"github.com/godyy/gactor"
	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggs/internal/base/nodeutil"
	"github.com/godyy/ggs/internal/infra/actor"
	"github.com/godyy/ggs/internal/infra/actor/service"
	"github.com/godyy/ggskit/infra/cluster"
	pkgerrors "github.com/pkg/errors"
)

func (a *appImpl) startActor() error {
	selfNodeId := cluster.MakeNodeID(consts.NodePlatform, nodeutil.MakeServerNodeName(Env().ServerID()))

	// 创建注册表.
	var err error
	a.actorRegistry, err = actor.CreateRegistry(&actor.RegistryConfig{
		RedisCli: a.redisClient,
	})
	if err != nil {
		return pkgerrors.WithMessage(err, "new actor registry")
	}
	a.actorServerStore, err = actor.CreateServerStore(&actor.ServerStoreConfig{
		RedisCli: a.redisClient,
	})
	if err != nil {
		return pkgerrors.WithMessage(err, "new actor server store")
	}
	a.actorRouter = actor.NewRouter(actor.RouterConfig{
		ServerStore: a.actorServerStore,
	})
	a.actorRouter.SetNodes([]*cluster.Node{
		selfNode(""),
	}, true)

	// 创建Actor服务.
	a.actorService, err = service.NewOneWayService(&service.ServiceConfig{
		NodeId:  selfNodeId,
		Handler: a,
	})
	if err != nil {
		return pkgerrors.WithMessage(err, "new actor service")
	}
	a.actorCodec = actor.NewCodec()
	if err != nil {
		return pkgerrors.WithMessage(err, "new actor codec")
	}

	// 启动actor服务
	if err := a.actorService.Start(); err != nil {
		return err
	}

	return nil
}

func (a *appImpl) stopActor() error {
	return a.actorService.Stop()
}

// GetActorRegistry 获取 Actor 注册表.
func (a *appImpl) GetActorRegistry() gactor.ActorRegistry {
	return a.actorRegistry
}

// GetActorRouter 获取 Actor 路由.
func (a *appImpl) GetActorRouter() gactor.ActorRouter {
	return a.actorRouter
}

// GetNetAgent 获取网络代理.
func (a *appImpl) GetNetAgent() gactor.NetAgent {
	return a
}

// GetPacketCodec 获取数据包编解码器.
func (a *appImpl) GetPacketCodec() gactor.PacketCodec {
	return a.actorCodec
}

// GetTimeSystem 获取时间系统.
func (a *appImpl) GetTimeSystem() gactor.TimeSystem {
	return gactor.DefTimeSystem
}

// GetMonitor 获取监控器.
func (a *appImpl) GetMonitor() gactor.ServiceMonitor {
	return nil
}

// Send2Node 发送字节数据 b 到 nodeId 指定的节点.
func (a *appImpl) Send2Node(nodeId string, b []byte) error {
	return a.cluster.Send2Node(nodeId, b)
}

func ActorRegistry() gactor.ActorRegistry {
	return appInst.actorRegistry
}

// ActorServerStore 获取 Actor 归属存储.
func ActorServerStore() *actor.ServerStore {
	return appInst.actorServerStore
}

// ActorService 获取 Actor 服务.
func ActorService() *actor.Service {
	return appInst.actorService
}
