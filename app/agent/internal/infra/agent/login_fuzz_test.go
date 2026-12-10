package agent

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
)

// FuzzDoParseLoginToken 对登录令牌解析核心逻辑进行模糊测试.
// 目标: 验证任意 token 字符串不会导致 doParseLoginToken panic
// (如 JWT 解析异常、claims 类型断言、subject 反序列化等).
func FuzzDoParseLoginToken(f *testing.F) {
	// 生成 Ed25519 密钥对, 与 authjwt.ParseToken 使用的签名算法一致.
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		f.Fatal(err)
	}

	// seed corpus: 覆盖典型非法 token 形态.
	f.Add("")                                          // 空
	f.Add("not-a-jwt")                                 // 非 JWT 格式
	f.Add("a.b.c")                                     // 三段式但内容非法
	f.Add("eyJhbGciOiJFZERTQSJ9.eyJzdWIiOiJ7fSJ9.sig") // 结构合法但签名无效

	f.Fuzz(func(t *testing.T, token string) {
		// 仅验证不 panic; 返回值不做断言.
		_, _ = doParseLoginToken(pub, "dev", token)
	})
}
