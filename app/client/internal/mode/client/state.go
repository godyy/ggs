package client

import (
	"context"
	"crypto"
	"io"
	"log"
	"os"
	"strings"
	"sync"

	"github.com/chzyer/readline"
	"github.com/godyy/ggs/app/client/internal/conf"
	"github.com/godyy/ggs/app/client/internal/mode/internal/utils"
	"github.com/godyy/ggs/internal/base/consts"
	pbc2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/c2s"
	authjwt "github.com/godyy/ggskit/base/auth/jwt"
	"github.com/godyy/ggskit/utils/ctxutils"
)

type stateLogic interface {
	run(c *Client)
}

var stateLogics = [...]stateLogic{
	stateInit:  &stateInitLogic{},
	stateLogin: &stateLoginLogic{},
	statePlay:  &statePlayLogic{},
}

// stateInitLogic stateInit 状态逻辑.
type stateInitLogic struct {
	signKey         crypto.PrivateKey
	onceLoadSignKey sync.Once
}

func (s *stateInitLogic) run(c *Client) {
	ctx, cancel := ctxutils.WithTimeout(context.Background(), consts.DefaultTimeout)
	defer cancel()

	// 生成用户userToken
	userToken, err := utils.GenUserToken(s.getSignKey(), uid)
	if err != nil {
		log.Fatalf("gen user token failed: %v", err)
	}

	// 确保角色存在
	characterId, err := utils.EnsureCharacter(ctx, conf.LoginURLRoot, userToken, serverId)
	if err != nil {
		log.Fatalf("ensure character failed: %v", err)
	}

	// 获取登录令牌.
	agentToken, err := utils.LoginCharacter(ctx, conf.LoginURLRoot, userToken, characterId)
	if err != nil {
		log.Fatalf("login character failed: %v", err)
	}

	// 切换到登录状态.
	c.agentToken = agentToken
	c.changeState(stateLogin)
}

// getSignKey 获取签名密钥.
func (s *stateInitLogic) getSignKey() crypto.PrivateKey {
	s.onceLoadSignKey.Do(func() {
		priKey, err := authjwt.LoadPrivKey(conf.SignKeyPath)
		if err != nil {
			log.Fatalf("load sign key failed: %v", err)
		}
		s.signKey = priKey
	})
	return s.signKey
}

// stateLoginLogic stateLogin 状态逻辑.
type stateLoginLogic struct{}

func (s *stateLoginLogic) run(c *Client) {
	// 连接网关.
	if err := c.connectAgent(); err != nil {
		log.Fatalf("connect agent failed: %v", err)
	}
	log.Println("connect agent successfully.")

	// 登录.
	_, err := sendReq[*pbc2s.LoginReq, *pbc2s.LoginResp](c, &pbc2s.LoginReq{
		Token:           c.agentToken,
		ProtocolVersion: consts.ProtocolVersion,
	})
	if err != nil {
		log.Fatalf("login failed, %v", err)
	}
	log.Println("login successfully.")

	c.changeState(statePlay)
}

// statePlayLogic 游玩状态逻辑.
type statePlayLogic struct {
	line          *readline.Instance
	autoCompleter *readline.PrefixCompleter
}

func (s *statePlayLogic) run(c *Client) {
	// 启动心跳协程
	go c.tick()

	// 构造自动补全
	cmdAutoCompleters := make([]readline.PrefixCompleterInterface, 0, len(cmdList))
	for _, cmd := range cmdList {
		cmdAutoCompleters = append(cmdAutoCompleters, cmd.autoCompleter)
	}
	s.autoCompleter = readline.NewPrefixCompleter(cmdAutoCompleters...)

	// 构造readline配置
	cfg := &readline.Config{
		Prompt:          "client> ",
		HistoryFile:     "./bin/.ggs_client_history",
		InterruptPrompt: "^C",
		EOFPrompt:       "exit",
		FuncIsTerminal:  nil,
		AutoComplete:    s.autoCompleter,
	}

	// 构造readline实例
	var err error
	s.line, err = readline.NewEx(cfg)
	if err != nil {
		log.Fatalf("int readline failed, %v", err)
	}
	defer s.line.Close()
	s.line.CaptureExitSignal()
	log.SetOutput(s.line.Stderr())

	// 读取命令行输入并执行对应命令
	for {
		line, err := s.line.Readline()
		if err == readline.ErrInterrupt {
			// Ctrl-C: 忽略并继续
			continue
		}
		if err == io.EOF {
			// Ctrl-D: 退出
			return
		}

		if s.exec(c, line) {
			os.Exit(0)
			break
		}
	}
}

// exec 执行一行命令, 返回是否退出。
func (s *statePlayLogic) exec(cli *Client, line string) bool {
	var (
		cmd  string
		args string
	)

	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}

	// 提取命令和参数部分
	cmd = line
	if n := strings.Index(line, " "); n > 0 {
		cmd = line[:n]
		if n < len(line)-1 {
			args = line[n+1:]
		}
	}

	// 获取并执行命令
	c := getCmdExec(cmd)
	if c == nil {
		log.Printf("unknown command: %s", cmd)
		return false
	}
	return c(cli, args)
}
