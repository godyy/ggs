package c2s

import (
	"testing"

	codecc2s "github.com/godyy/ggskit/base/codec/c2s"
)

// FuzzDecodeMessage 对 C2S 协议解码进行模糊测试.
// 目标: 验证任意字节输入不会导致 DecodeMessage panic (越界/空指针等).
// DecodeMessage 对非法输入应返回 error, 而非崩溃.
func FuzzDecodeMessage(f *testing.F) {
	// seed corpus: 覆盖典型输入形态.
	f.Add([]byte{})                             // 空包
	f.Add([]byte{1, 0, 0, 0, 0})                // 长度不足 HeadLen
	f.Add([]byte{1, 0, 0, 0, 0, 0, 0, 0, 1})    // pt=1, seq=0, pid=1, 无 payload
	f.Add([]byte{1, 0, 0, 0, 1, 0, 0, 0, 1, 0}) // 含 payload 但 pid 可能未注册

	f.Fuzz(func(t *testing.T, p []byte) {
		// 仅验证不 panic; 返回值 (msg, err) 不做断言.
		_, _ = codecc2s.DecodeMessage(Registry, p)
	})
}
