package actor

import (
	"github.com/godyy/gactor"
)

// Category 分类.
type Category gactor.ActorCategory

const (
	CategoryServer       Category = 1 // 服务器Actor类别
	CategoryPlayer       Category = 2 // 玩家Actor类别
	CategoryChatMgr      Category = 3 // 聊天管理Actor类别
	CategoryWorldChatMgr Category = 4 // 世界聊天管理Actor类别(全局单例, 运行在 world 节点)
)

func (c Category) ActorCategory() gactor.ActorCategory {
	return gactor.ActorCategory(c)
}

func (c Category) String() string {
	return categoryStrings[c]
}

// categoryStrings 分类字符映射.
var categoryStrings = map[Category]string{
	CategoryServer:       "server",
	CategoryPlayer:       "player",
	CategoryChatMgr:      "chat_mgr",
	CategoryWorldChatMgr: "world_chat_mgr",
}

func PlayerUID(id int64) ActorUID {
	return ActorUID{
		Category: CategoryPlayer.ActorCategory(),
		ID:       id,
	}
}
