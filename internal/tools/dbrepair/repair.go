package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/godyy/ggs/internal/gdconf"
	"github.com/godyy/ggs/internal/infra/actor/model"
	"github.com/godyy/ggs/internal/utils"
	pkgerrors "github.com/pkg/errors"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// 模式常量.
const (
	modeScan   = "scan"   // 只读扫描, 报告需要迁移的文档
	modeFix    = "fix"    // 写回修复, 需 -apply 才真正写库
	modeVerify = "verify" // 校验所有文档 version == Cur
)

// errVersionConflict 条件更新匹配数为 0, 表示文档已被其他方修改.
var errVersionConflict = errors.New("version conflict: document modified by others")

// cliOpts 修复工具参数.
type cliOpts struct {
	mongoURI      string
	db            string
	coll          string
	mode          string
	apply         bool
	backupOut     string
	playerID      int64
	limit         int
	gdconfVersion string
	gdconfURI     string
}

// run 执行修复流程.
func run(ctx context.Context, opts *cliOpts) error {
	// 1. 校验参数
	if err := validateOpts(opts); err != nil {
		return err
	}

	// 2. 连接 mongo
	cli, err := mongo.Connect(options.Client().ApplyURI(opts.mongoURI))
	if err != nil {
		return pkgerrors.WithMessagef(err, "connect mongo %s", opts.mongoURI)
	}
	defer func() { _ = cli.Disconnect(ctx) }()

	// 3. 加载 gdconf(迁移函数可能依赖配置, 加载失败不降级)
	if err := loadGDConf(ctx, opts); err != nil {
		return err
	}

	// 4. 执行对应模式
	report := newReport(opts.mode, opts.db, opts.coll, opts.mode == modeFix && !opts.apply)
	coll := cli.Database(opts.db).Collection(opts.coll)

	switch opts.mode {
	case modeScan:
		err = runScan(ctx, coll, opts, report)
	case modeFix:
		err = runFix(ctx, coll, opts, report)
	case modeVerify:
		err = runVerify(ctx, coll, opts, report)
	}
	if err != nil {
		report.addError(err.Error())
	}

	// 5. 输出报告
	return report.output()
}

// validateOpts 校验参数合法性.
func validateOpts(opts *cliOpts) error {
	if opts.mongoURI == "" {
		return errors.New("-mongo-uri is required")
	}
	if opts.db == "" {
		return errors.New("-db is required")
	}
	if opts.coll == "" {
		return errors.New("-coll is required")
	}
	if _, ok := newTarget(opts.coll); !ok {
		return fmt.Errorf("unsupported collection %q, supported: %s, %s", opts.coll, model.CollPlayer, model.CollChatRoom)
	}
	switch opts.mode {
	case modeScan, modeFix, modeVerify:
	default:
		return fmt.Errorf("unsupported mode %q, supported: scan, fix, verify", opts.mode)
	}
	if opts.mode == modeFix && !opts.apply {
		fmt.Fprintln(os.Stderr, "[warn] fix mode without -apply, running as dry-run (no writes)")
	}
	if opts.playerID != 0 && opts.coll != model.CollPlayer {
		return errors.New("-player-id only valid for players collection")
	}
	return nil
}

// loadGDConf 加载 gdconf 配置表(迁移函数可能依赖).
func loadGDConf(ctx context.Context, opts *cliOpts) error {
	gdconfURI := opts.gdconfURI
	if gdconfURI == "" {
		gdconfURI = opts.mongoURI
	}
	gdconfDB := utils.GdConfDBName(opts.gdconfVersion)

	cli, err := mongo.Connect(options.Client().ApplyURI(gdconfURI))
	if err != nil {
		return pkgerrors.WithMessagef(err, "connect gdconf mongo %s", gdconfURI)
	}
	defer func() { _ = cli.Disconnect(ctx) }()

	db := cli.Database(gdconfDB)
	if err := gdconf.Load((*gdconf.MongoDB)(db)); err != nil {
		return pkgerrors.WithMessagef(err, "load gdconf version %s", opts.gdconfVersion)
	}
	return nil
}

// classify 对文档进行分类, 返回状态字符串.
// 前置: t 已 decode, 尚未调用 fixVersion.
// 后置: t 已调用 fixVersion(若需要迁移).
func classify(t modelTarget) (status string, oldVer, newVer int32, fixed bool) {
	oldVer = t.version()
	cur := t.curVersion()

	// 未初始化数据(player Version==0)不迁移
	if !t.isInit() {
		return "not_init", oldVer, oldVer, false
	}
	// 版本高于 Cur(代码回滚场景), 不处理
	if oldVer > cur {
		return "above_cur", oldVer, oldVer, false
	}
	// 已是最新版本
	if oldVer == cur {
		return "unchanged", oldVer, oldVer, false
	}
	// 需要迁移
	fixed = t.fixVersion()
	newVer = t.version()
	return "fixed", oldVer, newVer, fixed
}

// runScan 扫描模式: 只读, 报告需要迁移的文档.
func runScan(ctx context.Context, coll *mongo.Collection, opts *cliOpts, report *Report) error {
	return iterate(ctx, coll, opts, report, func(raw bson.Raw, t modelTarget) {
		status, oldVer, newVer, fixed := classify(t)
		switch status {
		case "not_init":
			report.NotInit++
		case "above_cur":
			report.AboveCur++
		case "fixed":
			report.Fixed++
		case "unchanged":
			report.Unchanged++
		}
		report.addItem(Item{ID: t.id(), OldVersion: oldVer, NewVersion: newVer, Fixed: fixed, Status: status})
	})
}

// runFix 修复模式: 写回需要迁移的文档.
func runFix(ctx context.Context, coll *mongo.Collection, opts *cliOpts, report *Report) error {
	// 备份文件(仅在 -apply 且指定 -backup-out 时创建)
	var backupFile *os.File
	if opts.apply && opts.backupOut != "" {
		f, err := os.Create(opts.backupOut)
		if err != nil {
			return pkgerrors.WithMessagef(err, "create backup file %s", opts.backupOut)
		}
		defer func() { _ = f.Close() }()
		backupFile = f
	}

	return iterate(ctx, coll, opts, report, func(raw bson.Raw, t modelTarget) {
		status, oldVer, newVer, fixed := classify(t)
		switch status {
		case "not_init":
			report.NotInit++
			report.addItem(Item{ID: t.id(), OldVersion: oldVer, NewVersion: newVer, Status: status})
		case "above_cur":
			report.AboveCur++
			report.addItem(Item{ID: t.id(), OldVersion: oldVer, NewVersion: newVer, Status: status})
		case "unchanged":
			report.Unchanged++
			report.addItem(Item{ID: t.id(), OldVersion: oldVer, NewVersion: newVer, Status: status})
		case "fixed":
			report.Fixed++
			if opts.apply {
				// 备份原始文档
				if backupFile != nil {
					writeBackup(backupFile, raw)
				}
				// 条件更新写回
				if err := writeBack(ctx, coll, t, oldVer); err != nil {
					if errors.Is(err, errVersionConflict) {
						report.Skipped++
						report.addItem(Item{ID: t.id(), OldVersion: oldVer, NewVersion: newVer, Fixed: fixed, Status: "skipped"})
					} else {
						report.addError(fmt.Sprintf("write back id=%d: %v", t.id(), err))
					}
					return
				}
				report.Written++
				report.addItem(Item{ID: t.id(), OldVersion: oldVer, NewVersion: newVer, Fixed: fixed, Status: "written"})
			} else {
				// dry-run
				report.addItem(Item{ID: t.id(), OldVersion: oldVer, NewVersion: newVer, Fixed: fixed, Status: "fixed"})
			}
		}
	})
}

// runVerify 校验模式: 断言所有文档 version == Cur.
func runVerify(ctx context.Context, coll *mongo.Collection, opts *cliOpts, report *Report) error {
	return iterate(ctx, coll, opts, report, func(raw bson.Raw, t modelTarget) {
		status, oldVer, newVer, fixed := classify(t)
		switch status {
		case "not_init":
			report.NotInit++
			report.addItem(Item{ID: t.id(), OldVersion: oldVer, NewVersion: newVer, Status: "not_init"})
		case "above_cur", "fixed":
			// above_cur: 版本 > Cur; fixed: 版本 < Cur, 需要迁移
			report.VerifyFail++
			report.addItem(Item{ID: t.id(), OldVersion: oldVer, NewVersion: newVer, Fixed: fixed, Status: "verify_fail"})
		case "unchanged":
			report.VerifyPass++
			report.addItem(Item{ID: t.id(), OldVersion: oldVer, NewVersion: newVer, Status: "verify_pass"})
		}
	})
}

// iterate 遍历集合, 对每个文档调用 cb.
func iterate(ctx context.Context, coll *mongo.Collection, opts *cliOpts, report *Report, cb func(bson.Raw, modelTarget)) error {
	filter := bson.D{}
	if opts.playerID != 0 {
		filter = append(filter, bson.E{Key: "_id", Value: opts.playerID})
	}

	findOpts := options.Find().SetBatchSize(256)
	if opts.limit > 0 {
		findOpts.SetLimit(int64(opts.limit))
	}

	cur, err := coll.Find(ctx, filter, findOpts)
	if err != nil {
		return pkgerrors.WithMessage(err, "find documents")
	}
	defer func() { _ = cur.Close(ctx) }()

	for cur.Next(ctx) {
		report.Total++
		var raw bson.Raw
		if err := cur.Decode(&raw); err != nil {
			report.addError(fmt.Sprintf("decode doc #%d: %v", report.Total, err))
			continue
		}

		t, ok := newTarget(opts.coll)
		if !ok {
			// 已在校验阶段拦截, 此处不会发生
			return fmt.Errorf("unsupported collection %q", opts.coll)
		}
		if err := t.decode(raw); err != nil {
			report.addError(fmt.Sprintf("unmarshal doc #%d: %v", report.Total, err))
			continue
		}

		cb(raw, t)
	}
	if err := cur.Err(); err != nil {
		return pkgerrors.WithMessage(err, "cursor error")
	}
	return nil
}

// writeBack 条件更新写回: 仅当 _id + version 匹配旧值时才写回, 防止与在线 Actor 竞争.
func writeBack(ctx context.Context, coll *mongo.Collection, t modelTarget, oldVersion int32) error {
	updateBytes, err := t.marshal()
	if err != nil {
		return pkgerrors.WithMessage(err, "marshal model")
	}

	filter := bson.D{
		{Key: "_id", Value: t.id()},
		{Key: "version", Value: oldVersion},
	}
	// 全量替换: player 的 modules 是嵌套结构, 增量更新复杂; 工具为低频操作, 可接受写放大
	res, err := coll.ReplaceOne(ctx, filter, bson.Raw(updateBytes))
	if err != nil {
		return pkgerrors.WithMessage(err, "replace document")
	}
	if res.MatchedCount == 0 {
		return errVersionConflict
	}
	return nil
}

// writeBackup 将原始文档写入备份文件(JSONL 格式, 每行一条 Extended JSON).
func writeBackup(f *os.File, raw bson.Raw) {
	jsonBytes, err := bson.MarshalExtJSON(raw, false, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[warn] marshal backup doc to extjson failed: %v\n", err)
		return
	}
	w := bufio.NewWriter(f)
	_, _ = w.Write(jsonBytes)
	_ = w.WriteByte('\n')
	_ = w.Flush()
}
