package lifecycle

import "errors"

// Callback 生命周期回调函数.
type Callback func() error

// Hook 生命周期钩子标识, 其语义由使用方定义.
type Hook string

const (
	BeforeStart Hook = "before-start" // 启动前钩子.
	BeforeStop  Hook = "before-stop"  // 停机前钩子.
)

// ErrorMode 回调执行的错误处理模式.
type ErrorMode int

const (
	FailFast    ErrorMode = iota // 遇到首个错误立即中断.
	ContinueAll                  // 全部执行并聚合错误.
)

// hooks 按钩子分组存放的回调函数.
var hooks = make(map[Hook][]Callback)

// Register 为指定钩子注册回调函数.
func Register(hook Hook, cb Callback) {
	hooks[hook] = append(hooks[hook], cb)
}

// Run 顺序执行指定钩子的全部回调.
// mode 为 FailFast 时遇到首个错误立即返回, 为 ContinueAll 时全部执行并聚合错误.
func Run(hook Hook, mode ErrorMode) error {
	cbs := hooks[hook]
	if mode == ContinueAll {
		// 全部执行, 聚合错误返回.
		var errs []error
		for _, cb := range cbs {
			if err := cb(); err != nil {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	}
	// 遇到首个错误立即中断.
	for _, cb := range cbs {
		if err := cb(); err != nil {
			return err
		}
	}
	return nil
}
