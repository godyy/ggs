// Package validate 提供服务端权威校验常用的纯函数.
// 用于在 handler 入口对客户端输入做最小必要校验, 不读业务状态.
package validate

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// RuneLen 返回字符串的字符(rune)数.
// 注意: len(s) 是字节数, 中文等多字节字符会被高估, 长度校验应使用本函数.
func RuneLen(s string) int {
	return utf8.RuneCountInString(s)
}

// RuneLenIn 判断字符串的字符数是否落在 [min, max] 闭区间内.
func RuneLenIn(s string, min, max int) bool {
	n := RuneLen(s)
	return n >= min && n <= max
}

// NotBlank 判断字符串去除首尾空白后是否非空.
func NotBlank(s string) bool {
	return strings.TrimSpace(s) != ""
}

// Visible 判断字符串是否全部由可见字符组成.
// 拒绝控制字符与格式字符(如零宽字符), 防止用不可见字符伪造文本.
func Visible(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

// InRange 判断 n 是否落在 [min, max] 闭区间内.
func InRange(n, min, max int64) bool {
	return n >= min && n <= max
}
