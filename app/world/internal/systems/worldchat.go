package systems

import (
	"errors"
	"time"

	"github.com/godyy/gactor"
	"github.com/godyy/ggs/app/world/internal/app"
	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggs/internal/gdconf"
	"github.com/godyy/ggs/internal/infra/actor"
	"github.com/godyy/ggs/internal/infra/actor/actors"
	"github.com/godyy/ggs/internal/infra/actor/lifecycle"
	"github.com/godyy/ggs/internal/infra/actor/model"
	"github.com/godyy/ggs/internal/infra/actor/model/chat"
	pbcommon "github.com/godyy/ggs/internal/infra/actor/protocol/pb/common"
	pbs2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/s2s"
	"github.com/godyy/ggskit/infra/mongobd"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// worldChatDirtyInterval 世界聊天室脏数据落库间隔.
const worldChatDirtyInterval = 5 * time.Second

// worldChatModule 世界聊天系统模块(全局单例).
type worldChatModule struct{}

// WorldChat 世界聊天系统模块.
var WorldChat = &worldChatModule{}

func init() {
	lifecycle.RegisterHandler(actor.CategoryWorldChatMgr, WorldChat)
}

// OnActorStart 加载或创建世界聊天室.
func (m *worldChatModule) OnActorStart(mgr *actors.WorldChatMgr) error {
	room, err := m.loadRoom(consts.WorldChatRoomID)
	if err == nil {
		mgr.WorldRoom = room
		return nil
	}

	if !errors.Is(err, mongo.ErrNoDocuments) {
		return err
	}

	// 首次启动, 创建世界聊天室并标记待落库.
	room = chat.NewRoom(consts.WorldChatRoomID, int32(gdconf.ChatRoomTypeWorld), time.Now().Unix())
	mgr.WorldRoom = room
	m.setDirty(mgr)

	return nil
}

// OnActorStop 落库脏数据.
func (m *worldChatModule) OnActorStop(mgr *actors.WorldChatMgr) {
	if err := m.saveDirtyRoom(mgr); err != nil {
		mgr.Log().Errorf("[worldChatModule] save world chat room failed, err: %v", err)
	}
}

// loadRoom 从数据库加载房间.
func (m *worldChatModule) loadRoom(roomId int64) (*chat.Room, error) {
	room := &chat.Room{}

	op := mongobd.NewOp[mongobd.OpLoad](consts.WorldDBName, model.CollChatRoom).
		SetFilter(bson.M{"_id": roomId}).
		SetPrimary(true).
		SetTarget(room)
	if err := app.MongoBD().Exec(time.Now().UnixNano(), op); err != nil {
		return nil, err
	}

	room.FixVersion()
	return room, nil
}

// RegisterServer 注册参与世界聊天的逻辑服.
func (m *worldChatModule) RegisterServer(mgr *actors.WorldChatMgr, serverID int64) {
	mgr.AddParticipant(serverID)
}

// UnregisterServer 注销参与世界聊天的逻辑服.
func (m *worldChatModule) UnregisterServer(mgr *actors.WorldChatMgr, serverID int64) {
	mgr.RemoveParticipant(serverID)
}

// SendWorldMsg 发送世界聊天消息, 记录到世界聊天室并下发到各参与服.
func (m *worldChatModule) SendWorldMsg(mgr *actors.WorldChatMgr, senderID int64, content string) error {
	room := mgr.WorldRoom
	if room == nil {
		return actor.WithPbError(pbcommon.ErrCode_ECInternalError)
	}

	// 记录消息.
	nowTs := time.Now().Unix()
	record := chat.NewMessageRecord(room.NextMsgID(), senderID, content, nowTs)
	room.AddHistory(record, gdconf.Global().GetChatRoomHistoryMaxByType(gdconf.ChatRoomTypeWorld))
	room.LastActiveAt = nowTs
	m.setDirty(mgr)

	// 下发到各参与服的 ChatMgr, 由 game 侧本地广播到在线玩家.
	ntf := &pbs2s.WorldChatMsgNtf{
		RoomId: room.ID,
		Msg:    packPBMsg(record),
	}
	for _, serverID := range mgr.ParticipantServerIDs() {
		to := actor.ActorUID{Category: actor.CategoryChatMgr.ActorCategory(), ID: serverID}
		if err := mgr.Cast(to, ntf); err != nil {
			mgr.Log().Errorf("[worldChatModule] cast world chat msg to server %d failed, err: %v", serverID, err)
		}
	}

	return nil
}

// GetHistory 获取世界聊天历史.
func (m *worldChatModule) GetHistory(mgr *actors.WorldChatMgr, lastMsgID int64) *pbs2s.ChatHistoryResp {
	room := mgr.WorldRoom
	if room == nil {
		return &pbs2s.ChatHistoryResp{}
	}

	tail := len(room.Histories)
	if lastMsgID > 0 {
		tail = room.IndexHistory(lastMsgID)
	}
	head := max(0, tail-10)

	records := room.Histories[head:tail]
	msgs := make([]*pbcommon.ChatMsg, 0, len(records))
	for _, r := range records {
		msgs = append(msgs, packPBMsg(r))
	}
	return &pbs2s.ChatHistoryResp{
		RoomId: room.ID,
		Msgs:   msgs,
	}
}

// setDirty 标记脏数据并按需启动落库定时器.
func (m *worldChatModule) setDirty(mgr *actors.WorldChatMgr) {
	mgr.Dirty = true
	if mgr.DirtyTimerId == gactor.TimerIdNone {
		mgr.DirtyTimerId = mgr.StartTimer(worldChatDirtyInterval, false, m.onDirtyTimer, nil)
	}
}

// onDirtyTimer 脏数据定时器回调.
func (m *worldChatModule) onDirtyTimer(args gactor.ActorTimerArgs) {
	mgr := actor.ToActor[*actors.WorldChatMgr](args.Actor)
	mgr.DirtyTimerId = gactor.TimerIdNone
	if err := m.saveDirtyRoom(mgr); err != nil {
		mgr.Log().Errorf("[worldChatModule] save world chat room failed, err: %v", err)
		// 落库失败, 重新武装定时器.
		mgr.DirtyTimerId = mgr.StartTimer(worldChatDirtyInterval, false, m.onDirtyTimer, nil)
	}
}

// saveDirtyRoom 落库脏数据房间.
func (m *worldChatModule) saveDirtyRoom(mgr *actors.WorldChatMgr) error {
	if !mgr.Dirty || mgr.WorldRoom == nil {
		return nil
	}

	room := mgr.WorldRoom
	op := mongobd.NewOp[mongobd.OpBulk](consts.WorldDBName, model.CollChatRoom)
	op.SetOrdered(true)
	op.SetModels([]mongo.WriteModel{
		mongo.NewReplaceOneModel().
			SetFilter(bson.M{"_id": room.ID}).
			SetReplacement(room).
			SetUpsert(true),
	})
	if err := app.MongoBD().Exec(time.Now().UnixNano(), op); err != nil {
		return err
	}

	mgr.Dirty = false
	return nil
}

// packPBMsg 打包聊天消息.
func packPBMsg(record *chat.MessageRecord) *pbcommon.ChatMsg {
	return &pbcommon.ChatMsg{
		Id:        record.ID,
		SenderId:  record.SenderID,
		Content:   record.Content,
		CreatedAt: record.CreatedAt,
	}
}
