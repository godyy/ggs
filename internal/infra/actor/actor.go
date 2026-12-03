package actor

import (
	"context"
	"time"

	"github.com/godyy/gactor"
	"github.com/godyy/ggs/internal/base/logger"
	model1 "github.com/godyy/ggs/internal/infra/actor/model"
	"github.com/godyy/ggskit/base/trace"
	"github.com/godyy/ggskit/infra/actor"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
)

// ToActor 将Actor转换为指定行为类型.
func ToActor[AB ActorBehavior](a actor.Actor) AB {
	return actor.ToActor[AB](a)
}

// GetActorModule 获取Actor的模块.
// 若模块不存在, 则根据autoCreate参数创建.
func GetActorModule[M actor.Module](a actor.ActorWithModule, autoCreate bool) M {
	return actor.GetActorModule[M](a, autoCreate)
}

// model 模型接口.
// 用于限制ActorWithModel的模型类型.
type model interface {
	comparable
	model1.ModelDirty
}

// modelWithModule 模型接口.
// 用于限制ActorWithModule的模型类型.
type modelWithModule interface {
	comparable
	model1.ModelWithModule
}

// ActorWithModel 携带数据模型的Actor基础封装.
type ActorWithModel[Model model] struct {
	ActorSugared
	persistor
	Model Model
}

func NewActorWithModel[Model model](actor Actor) ActorWithModel[Model] {
	return ActorWithModel[Model]{ActorSugared: ActorSugared{Actor: actor}}
}

func (a *ActorWithModel[Model]) GetModel() actor.Model {
	return a.Model
}

func (a *ActorWithModel[Model]) GetDB() string {
	return db
}

func (a *ActorWithModel[Model]) SetAllDirty(impl ActorSaveWithTimer) {
	a.Model.SetAllDirty()
	DelaySave(impl, actorSaveDelay)
}

func (a *ActorWithModel[Model]) OnStart(impl ActorSaveWithTimer) error {
	// 加载model数据
	exists, err := LoadModel(impl)
	if err != nil {
		return err
	}

	// 若数据不存在. 准备存储新数据.
	if !exists {
		a.SetAllDirty(impl)
	}

	return nil
}

func (a *ActorWithModel[Model]) OnStop(impl ActorSaveWithTimer, ctx gactor.ActorStopContext) error {
	// 迁移完成后的源 Actor 不应写回已交接的业务状态。
	if ctx.Reason != gactor.ActorStopReasonMigrated {
		if ok, _ := a.Model.IsDirty(); ok {
			if err := SaveModel(impl); err != nil {
				return err
			}
		}
	}

	// 释放model.
	var zeroModel Model
	if zeroModel != a.Model {
		a.Model.Release()
	}

	return nil
}

// ActorWithModule 携带模块的Actor基础封装.
type ActorWithModule[Model modelWithModule] struct {
	ActorSugared
	persistor
	Model Model
}

func NewActorWithModule[Model modelWithModule](actor Actor) ActorWithModule[Model] {
	return ActorWithModule[Model]{ActorSugared: ActorSugared{Actor: actor}}
}

func (a *ActorWithModule[Model]) GetModel() actor.Model {
	return a.Model
}

func (a *ActorWithModule[Model]) GetDB() string {
	return db
}

func (a *ActorWithModule[Model]) GetModuleWithModule() actor.ModelWithModule {
	return a.Model
}

func (a *ActorWithModule[Model]) SetDirtyModules(impl ActorSaveWithTimer, mk ...actor.ModuleKey) {
	if len(mk) == 0 {
		return
	}
	for _, m := range mk {
		a.Model.SetDirtyModule(m)
	}
	DelaySave(impl, actorSaveDelay)
}

func (a *ActorWithModule[Model]) SetAllDirty(impl ActorSaveWithTimer) {
	a.Model.SetAllDirty()
	DelaySave(impl, actorSaveDelay)
}

func (a *ActorWithModule[Model]) OnStart(impl ActorSaveWithTimer) error {
	// 加载model数据
	exists, err := LoadModel(impl)
	if err != nil {
		return err
	}

	// 若数据不存在. 准备存储新数据.
	if !exists {
		a.SetAllDirty(impl)
	}

	return nil
}

func (a *ActorWithModule[Model]) OnStop(impl ActorSaveWithTimer, ctx gactor.ActorStopContext) error {
	// 迁移完成后的源 Actor 不应写回已交接的业务状态。
	if ctx.Reason != gactor.ActorStopReasonMigrated {
		if ok, _ := a.Model.IsDirty(); ok {
			if err := SaveModel(impl); err != nil {
				return err
			}
		}
	}

	// 释放model
	var zeroModel Model
	if zeroModel != a.Model {
		a.Model.Release()
	}

	return nil
}

// CActorWithModel 携带数据模型的CActor基础封装.
type CActorWithModel[Model model] struct {
	CActorSugared
	persistor
	Model Model
}

func NewCActorWithModel[Model model](actor CActor) CActorWithModel[Model] {
	return CActorWithModel[Model]{CActorSugared: CActorSugared{CActor: actor}}
}

func (a *CActorWithModel[Model]) GetModel() actor.Model {
	return a.Model
}

func (a *CActorWithModel[Model]) GetDB() string {
	return db
}

func (a *CActorWithModel[Model]) SetAllDirty(impl ActorSaveWithTimer) {
	a.Model.SetAllDirty()
	DelaySave(impl, actorSaveDelay)
}

func (a *CActorWithModel[Model]) OnStart(impl ActorSaveWithTimer) error {
	// 加载model数据
	exists, err := LoadModel(impl)
	if err != nil {
		return err
	}

	// 若数据不存在. 准备存储新数据.
	if !exists {
		a.SetAllDirty(impl)
	}

	return nil
}

func (a *CActorWithModel[Model]) OnStop(impl ActorSaveWithTimer, ctx gactor.ActorStopContext) error {
	// 迁移完成后的源 Actor 不应写回已交接的业务状态。
	if ctx.Reason != gactor.ActorStopReasonMigrated {
		if ok, _ := a.Model.IsDirty(); ok {
			if err := SaveModel(impl); err != nil {
				return err
			}
		}
	}

	// 释放model
	var zeroModel Model
	if zeroModel != a.Model {
		a.Model.Release()
	}

	return nil
}

// CActorWithModule 携带模块的CActor基础封装.
type CActorWithModule[Model modelWithModule] struct {
	CActorSugared
	persistor
	Model Model
}

func NewCActorWithModule[Model modelWithModule](actor CActor) CActorWithModule[Model] {
	return CActorWithModule[Model]{CActorSugared: CActorSugared{CActor: actor}}
}

func (a *CActorWithModule[Model]) GetModel() actor.Model {
	return a.Model
}

func (a *CActorWithModule[Model]) GetDB() string {
	return db
}

func (a *CActorWithModule[Model]) GetModelWithModule() actor.ModelWithModule {
	return a.Model
}

func (a *CActorWithModule[Model]) SetDirtyModules(impl ActorSaveWithTimer, mk ...actor.ModuleKey) {
	if len(mk) == 0 {
		return
	}
	for _, m := range mk {
		a.Model.SetDirtyModule(m)
	}
	DelaySave(impl, actorSaveDelay)
}

func (a *CActorWithModule[Model]) SetAllDirty(impl ActorSaveWithTimer) {
	a.Model.SetAllDirty()
	DelaySave(impl, actorSaveDelay)
}

func (a *CActorWithModule[Model]) OnStart(impl ActorSaveWithTimer) error {
	// 加载model数据
	exists, err := LoadModel(impl)
	if err != nil {
		return err
	}

	// 若数据不存在. 准备存储新数据.
	if !exists {
		a.SetAllDirty(impl)
	}

	return nil
}

func (a *CActorWithModule[Model]) OnStop(impl ActorSaveWithTimer, ctx gactor.ActorStopContext) error {
	// 迁移完成后的源 Actor 不应写回已交接的业务状态。
	if ctx.Reason != gactor.ActorStopReasonMigrated {
		if ok, _ := a.Model.IsDirty(); ok {
			if err := SaveModel(impl); err != nil {
				return err
			}
		}
	}

	// 释放model
	var zeroModel Model
	if zeroModel != a.Model {
		a.Model.Release()
	}

	return nil
}

// actorSugarUtil Actor 语法糖工具.
var actorSugarUtil *actor.ActorSugarUtil

// timerRootTraceID 为定时器回调注入新的 root traceId.
// 定时器回调属于独立的链路起点, 每次触发使用新的 traceId.
func timerRootTraceID(c actor.TraceIDCarrier, cb ActorTimerFunc) ActorTimerFunc {
	return func(args gactor.ActorTimerArgs) {
		c.SetCurrentTraceID(trace.New())
		cb(args)
	}
}

// actorLogger 提供带链路追踪ID日志实例的 Actor 行为接口.
type actorLogger interface {
	Log() logger.Logger
}

// ActorLog 获取 Actor 的带链路追踪ID日志实例.
// 优先复用行为上按 traceID 缓存的实例, 行为未提供时基于 ambient traceId 即时派生.
func ActorLog(a Actor) logger.Logger {
	if a != nil {
		if p, ok := a.Behavior().(actorLogger); ok {
			return p.Log()
		}
	}
	return actor.ActorLogWithTraceID(logger.Get(), a)
}

// ServerIDCarrier 由持有稳定区服归属的 Actor 实现(如 Player).
// worker 进程可承载多个区服的 Actor, serverId 非进程常量,
// 故在其日志级注入 serverId, 而非进程级全局字段.
type ServerIDCarrier interface {
	// ServerID 返回 Actor 稳定所属的游戏服务器 ID.
	ServerID() int64
}

// ActorSugared Actor语法糖基础封装.
type ActorSugared struct {
	Actor
	traceID TraceID       // 当前处理的链路追踪ID, 单goroutine串行访问, 无需加锁.
	log     logger.Logger // 日志实例: 名称=分类并嵌入 id/trace_id 字段, traceID 变更时置空, 由 Log() 按需重建.
}

func (a *ActorSugared) GetActor() Actor {
	return a.Actor
}

// Log 获取带当前链路追踪ID的日志实例, 缓存失效时按需重建.
// 名称取 Actor 分类字符串, 统一一次 WithFields 嵌入 id/serverId/trace_id 字段.
func (a *ActorSugared) Log() logger.Logger {
	if a.log == nil {
		uid := a.Actor.ActorUID()
		fields := make([]zap.Field, 0, 3)
		fields = append(fields, zap.Int64("id", uid.ID))
		// Actor 若声明了稳定区服归属, 注入 serverId.
		if c, ok := a.Actor.Behavior().(ServerIDCarrier); ok {
			fields = append(fields, zap.Int64("serverId", c.ServerID()))
		}
		if a.traceID.IsValid() {
			fields = append(fields, actor.LogFieldTraceID(a.traceID))
		}
		a.log = logger.Get().Named(Category(uid.Category).String()).WithFields(fields...)
	}
	return a.log
}

// CurrentTraceID 返回当前处理的链路追踪ID, 实现 actor.TraceIDCarrier.
func (a *ActorSugared) CurrentTraceID() TraceID {
	return a.traceID
}

// SetCurrentTraceID 设置当前处理的链路追踪ID, 实现 actor.TraceIDCarrier.
// traceID 变更时置空日志缓存, 由 Log() 按需重建.
func (a *ActorSugared) SetCurrentTraceID(id TraceID) {
	if a.traceID == id {
		return
	}
	a.traceID = id
	a.log = nil
}

// StartTimer 启动定时器, 并在回调触发时注入新的 root traceId.
func (a *ActorSugared) StartTimer(d time.Duration, periodic bool, cb ActorTimerFunc, cbctx any) TimerId {
	return a.Actor.StartTimer(d, periodic, timerRootTraceID(a, cb), cbctx)
}

func (a *ActorSugared) RPCWithDeadline(to ActorUID, args proto.Message, deadline time.Time) (proto.Message, error) {
	return actorSugarUtil.RPCWithDeadline(a.Actor, to, args, deadline)
}

func (a *ActorSugared) RPCWithTimeout(to ActorUID, args proto.Message, timeout time.Duration) (proto.Message, error) {
	return actorSugarUtil.RPCWithTimeout(a.Actor, to, args, timeout)
}

func (a *ActorSugared) RPC(to ActorUID, args proto.Message) (proto.Message, error) {
	return actorSugarUtil.RPC(a.Actor, to, args)
}

func (a *ActorSugared) RPCWithContext(ctx context.Context, to ActorUID, args proto.Message) (proto.Message, error) {
	return actorSugarUtil.RPCWithContext(ctx, a.Actor, to, args)
}

func (a *ActorSugared) AsyncRPCWithDeadline(to ActorUID, args proto.Message, cb ActorAsyncRPCFunc, cbctx any, deadline time.Time) error {
	return actorSugarUtil.AsyncRPCWithDeadline(a.Actor, to, args, cb, cbctx, deadline)
}

func (a *ActorSugared) AsyncRPCWithTimeout(to ActorUID, args proto.Message, cb ActorAsyncRPCFunc, cbctx any, timeout time.Duration) error {
	return actorSugarUtil.AsyncRPCWithTimeout(a.Actor, to, args, cb, cbctx, timeout)
}

func (a *ActorSugared) AsyncRPC(to ActorUID, args proto.Message, cb ActorAsyncRPCFunc, cbctx any) error {
	return actorSugarUtil.AsyncRPC(a.Actor, to, args, cb, cbctx)
}

func (a *ActorSugared) AsyncRPCWithContext(ctx context.Context, to ActorUID, args proto.Message, cb ActorAsyncRPCFunc, cbctx any) error {
	return actorSugarUtil.AsyncRPCWithContext(ctx, a.Actor, to, args, cb, cbctx)
}

// AsyncCall 发起基于 Actor 的异步调用, 回调恢复时还原链路追踪ID.
func (a *ActorSugared) AsyncCall(f ActorFunc, cbctx any, timeout time.Duration) (ActorAsyncCaller, error) {
	return actorSugarUtil.AsyncCall(a.Actor, f, cbctx, timeout)
}

func (a *ActorSugared) Cast(to ActorUID, msg proto.Message) error {
	return actorSugarUtil.Cast(a.Actor, to, msg)
}

// CActorSugared CActor语法糖基础封装.
type CActorSugared struct {
	CActor
	traceID TraceID       // 当前处理的链路追踪ID, 单goroutine串行访问, 无需加锁.
	log     logger.Logger // 日志实例: 名称=分类并嵌入 id/trace_id 字段, traceID 变更时置空, 由 Log() 按需重建.
}

func (a *CActorSugared) GetActor() Actor {
	return a.CActor
}

// Log 获取带当前链路追踪ID的日志实例, 缓存失效时按需重建.
// 名称取 Actor 分类字符串, 统一一次 WithFields 嵌入 id/serverId/trace_id 字段.
func (a *CActorSugared) Log() logger.Logger {
	if a.log == nil {
		uid := a.CActor.ActorUID()
		fields := make([]zap.Field, 0, 3)
		fields = append(fields, zap.Int64("id", uid.ID))
		// Actor 若声明了稳定区服归属, 注入 serverId.
		if c, ok := a.CActor.Behavior().(ServerIDCarrier); ok {
			fields = append(fields, zap.Int64("serverId", c.ServerID()))
		}
		if a.traceID.IsValid() {
			fields = append(fields, actor.LogFieldTraceID(a.traceID))
		}
		a.log = logger.Get().Named(Category(uid.Category).String()).WithFields(fields...)
	}
	return a.log
}

func (a *CActorSugared) GetCActor() CActor {
	return a.CActor
}

// CurrentTraceID 返回当前处理的链路追踪ID, 实现 actor.TraceIDCarrier.
func (a *CActorSugared) CurrentTraceID() TraceID {
	return a.traceID
}

// SetCurrentTraceID 设置当前处理的链路追踪ID, 实现 actor.TraceIDCarrier.
// traceID 变更时置空日志缓存, 由 Log() 按需重建.
func (a *CActorSugared) SetCurrentTraceID(id TraceID) {
	if a.traceID == id {
		return
	}
	a.traceID = id
	a.log = nil
}

// StartTimer 启动定时器, 并在回调触发时注入新的 root traceId.
func (a *CActorSugared) StartTimer(d time.Duration, periodic bool, cb ActorTimerFunc, cbctx any) TimerId {
	return a.CActor.StartTimer(d, periodic, timerRootTraceID(a, cb), cbctx)
}

func (a *CActorSugared) PushRawMessage(msg proto.Message) error {
	return actorSugarUtil.PushRawMessage(a.CActor, msg)
}

func (a *CActorSugared) RPCWithDeadline(to ActorUID, args proto.Message, deadline time.Time) (proto.Message, error) {
	return actorSugarUtil.RPCWithDeadline(a.CActor, to, args, deadline)
}

func (a *CActorSugared) RPCWithTimeout(to ActorUID, args proto.Message, timeout time.Duration) (proto.Message, error) {
	return actorSugarUtil.RPCWithTimeout(a.CActor, to, args, timeout)
}

func (a *CActorSugared) RPC(to ActorUID, args proto.Message) (proto.Message, error) {
	return actorSugarUtil.RPC(a.CActor, to, args)
}

func (a *CActorSugared) RPCWithContext(ctx context.Context, to ActorUID, args proto.Message) (proto.Message, error) {
	return actorSugarUtil.RPCWithContext(ctx, a.CActor, to, args)
}

func (a *CActorSugared) AsyncRPCWithDeadline(to ActorUID, args proto.Message, cb ActorAsyncRPCFunc, cbctx any, deadline time.Time) error {
	return actorSugarUtil.AsyncRPCWithDeadline(a.CActor, to, args, cb, cbctx, deadline)
}

func (a *CActorSugared) AsyncRPCWithTimeout(to ActorUID, args proto.Message, cb ActorAsyncRPCFunc, cbctx any, timeout time.Duration) error {
	return actorSugarUtil.AsyncRPCWithTimeout(a.CActor, to, args, cb, cbctx, timeout)
}

func (a *CActorSugared) AsyncRPC(to ActorUID, args proto.Message, cb ActorAsyncRPCFunc, cbctx any) error {
	return actorSugarUtil.AsyncRPC(a.CActor, to, args, cb, cbctx)
}

func (a *CActorSugared) AsyncRPCWithContext(ctx context.Context, to ActorUID, args proto.Message, cb ActorAsyncRPCFunc, cbctx any) error {
	return actorSugarUtil.AsyncRPCWithContext(ctx, a.CActor, to, args, cb, cbctx)
}

// AsyncCall 发起基于 Actor 的异步调用, 回调恢复时还原链路追踪ID.
func (a *CActorSugared) AsyncCall(f ActorFunc, cbctx any, timeout time.Duration) (ActorAsyncCaller, error) {
	return actorSugarUtil.AsyncCall(a.CActor, f, cbctx, timeout)
}

func (a *CActorSugared) Cast(to ActorUID, msg proto.Message) error {
	return actorSugarUtil.Cast(a.CActor, to, msg)
}
