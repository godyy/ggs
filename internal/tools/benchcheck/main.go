// Command benchcheck 校验压测报告是否满足阈值门禁, 用于 CI 回归.
// 用法: benchcheck -report <cur.json> [-baseline <base.json>] -thresholds <thresholds.json>
package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/godyy/ggs/internal/bench"
)

func main() {
	reportPath := flag.String("report", "", "current report json path")
	baselinePath := flag.String("baseline", "", "baseline report json path, optional")
	thresholdsPath := flag.String("thresholds", "", "thresholds json path")
	flag.Parse()

	if *reportPath == "" {
		log.Fatal("-report is required")
	}
	if *thresholdsPath == "" {
		log.Fatal("-thresholds is required")
	}

	// 读取当前报告.
	cur, err := bench.LoadJSON(*reportPath)
	if err != nil {
		log.Fatal(err)
	}

	// 读取基线报告(缺失时跳过回归比对).
	var base *bench.Report
	if *baselinePath != "" {
		if _, statErr := os.Stat(*baselinePath); statErr == nil {
			base, err = bench.LoadJSON(*baselinePath)
			if err != nil {
				log.Fatal(err)
			}
		} else {
			log.Printf("baseline %s not found, skip regression check", *baselinePath)
		}
	}

	// 读取阈值.
	thresholds, err := bench.LoadThresholds(*thresholdsPath)
	if err != nil {
		log.Fatal(err)
	}

	log.Printf("current: %s failRate=%.4f", cur.Summary, cur.Summary.FailRate())
	if base != nil {
		log.Printf("baseline: %s failRate=%.4f", base.Summary, base.Summary.FailRate())
	}

	violations := thresholds.Check(cur, base)
	if len(violations) == 0 {
		fmt.Println("bench check passed")
		return
	}

	fmt.Println("bench check failed:")
	for _, v := range violations {
		fmt.Printf("  - %s: want %s, got %s\n", v.Metric, v.Want, v.Got)
	}
	os.Exit(1)
}
