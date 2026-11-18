package config

import (
	"github.com/godyy/ggskit/base/config"
)

func init() {
	config.AddFlag("cluster-port", 0, "cluster port, must > 0")
	config.AddFlag("http-port", 0, "http port, 0 means disable http server")
	config.AddFlag("enable-pprof", false, "enable pprof")
	config.AddFlag("enable-metrics", false, "enable prometheus metrics")
}

func (c *Config) ApplyFlags() error {
	if port, ok := config.GetFlagValue[int]("cluster-port"); ok && port > 0 {
		c.Cluster.Port = port
	}
	if port, ok := config.GetFlagValue[int]("http-port"); ok && port > 0 {
		c.HttpPort = port
	}
	if enable, ok := config.GetFlagValue[bool]("enable-pprof"); ok && enable {
		c.EnablePProf = enable
	}
	if enable, ok := config.GetFlagValue[bool]("enable-metrics"); ok && enable {
		c.EnableMetrics = enable
	}
	return nil
}
