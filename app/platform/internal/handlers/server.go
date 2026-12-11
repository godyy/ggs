package handlers

import (
	"context"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/godyy/gactor"
	"github.com/godyy/ggs/app/platform/internal/app"
	"github.com/godyy/ggs/app/platform/internal/infra/repo"
	"github.com/godyy/ggs/app/platform/internal/models/httpproto"
	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggs/internal/infra/actor"
	pbs2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/s2s"
	mongomodels "github.com/godyy/ggs/internal/infra/mongo/models"
	"github.com/godyy/ggs/internal/utils"
	"github.com/godyy/ggs/internal/utils/ginutils"
	"github.com/godyy/ggskit/infra/cluster"
	"github.com/pkg/errors"
	pkgerrors "github.com/pkg/errors"
)

type serverHandler struct{}

func init() {
	reigsterHandler(&serverHandler{})
}

// groupPath 返回路由组路径.
func (s *serverHandler) groupPath() string {
	return "/server"
}

// setupRoutes 配置路由.
func (s *serverHandler) setupRoutes(root *gin.RouterGroup, version string) {
	group := root.Group(s.groupPath())
	{
		group.GET("/list", ginutils.WrapHandlerQueryJson(s.handleServerList))
		group.POST("/create", ginutils.WrapHandlerJsonNone(s.handleServerCreate))
		group.POST("/set-host", ginutils.WrapHandlerJsonNone(s.handleServerSetHost))
		group.POST("/migrate-host", ginutils.WrapHandlerJsonJson(s.handleServerMigrateHost))
		group.POST("/reload-gdconf", ginutils.WrapHandlerJsonJson(s.handleServerReloadGDConf))
	}
}

func (s *serverHandler) handleServerCreate(c *gin.Context, req *httpproto.ServerCreateReq) error {
	nodeId := cluster.MakeNodeID(consts.NodeGame, utils.MakeServerNodeName(req.ID))

	// 创建服务器.
	server := &mongomodels.Server{
		ID:     req.ID,
		Name:   req.Name,
		NodeId: nodeId,
		HostId: req.ID, // 默认恒等映射(1:1), 合服时再调整物理服归属.
	}
	if err := repo.Server.CreateServer(context.Background(), server); err != nil {
		return err
	}

	// 预注册服务器 Actor.
	if _, err := app.ActorRegistry().RegisterActor(gactor.ActorRegisterParams{
		UID: gactor.ActorUID{
			Category: actor.CategoryServer.ActorCategory(),
			ID:       server.ID,
		},
		NodeId:  server.NodeId,
		LeaseId: app.ActorRegistry().MakeLeaseID(),
	}); err != nil {
		return err
	}
	return nil
}

// 服务器列表分页默认值.
const (
	defaultServerPage     = 1
	defaultServerPageSize = 20
	maxServerPageSize     = 100
)

// handleServerList 分页获取服务器列表.
func (s *serverHandler) handleServerList(c *gin.Context, req *httpproto.ServerListReq, resp *httpproto.ServerListResp) error {
	// 规范化分页参数.
	page, pageSize := req.Page, req.PageSize
	if page <= 0 {
		page = defaultServerPage
	}
	if pageSize <= 0 {
		pageSize = defaultServerPageSize
	}
	if pageSize > maxServerPageSize {
		pageSize = maxServerPageSize
	}

	skip := int64(page-1) * int64(pageSize)
	servers, total, err := repo.Server.ListServers(c, skip, int64(pageSize))
	if err != nil {
		return pkgerrors.WithMessage(err, "list servers")
	}

	resp.Total = total
	resp.Page = page
	resp.PageSize = pageSize
	resp.Servers = make([]httpproto.ServerInfo, len(servers))
	for i, server := range servers {
		resp.Servers[i] = httpproto.ServerInfo{
			ID:     server.ID,
			Name:   server.Name,
			NodeId: server.NodeId,
			HostId: server.HostId,
		}
	}
	return nil
}

// handleServerSetHost 设置逻辑服的物理服归属.
func (s *serverHandler) handleServerSetHost(c *gin.Context, req *httpproto.ServerSetHostReq) error {
	if err := app.ServerMap().SetServerHost(c, req.ID, req.HostId); err != nil {
		return err
	}
	return nil
}

// handleServerMigrateHost 将源物理服上的全部逻辑服批量改归属到目标物理服(合服搬迁).
func (s *serverHandler) handleServerMigrateHost(c *gin.Context, req *httpproto.ServerMigrateHostReq, resp *httpproto.ServerMigrateHostResp) error {
	if req.FromHostId <= 0 || req.ToHostId <= 0 {
		return errors.New("from_host_id and to_host_id must be greater than 0")
	}
	affected, err := app.ServerMap().MigrateHost(c, req.FromHostId, req.ToHostId)
	if err != nil {
		return pkgerrors.WithMessage(err, "migrate host")
	}
	resp.Affected = affected
	return nil
}

// handleServerReloadGDConf 热加载 gdconf.
func (s *serverHandler) handleServerReloadGDConf(c *gin.Context, req *httpproto.ServerReloadGDConfReq, resp *httpproto.ServerReloadGDConfResp) error {
	serverIds := req.ServerIds

	if req.AllServers {
		var err error
		ctx, cancel := context.WithTimeout(c, 5*time.Second)
		serverIds, err = repo.Server.GetAllServerIds(ctx)
		if err != nil {
			cancel()
			return pkgerrors.WithMessage(err, "get all server ids failed")
		}
		cancel()
	}

	if len(serverIds) == 0 {
		return errors.New("no servers")
	}

	if !req.All && len(req.Tables) == 0 {
		return errors.New("no tables")
	}

	const batchLimit = 100
	const reloadTimeout = 10 * time.Second

	i := 0
	for i < len(serverIds) {
		j := i + batchLimit
		if j > len(serverIds) {
			j = len(serverIds)
		}
		wg := sync.WaitGroup{}
		chFailed := make(chan httpproto.ServerReloadFailed, batchLimit)
		for i < j {
			wg.Add(1)
			go func(serverId int64) {
				defer wg.Done()
				msg, err := app.ActorService().RPCWithTimeout(gactor.ActorUID{
					Category: actor.CategoryServer.ActorCategory(),
					ID:       serverId,
				}, &pbs2s.ReloadGDConfReq{
					Version: req.Version,
					All:     req.All,
					Tables:  req.Tables,
				}, reloadTimeout)
				if err != nil {
					chFailed <- httpproto.ServerReloadFailed{
						ServerId: serverId,
						Error:    err.Error(),
					}
					return
				}
				resp := msg.(*pbs2s.ReloadGDConfResp)
				if !resp.Success {
					chFailed <- httpproto.ServerReloadFailed{
						ServerId: serverId,
						Error:    resp.Err,
					}
					return
				}
			}(serverIds[i])
			i++
		}
		wg.Wait()
		for len(chFailed) > 0 {
			resp.ServerFailed = append(resp.ServerFailed, <-chFailed)
		}
	}

	resp.Success = len(resp.ServerFailed) == 0

	return nil
}
