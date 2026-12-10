package player

import (
	"github.com/godyy/ggs/app/game/internal/systems"
	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggs/internal/gdconf"
	"github.com/godyy/ggs/internal/infra/actor"
	pbc2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/c2s"
	pbcommon "github.com/godyy/ggs/internal/infra/actor/protocol/pb/common"
	"github.com/godyy/ggs/internal/utils/validate"
)

func handleUseItem(c *actor.Context, req *pbc2s.UseItemReq) (*pbc2s.UseItemResp, error) {
	// 道具ID非0.
	if req.ItemId == 0 {
		return nil, actor.WithPbError(pbcommon.ErrCode_ECInvalidPacket)
	}
	// 使用数量须为正且不超过上限, 防止异常大值.
	if !validate.InRange(req.Num, 1, consts.ItemUseNumMax) {
		return nil, actor.WithPbError(pbcommon.ErrCode_ECInvalidParam)
	}
	// 道具必须存在于配置表.
	if gdconf.TblItem().ByID(req.ItemId) == nil {
		return nil, actor.WithPbError(pbcommon.ErrCode_ECItemNotExists)
	}

	left, ok := systems.Items.UseItem(c, req.ItemId, req.Num)
	if !ok {
		return nil, actor.WithPbError(pbcommon.ErrCode_ECItemNotEnough)
	}

	return &pbc2s.UseItemResp{
		ItemId:  req.ItemId,
		Num:     req.Num,
		LeftNum: left,
	}, nil
}
