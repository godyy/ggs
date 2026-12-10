package player

import (
	"github.com/godyy/ggs/app/game/internal/handler"
	"github.com/godyy/ggs/internal/gdconf"
	"github.com/godyy/ggs/internal/infra/actor"
	"github.com/godyy/ggs/internal/infra/actor/actors"
	"github.com/godyy/ggs/internal/infra/actor/model/player"
	"github.com/godyy/ggs/internal/infra/actor/protocol/pb/c2s"
	pbcommon "github.com/godyy/ggs/internal/infra/actor/protocol/pb/common"
	"github.com/godyy/ggs/internal/utils/validate"
)

// handleModifyName 修改玩家名称
func handleModifyName(c *actor.Context, req *c2s.ModifyNameReq) (*c2s.ModifyNameResp, error) {
	// 名称校验: 非空、长度范围、不含不可见字符.
	if !validate.NotBlank(req.Name) ||
		!validate.RuneLenIn(req.Name, int(gdconf.Global().PlayerNameMinRune), int(gdconf.Global().PlayerNameMaxRune)) ||
		!validate.Visible(req.Name) {
		return nil, actor.WithPbError(pbcommon.ErrCode_ECInvalidParam)
	}

	p := actor.CtxActor[*actors.Player](c)
	m := actor.GetActorModule[*player.BaseInfo](p, true)
	oldName := m.Name
	m.Name = req.Name
	p.SetDirtyModules(m)
	handler.Logger().Debugf("player %d modify name %s to %s", p.ID(), oldName, m.Name)
	return &c2s.ModifyNameResp{Name: req.Name}, nil
}
