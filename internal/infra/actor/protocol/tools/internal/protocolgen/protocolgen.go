// Package protocolgen 提供协议生成 / 校验工具共用的注册约定.
//
// gen_register 与 gen_pidlock 都依赖「哪些消息会被注册为协议」这一约定,
// 集中在此以保证二者始终一致(不一致会导致锁文件与真实注册集合不符).
package protocolgen

import "strings"

// RegistrableSuffixes 可注册为协议的消息名后缀.
var RegistrableSuffixes = []string{"Req", "Resp", "Push", "Ntf"}

// CommonMessages 位于 common 包、需注册进 c2s / s2s 的消息名.
var CommonMessages = []string{"Error", "Success"}

// IsRegistrableMessageName 判断消息名是否属于可注册协议消息(按后缀匹配).
func IsRegistrableMessageName(name string) bool {
	for _, suffix := range RegistrableSuffixes {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// IsCommonMessage 判断消息名是否属于需注册的 common 消息.
func IsCommonMessage(name string) bool {
	for _, n := range CommonMessages {
		if n == name {
			return true
		}
	}
	return false
}
