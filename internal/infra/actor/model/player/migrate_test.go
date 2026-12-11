package player

import "testing"

// TestFixVersion_AtCurReturnsFalse 已在最新版本时, FixVersion 不变更且返回 false.
func TestFixVersion_AtCurReturnsFalse(t *testing.T) {
	p := New(123)
	p.Version = PlayerVersionCur

	if fixed := p.FixVersion(); fixed {
		t.Fatalf("expected fixed=false at cur version, got true")
	}
	if p.Version != PlayerVersionCur {
		t.Fatalf("expected version=%d, got %d", PlayerVersionCur, p.Version)
	}
}

// TestFixVersion_AboveCurUnchanged 数据版本高于当前代码版本(回滚场景)时, 不修改不覆盖.
func TestFixVersion_AboveCurUnchanged(t *testing.T) {
	p := New(123)
	p.Version = PlayerVersionCur + 10

	if fixed := p.FixVersion(); fixed {
		t.Fatalf("expected fixed=false when version>cur, got true")
	}
	if p.Version != PlayerVersionCur+10 {
		t.Fatalf("expected version unchanged=%d, got %d", PlayerVersionCur+10, p.Version)
	}
}

// TestFixVersion_BumpsToCurWithoutFix 无具体 fix 函数时, 版本号仍递增到 Cur,
// 但 fixed 返回 false(与 chat.Room 既有语义一致).
func TestFixVersion_BumpsToCurWithoutFix(t *testing.T) {
	p := New(123)
	p.Version = 0 // 模拟未初始化的旧数据

	fixed := p.FixVersion()
	if fixed {
		t.Fatalf("expected fixed=false with no fix funcs, got true")
	}
	if p.Version != PlayerVersionCur {
		t.Fatalf("expected version bumped to %d, got %d", PlayerVersionCur, p.Version)
	}
}

// TestIsInit_VersionPromoted 验证 Versioned 嵌入后 Version 字段可通过提升访问,
// 且 IsInit 行为不变.
func TestIsInit_VersionPromoted(t *testing.T) {
	p := New(123)
	if p.IsInit() {
		t.Fatalf("expected IsInit=false for zero version, got true")
	}
	p.Version = PlayerVersionInit
	if !p.IsInit() {
		t.Fatalf("expected IsInit=true after setting version, got false")
	}
}
