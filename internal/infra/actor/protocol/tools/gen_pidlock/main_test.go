package main

import (
	"testing"

	pbc2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/c2s"
	pbcommon "github.com/godyy/ggs/internal/infra/actor/protocol/pb/common"
	"github.com/godyy/ggs/internal/infra/actor/protocol/registry/c2s"
	"github.com/godyy/ggskit/base/protocol"
	"google.golang.org/protobuf/proto"
)

// TestHashPIDMatchesRegistry 校验 gen_pidlock 的 PID 算法与运行时注册表(ggskit)完全一致.
// 二者若不一致, 锁文件将无法反映真实线上的协议 ID.
func TestHashPIDMatchesRegistry(t *testing.T) {
	cases := []proto.Message{
		(*pbc2s.LoginReq)(nil),
		(*pbc2s.SendChatMsgReq)(nil),
		(*pbc2s.ChatHistoryReq)(nil),
		(*pbcommon.Error)(nil),
		(*pbcommon.Success)(nil),
	}

	for _, msg := range cases {
		pid, ok := c2s.Registry.GetPid(msg)
		if !ok {
			t.Fatalf("message %T not registered in c2s registry", msg)
		}
		name := string(proto.MessageName(msg))
		if got := protocol.HashPID(name); got != pid {
			t.Errorf("protocol.HashPID(%q)=%d, registry pid=%d", name, got, pid)
		}
	}
}
