package handlers

import (
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/godyy/ggs/app/platform/internal/app"
	"github.com/godyy/ggs/app/platform/internal/models/httpproto"
	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggs/internal/utils/ginutils"
	pkgerrors "github.com/pkg/errors"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type gdconfHandler struct{}

func init() {
	reigsterHandler(&gdconfHandler{})
}

// groupPath 返回路由组路径.
func (g *gdconfHandler) groupPath() string {
	return "/gdconf"
}

// setupRoutes 配置路由.
func (g *gdconfHandler) setupRoutes(root *gin.RouterGroup, version string) {
	group := root.Group(g.groupPath())
	{
		group.GET("/versions", ginutils.WrapHandlerQueryJson(g.handleVersions))
	}
}

// handleVersions 列出可用的 gdconf 版本.
// gdconf 版本库命名为 gdconf_<版本>, 直接查询数据源并去掉前缀返回版本, 无需扇出到各 game 节点.
func (g *gdconfHandler) handleVersions(c *gin.Context, req *httpproto.GDConfVersionsReq, resp *httpproto.GDConfVersionsResp) error {
	names, err := app.MongoClient().ListDatabaseNames(c, bson.D{})
	if err != nil {
		return pkgerrors.WithMessage(err, "list databases")
	}

	versions := make([]string, 0, len(names))
	for _, name := range names {
		if ver, ok := strings.CutPrefix(name, consts.GdConfDBPrefix); ok {
			versions = append(versions, ver)
		}
	}
	sort.Strings(versions)

	resp.Versions = versions
	return nil
}
