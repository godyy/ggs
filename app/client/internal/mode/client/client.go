package client

import (
	"errors"
	"fmt"
	"log"
	"reflect"
	"time"

	"github.com/godyy/ggs/app/client/internal/conf"
	"github.com/godyy/ggs/app/client/internal/mode"
	"github.com/godyy/ggs/app/client/internal/mode/internal/session"
	"github.com/godyy/ggs/internal/base/consts"
	pbc2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/c2s"
	pbcom "github.com/godyy/ggs/internal/infra/actor/protocol/pb/common"
	"google.golang.org/protobuf/proto"
)

const (
	stateInit  = 0 // 初始状态,负责创建角色，获取登录角色令牌等.
	stateLogin = 1 // 负责连接网关，登录游戏角色.
	statePlay  = 2 // 游玩状态. 解析命令行输入.
)

type Client struct {
	state      int32            // 状态
	agentToken string           // 网关令牌
	sess       *session.Session // 会话
}

func init() {
	// 注册模块
	mode.RegisterMode("client", func() mode.Mode {
		applyFlags()
		return &Client{}
	})
}

// Start 启动
func (c *Client) Start() {
	go c.loop()
}

// Stop 停止
func (c *Client) Stop() {

}

// changeState 改变状态
func (c *Client) changeState(state int32) {
	c.state = state
}

// loop 主循环.
func (c *Client) loop() {
	for {
		stateLogics[c.state].run(c)
	}
}

// connectAgent 连接网关.
func (c *Client) connectAgent() error {
	sess, err := session.Dial(conf.AgentAddr, nil, func(msg proto.Message) {
		log.Printf("receive push, %s{%+v}", reflect.TypeOf(msg).Elem().Name(), msg)
	}, func(err error) {
		if err != nil {
			log.Fatalf("stream closed: %v", err)
		}
	})
	if err != nil {
		return err
	}
	c.sess = sess
	return nil
}

// sendReq 发送请求, 并等待响应.
func (c *Client) sendReq(msg proto.Message) (proto.Message, error) {
	if c.sess == nil {
		return nil, errors.New("not connected")
	}
	return c.sess.SendReq(msg)
}

// burstReq 连续发送 count 条相同请求, 不等待回复.
// 用于压测: 单连接快速灌入大量请求, 制造目标 Actor 信箱积压.
func (c *Client) burstReq(msg proto.Message, count int) error {
	if c.sess == nil {
		return errors.New("not connected")
	}
	return c.sess.SendReqNoWait(msg, count)
}

// sendReq 泛型封装
func sendReq[Req, Resp proto.Message](c *Client, req Req) (r Resp, err error) {
	var resp proto.Message
	resp, err = c.sendReq(req)
	if err != nil {
		return r, err
	}

	var ok bool
	r, ok = resp.(Resp)
	if !ok {
		if respErr, ok := resp.(*pbcom.Error); ok {
			return r, fmt.Errorf("%+v", respErr)
		}
		return r, fmt.Errorf("resp is %T", resp)
	}

	return
}

func (c *Client) tick() {
	tickHeartbeat := time.NewTicker(consts.HeartbeatInterval)
	for {
		select {
		case <-tickHeartbeat.C:
			log.Println("heartbeat.")
			if _, err := sendReq[*pbc2s.HeartbeatReq, *pbc2s.HeartbeatResp](c, &pbc2s.HeartbeatReq{}); err != nil {
				log.Fatalf("send heartbeat failed, %v", err)
			}
		}
	}
}
