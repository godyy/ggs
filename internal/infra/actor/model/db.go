package model

import "fmt"

const (
	CollPlayer    = "players"    // 玩家数据集合
	CollSingleton = "singletons" // 全局单里数据集合
	CollChatRoom  = "chatrooms"  // 聊天室数据集合
)

// GameDBName 由逻辑服ID组装游戏数据所在库名.
// 玩家数据按逻辑服维度存储, 库名 = game_<逻辑服ID>(见 AGENTS.md §3.7).
func GameDBName(serverID int64) string {
	return fmt.Sprintf("game_%d", serverID)
}
