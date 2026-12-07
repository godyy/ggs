package consts

const (
	VersionInit = 1 // 初始化版本号
)

// ProtocolVersion 客户端与服务端(agent/game)的协议版本.
// 当消息结构或语义发生不兼容变更时递增, 由 C2S 登录握手校验.
const ProtocolVersion = 1
