package actors

import (
	"github.com/godyy/gactor"
	"github.com/godyy/ggs/internal/infra/actor"
	"github.com/godyy/ggs/internal/infra/actor/lifecycle"
	"github.com/godyy/ggs/internal/infra/actor/model/chat"
)

// WorldChatMgr 世界聊天管理Actor.
// 全局单例, 运行在 world 节点, 维护世界聊天室与参与世界聊天的逻辑服清单.
type WorldChatMgr struct {
	actor.ActorSugared

	Participants map[int64]struct{} // 参与世界聊天的逻辑服集合, 由各 game 侧 ChatMgr 注册/注销维护.
	WorldRoom    *chat.Room         // 世界聊天室(单例).
	Dirty        bool               // 世界聊天室是否存在未落库的变更.
	DirtyTimerId actor.TimerId      // 脏数据定时器ID.
}

// NewWorldChatMgr 构造世界聊天管理Actor.
func NewWorldChatMgr(a actor.Actor) *WorldChatMgr {
	return &WorldChatMgr{
		ActorSugared: actor.ActorSugared{Actor: a},
		Participants: make(map[int64]struct{}),
	}
}

// OnStart 启动行为.
func (m *WorldChatMgr) OnStart() error {
	return lifecycle.OnStart(m)
}

// OnStop 停机行为.
func (m *WorldChatMgr) OnStop(ctx gactor.ActorStopContext) error {
	lifecycle.OnStop(m)
	return nil
}

// AddParticipant 添加参与世界聊天的逻辑服.
func (m *WorldChatMgr) AddParticipant(serverID int64) {
	m.Participants[serverID] = struct{}{}
}

// RemoveParticipant 移除参与世界聊天的逻辑服.
func (m *WorldChatMgr) RemoveParticipant(serverID int64) {
	delete(m.Participants, serverID)
}

// ParticipantServerIDs 返回参与世界聊天的逻辑服ID列表.
func (m *WorldChatMgr) ParticipantServerIDs() []int64 {
	ids := make([]int64, 0, len(m.Participants))
	for id := range m.Participants {
		ids = append(ids, id)
	}
	return ids
}

func init() {
	params := getMailboxParams(actor.CategoryWorldChatMgr)
	registerDefine(gactor.NewActorDefine(gactor.ActorDefineConfig{
		Name:                   actor.CategoryWorldChatMgr.String(),
		Category:               actor.CategoryWorldChatMgr.ActorCategory(),
		Priority:               0,
		PriMessageBoxSize:      params.PriMessageBoxSize,
		MessageBoxSize:         params.MessageBoxSize,
		MailboxWaterLevel:      params.MailboxWaterLevel,
		MailboxResetWaterLevel: params.MailboxResetWaterLevel,
		BehaviorCreator: func(a gactor.Actor) gactor.ActorBehavior {
			return NewWorldChatMgr(a)
		},
	},
	))
}
