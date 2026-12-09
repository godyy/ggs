package app

import (
	"errors"
	"fmt"
	"time"

	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggs/internal/base/logger"
	ggsutils "github.com/godyy/ggs/internal/utils"
	"github.com/godyy/ggskit/infra/cluster"
	"github.com/godyy/ggskit/utils"
)

// startCluster 启动集群相关.
func (a *appImpl) startCluster() error {
	// 获取IP地址
	ip := utils.ResolveLocalIPv4()

	// 创建cluster
	port := a.config.Cluster.Port
	if port == 0 {
		return errors.New("cluster port not specified")
	}
	node := selfNode(fmt.Sprintf("%s:%d", ip, port))

	// 注入 S2S 握手协议版本, 与 C2S 共用同一版本常量, 避免双源漂移.
	a.config.Cluster.Core.Handshake.Version = uint32(consts.ProtocolVersion)

	clusterCfg := &cluster.ServiceConfig{
		Core:           &a.config.Cluster.Core,
		Self:           node,
		CenterListener: a,
		Handler:        a,
		Logger:         logger.GetFramework(),
	}
	if a.env.Debug() {
		clusterCfg.DefCtxTimeout = time.Hour * 1
	}
	cluster, err := cluster.NewService(clusterCfg)
	if err != nil {
		return err
	}

	// 启动cluster
	if err := cluster.Start(); err != nil {
		return err
	}

	a.cluster = cluster
	return nil
}

func (a *appImpl) stopCluster() error {
	a.cluster.Stop()
	return nil
}

// OnNodeBytes 处理节点字节数据.
// 当节点字节数据到达时，会调用此方法.
func (a *appImpl) OnNodeBytes(remoteNodeId string, data []byte) error {
	return a.actorService.HandlePacket(remoteNodeId, data)
}

// OnNodeEvents 处理节点变更事件.
func (a *appImpl) OnNodeEvents(events []cluster.NodeEvent) {
	if a.actorRouter == nil {
		return
	}
	a.actorRouter.UpdateEvents(events)
}

// OnNodesSync 处理节点全量同步事件.
func (a *appImpl) OnNodesSync(nodes []*cluster.Node) {
	if a.actorRouter == nil {
		return
	}
	allNodes := append([]*cluster.Node{
		selfNode(""),
	}, nodes...)
	a.actorRouter.SetNodes(allNodes, true)
}

func selfNode(addr string) *cluster.Node {
	if Env().IsWorker() {
		node, err := ggsutils.NewWorkerNode(Env().WorkerID(), Env().ServerID(), addr)
		if err != nil {
			panic(err)
		}
		return node
	}
	return ggsutils.NewServerNode(consts.NodeGame, Env().ServerID(), addr)
}
