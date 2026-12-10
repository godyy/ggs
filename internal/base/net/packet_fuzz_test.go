package net

import (
	"net"
	"testing"
	"time"

	"github.com/godyy/ggskit/base/crypto"
)

// mockDecryptor 模拟解密器, 直接返回输入数据 (不做实际解密).
// 用于 fuzz 测试 ReadAndDecryptPacket 的读取与长度校验逻辑.
type mockDecryptor struct{}

func (m *mockDecryptor) Decrypt(data []byte) ([]byte, error) {
	return data, nil
}

// FuzzReadAndDecryptPacket 对数据包读取+解密流程进行模糊测试.
// 目标: 验证任意字节输入不会导致 ReadAndDecryptPacket panic
// (如长度字段越界、超大长度分配、解密器异常等).
func FuzzReadAndDecryptPacket(f *testing.F) {
	// seed corpus: 覆盖典型长度字段形态.
	f.Add([]byte{})                          // 空
	f.Add([]byte{0, 0, 0, 0})                // len=0
	f.Add([]byte{0, 0, 0, 5, 1, 2, 3, 4, 5}) // len=5, payload 完整
	f.Add([]byte{0, 0, 0, 5, 1, 2})          // len=5, payload 不足
	f.Add([]byte{0x7f, 0xff, 0xff, 0xff})    // len 接近 int32 上限

	prw := NewPacketReadWriterWithCryptor(0, 128*1024, 100*time.Millisecond)
	dec := &mockDecryptor{}

	f.Fuzz(func(t *testing.T, data []byte) {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()

		// 在独立 goroutine 写入, 避免 net.Pipe 同步写阻塞.
		go func() {
			_, _ = c1.Write(data)
			_ = c1.Close()
		}()

		// 仅验证不 panic; 返回值不做断言.
		_, _ = prw.ReadAndDecryptPacket(c2, dec)
	})
}

// 确保 mockDecryptor 实现 crypto.Decryptor 接口.
var _ crypto.Decryptor = (*mockDecryptor)(nil)
