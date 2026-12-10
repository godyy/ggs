package validate

import "testing"

func TestRuneLen(t *testing.T) {
	cases := []struct {
		s    string
		want int
	}{
		{"", 0},
		{"abc", 3},
		{"中文名", 3}, // 每个汉字 3 字节, 但字符数为 3
	}
	for _, c := range cases {
		if got := RuneLen(c.s); got != c.want {
			t.Errorf("RuneLen(%q) = %d, want %d", c.s, got, c.want)
		}
	}
}

func TestRuneLenIn(t *testing.T) {
	if !RuneLenIn("abc", 1, 3) {
		t.Error("RuneLenIn(abc,1,3) should be true")
	}
	if RuneLenIn("abcd", 1, 3) {
		t.Error("RuneLenIn(abcd,1,3) should be false")
	}
	// 3 个汉字字符数=3 在范围内, 若按字节(9)则越界.
	if !RuneLenIn("中文名", 1, 3) {
		t.Error("RuneLenIn(中文名,1,3) should be true")
	}
}

func TestNotBlank(t *testing.T) {
	if NotBlank("") || NotBlank("   ") || NotBlank("\t\n") {
		t.Error("blank strings should be rejected")
	}
	if !NotBlank(" a ") {
		t.Error("non-blank string should pass")
	}
}

func TestVisible(t *testing.T) {
	if !Visible("正常名称abc") {
		t.Error("visible string should pass")
	}
	if Visible("bad\x00name") {
		t.Error("control char should be rejected")
	}
	if Visible("zero\u200bwidth") { // 零宽空格(U+200B, Cf)
		t.Error("zero-width char should be rejected")
	}
}

func TestInRange(t *testing.T) {
	if !InRange(1, 1, 10) || !InRange(10, 1, 10) {
		t.Error("boundary values should be inclusive")
	}
	if InRange(0, 1, 10) || InRange(11, 1, 10) {
		t.Error("out-of-range values should be rejected")
	}
}
