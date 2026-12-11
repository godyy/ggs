package main

import (
	"github.com/godyy/ggs/internal/infra/actor/model"
	"github.com/godyy/ggs/internal/infra/actor/model/chat"
	"github.com/godyy/ggs/internal/infra/actor/model/player"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// modelTarget 模型适配接口, 屏蔽不同模型的构造与反序列化差异.
// 工具按集合名分发到对应实现, 复用模型自身的 FixVersion().
type modelTarget interface {
	// decode 从 bson 原始数据构造模型实例.
	decode(raw bson.Raw) error
	// fixVersion 执行版本迁移, 返回是否发生变更.
	fixVersion() bool
	// version 返回当前版本号.
	version() int32
	// id 返回文档 _id(int64).
	id() int64
	// marshal 序列化用于写回.
	marshal() ([]byte, error)
	// isInit 数据是否已初始化(仅 player 需要, 未初始化数据不迁移).
	isInit() bool
	// curVersion 返回模型当前最新版本号(Cur), 用于判断 above_cur.
	curVersion() int32
}

// playerTarget 玩家模型适配.
type playerTarget struct {
	*player.Model
}

// newPlayerTarget 构造玩家模型适配.
// 必须用 player.New 构造, 使 Modules 携带 moduleRegistry, 才能正确反序列化嵌套模块.
func newPlayerTarget() *playerTarget {
	return &playerTarget{Model: player.New(0)}
}

func (t *playerTarget) decode(raw bson.Raw) error {
	return bson.Unmarshal(raw, t.Model)
}

func (t *playerTarget) fixVersion() bool  { return t.Model.FixVersion() }
func (t *playerTarget) version() int32    { return t.Version }
func (t *playerTarget) id() int64         { return t.ID }
func (t *playerTarget) isInit() bool      { return t.Model.IsInit() }
func (t *playerTarget) curVersion() int32 { return player.PlayerVersionCur }
func (t *playerTarget) marshal() ([]byte, error) {
	return bson.Marshal(t.Model)
}

// roomTarget 聊天室模型适配.
type roomTarget struct {
	*chat.Room
}

// newRoomTarget 构造聊天室模型适配.
// chat.Room 无 registry 依赖, 直接零值构造即可.
func newRoomTarget() *roomTarget {
	return &roomTarget{Room: &chat.Room{}}
}

func (t *roomTarget) decode(raw bson.Raw) error {
	return bson.Unmarshal(raw, t.Room)
}

func (t *roomTarget) fixVersion() bool  { return t.Room.FixVersion() }
func (t *roomTarget) version() int32    { return t.Version }
func (t *roomTarget) id() int64         { return t.ID }
func (t *roomTarget) isInit() bool      { return true } // 聊天室数据无需初始化判定
func (t *roomTarget) curVersion() int32 { return chat.RoomVersionCur }
func (t *roomTarget) marshal() ([]byte, error) {
	return bson.Marshal(t.Room)
}

// newTarget 按集合名构造对应模型适配.
func newTarget(coll string) (modelTarget, bool) {
	switch coll {
	case model.CollPlayer:
		return newPlayerTarget(), true
	case model.CollChatRoom:
		return newRoomTarget(), true
	default:
		return nil, false
	}
}
