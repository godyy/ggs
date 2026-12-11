// dbrepair 数据修复工具: 扫描/修复/校验 game_<serverID> 库中需要版本迁移的文档.
//
// 核心原则: 复用模型自身的 FixVersion(), 不实现第二套迁移逻辑.
// 操作流程: scan(只读报告) → backup → fix(显式 -apply 才写库) → verify.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	opts := &cliOpts{}
	flag.StringVar(&opts.mongoURI, "mongo-uri", "", "mongo connection uri")
	flag.StringVar(&opts.db, "db", "", "target database name, e.g. game_1")
	flag.StringVar(&opts.coll, "coll", "", "collection name: players | chatrooms")
	flag.StringVar(&opts.mode, "mode", "scan", "operation mode: scan | fix | verify")
	flag.BoolVar(&opts.apply, "apply", false, "actually write to db (fix mode only; without it, dry-run)")
	flag.StringVar(&opts.backupOut, "backup-out", "", "backup affected docs to JSONL file before write (fix -apply only)")
	flag.Int64Var(&opts.playerID, "player-id", 0, "filter by player id (players collection only)")
	flag.IntVar(&opts.limit, "limit", 0, "max docs to process (0 = unlimited)")
	flag.StringVar(&opts.gdconfVersion, "gdconf-version", "dev", "gdconf version to load (db = gdconf_<version>)")
	flag.StringVar(&opts.gdconfURI, "gdconf-uri", "", "gdconf mongo uri (default: same as -mongo-uri)")
	flag.Parse()

	// 带信号处理的 context, 支持优雅退出
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Println("[info] received signal, cancelling...")
		cancel()
	}()

	if err := run(ctx, opts); err != nil {
		log.Fatalf("dbrepair failed: %v", err)
	}
}
