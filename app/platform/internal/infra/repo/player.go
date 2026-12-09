package repo

import (
	"context"
	"errors"

	"github.com/godyy/ggs/internal/infra/actor/model"
	pkgerrors "github.com/pkg/errors"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// ErrPlayerDataNotFound 玩家数据不存在.
var ErrPlayerDataNotFound = errors.New("player data not found")

// PlayerData 玩家数据(按逻辑服库存储)的读取与跨库复制.
type PlayerData struct {
	cli *mongo.Client
}

func NewPlayerData(cli *mongo.Client) *PlayerData {
	return &PlayerData{cli: cli}
}

// CopyPlayer 将玩家数据从源逻辑服库复制到目标逻辑服库.
// 以源文档原样整体序列化后按 _id upsert, 幂等: 重复执行结果一致.
func (p *PlayerData) CopyPlayer(ctx context.Context, fromServerID, toServerID, playerID int64) error {
	filter := bson.M{"_id": playerID}

	var raw bson.Raw
	if err := p.coll(fromServerID).FindOne(ctx, filter).Decode(&raw); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return ErrPlayerDataNotFound
		}
		return pkgerrors.WithMessage(err, "load player data")
	}

	if _, err := p.coll(toServerID).ReplaceOne(ctx, filter, raw, options.Replace().SetUpsert(true)); err != nil {
		return pkgerrors.WithMessage(err, "save player data")
	}
	return nil
}

func (p *PlayerData) coll(serverID int64) *mongo.Collection {
	return p.cli.Database(model.GameDBName(serverID)).Collection(model.CollPlayer)
}
