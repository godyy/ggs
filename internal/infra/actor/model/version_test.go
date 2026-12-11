package model

import "testing"

// testModel 测试用模型, 嵌入 Versioned 并携带一个可变字段用于断言 fix 是否执行.
type testModel struct {
	Versioned `bson:",inline"`
	Value     int
}

func TestApplyFixes_NoopWhenAtCur(t *testing.T) {
	m := &testModel{Versioned: Versioned{Version: 5}}
	plan := FixPlan[*testModel]{
		Cur:   5,
		Fixes: map[int32]func(*testModel) bool{},
	}
	if fixed := ApplyFixes(&m.Versioned, m, plan); fixed {
		t.Fatalf("expected fixed=false when version==cur, got true")
	}
	if m.Version != 5 {
		t.Fatalf("expected version unchanged=5, got %d", m.Version)
	}
}

func TestApplyFixes_SkipsWhenAboveCur(t *testing.T) {
	// 代码回滚场景: 数据版本高于当前代码版本, 不做任何修改.
	m := &testModel{Versioned: Versioned{Version: 10}}
	plan := FixPlan[*testModel]{
		Cur:   5,
		Fixes: map[int32]func(*testModel) bool{},
	}
	if fixed := ApplyFixes(&m.Versioned, m, plan); fixed {
		t.Fatalf("expected fixed=false when version>cur, got true")
	}
	if m.Version != 10 {
		t.Fatalf("expected version unchanged=10, got %d", m.Version)
	}
	if m.Value != 0 {
		t.Fatalf("expected value untouched, got %d", m.Value)
	}
}

func TestApplyFixes_AppliesInOrder(t *testing.T) {
	var order []int32
	m := &testModel{Versioned: Versioned{Version: 1}}
	plan := FixPlan[*testModel]{
		Cur: 4,
		Fixes: map[int32]func(*testModel) bool{
			2: func(t *testModel) bool { order = append(order, 2); t.Value += 2; return true },
			3: func(t *testModel) bool { order = append(order, 3); t.Value += 3; return true },
			4: func(t *testModel) bool { order = append(order, 4); t.Value += 4; return true },
		},
	}
	fixed := ApplyFixes(&m.Versioned, m, plan)
	if !fixed {
		t.Fatalf("expected fixed=true, got false")
	}
	if m.Version != 4 {
		t.Fatalf("expected version=4, got %d", m.Version)
	}
	if m.Value != 9 {
		t.Fatalf("expected value=9, got %d", m.Value)
	}
	for i, v := range []int32{2, 3, 4} {
		if order[i] != v {
			t.Fatalf("expected fix order [2,3,4], got %v", order)
		}
	}
}

func TestApplyFixes_SkipsMissingFix(t *testing.T) {
	// 某版本号无对应 fix, 应跳过且版本号照常递增.
	m := &testModel{Versioned: Versioned{Version: 1}}
	plan := FixPlan[*testModel]{
		Cur: 3,
		Fixes: map[int32]func(*testModel) bool{
			3: func(t *testModel) bool { t.Value = 42; return true },
		},
	}
	fixed := ApplyFixes(&m.Versioned, m, plan)
	if !fixed {
		t.Fatalf("expected fixed=true, got false")
	}
	if m.Version != 3 {
		t.Fatalf("expected version=3, got %d", m.Version)
	}
	if m.Value != 42 {
		t.Fatalf("expected value=42, got %d", m.Value)
	}
}

func TestApplyFixes_NilFixIsSkipped(t *testing.T) {
	m := &testModel{Versioned: Versioned{Version: 1}}
	plan := FixPlan[*testModel]{
		Cur: 2,
		Fixes: map[int32]func(*testModel) bool{
			2: nil,
		},
	}
	if fixed := ApplyFixes(&m.Versioned, m, plan); fixed {
		t.Fatalf("expected fixed=false for nil fix, got true")
	}
	if m.Version != 2 {
		t.Fatalf("expected version=2, got %d", m.Version)
	}
}

func TestApplyFixes_FixReturnsFalseNotCounted(t *testing.T) {
	m := &testModel{Versioned: Versioned{Version: 1}}
	plan := FixPlan[*testModel]{
		Cur: 2,
		Fixes: map[int32]func(*testModel) bool{
			2: func(t *testModel) bool { return false },
		},
	}
	if fixed := ApplyFixes(&m.Versioned, m, plan); fixed {
		t.Fatalf("expected fixed=false when fix returns false, got true")
	}
	if m.Version != 2 {
		t.Fatalf("expected version=2, got %d", m.Version)
	}
}
