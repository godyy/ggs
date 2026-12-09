package app

import (
	"crypto/rand"
	"fmt"
	"net"
	"sync"
	"sync/atomic"

	"github.com/godyy/ggs/app/agent/internal"
	"github.com/godyy/ggs/internal/base/consts"
	icrypto "github.com/godyy/ggs/internal/base/crypto"
	"github.com/godyy/ggs/internal/base/logger"
	inet "github.com/godyy/ggs/internal/base/net"
	pkgerrors "github.com/pkg/errors"
)

// startListen 启动监听.
func (a *appImpl) startListen() error {
	port := a.config.Port
	if port == 0 {
		return pkgerrors.New("port not specified")
	}

	l, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return pkgerrors.WithMessagef(err, "listening at :%d", port)
	}

	// 初始化连接限流器.
	a.connLimiter = newConnLimiter(a.config.Conn.MaxConnections, a.config.Conn.MaxConnsPerIP)

	logger.Get().Infof("agent listening at :%d", port)
	a.listener = l
	go a.listenLoop()

	return nil
}

// stopListen 停止监听.
func (a *appImpl) stopListen() error {
	if err := a.listener.Close(); err != nil {
		return pkgerrors.WithMessage(err, "close listener")
	}
	return nil
}

// listenLoop 监听循环.
func (a *appImpl) listenLoop() {
	for {
		conn, err := a.listener.Accept()
		if err != nil {
			break
		}

		go a.handleConn(conn)
	}
}

// handleConn 处理连接.
func (a *appImpl) handleConn(conn net.Conn) {
	// 连接限流: 全局最大连接数 + 单 IP 最大连接数.
	// handleConn 会阻塞到连接断开(readLoop 同步执行), 故 defer 可正确管理计数器生命周期.
	remoteIP := extractIP(conn.RemoteAddr())
	if !a.connLimiter.acquire(remoteIP) {
		logger.Get().Warnf("connection rejected by limiter, remote=%s", conn.RemoteAddr().String())
		conn.Close()
		return
	}
	defer a.connLimiter.release(remoteIP)

	// 交换密钥
	sessionKey, err := a.exchangeSecretKey(conn)
	if err != nil {
		logger.Get().Errorf("exchange secret key failed, remote=%s, %v", conn.RemoteAddr().String(), err)
		conn.Close()
		return
	}

	// 启动agent
	if err := internal.StartAgent(conn, sessionKey, false); err != nil {
		logger.Get().Errorf("start agent failed, remote=%s, %v", conn.RemoteAddr().String(), err)
		conn.Close()
		return
	}
}

// exchangeSecretKey 交换密钥.
func (a *appImpl) exchangeSecretKey(conn net.Conn) ([]byte, error) {
	// 读取临时密钥
	encryptedTmpSecret, err := inet.ReadPacket(conn, consts.ReadWriteTimeout)
	if err != nil {
		return nil, pkgerrors.WithMessage(err, "read tmp secret")
	}

	// 解密临时密钥
	tmpSecret, err := a.secretDecryptor.Decrypt(encryptedTmpSecret)
	if err != nil {
		return nil, pkgerrors.WithMessage(err, "decrypt tmp secret")
	}

	// 生成会话密钥
	sessionKey := make([]byte, 16)
	if _, err := rand.Read(sessionKey); err != nil {
		return nil, pkgerrors.WithMessage(err, "generate session key")
	}

	// 利用临时密钥创建会话密钥加密器
	sessionKeyEncryptor, err := icrypto.CreateAESCrypto(tmpSecret)
	if err != nil {
		return nil, pkgerrors.WithMessage(err, "create session key encryptor")
	}

	// 加密会话密钥
	encryptedSessionKey, err := sessionKeyEncryptor.Encrypt(sessionKey)
	if err != nil {
		return nil, pkgerrors.WithMessage(err, "encrypt session key")
	}

	// 发送加密后的会话密钥
	if err := inet.WritePacket(conn, encryptedSessionKey, consts.ReadWriteTimeout); err != nil {
		return nil, pkgerrors.WithMessage(err, "write encrypted session key")
	}

	return sessionKey, nil
}

// connLimiter 连接限流器: 全局最大连接数 + 单 IP 最大连接数.
// <=0 表示不限制.
type connLimiter struct {
	maxConnections int32        // 全局最大连接数
	maxConnsPerIP  int32        // 单 IP 最大连接数
	current        atomic.Int32 // 当前全局连接数
	byIP           sync.Map     // map[string]*atomic.Int32 单 IP 连接数
}

func newConnLimiter(maxConnections, maxConnsPerIP int) *connLimiter {
	return &connLimiter{
		maxConnections: int32(maxConnections),
		maxConnsPerIP:  int32(maxConnsPerIP),
	}
}

// acquire 尝试获取一个连接配额, 返回是否允许.
func (l *connLimiter) acquire(ip string) bool {
	// 全局连接数限制.
	if l.maxConnections > 0 {
		if l.current.Add(1) > l.maxConnections {
			l.current.Add(-1)
			return false
		}
	}

	// 单 IP 连接数限制.
	if l.maxConnsPerIP > 0 && ip != "" {
		v, _ := l.byIP.LoadOrStore(ip, &atomic.Int32{})
		cnt := v.(*atomic.Int32)
		if cnt.Add(1) > l.maxConnsPerIP {
			cnt.Add(-1)
			if l.maxConnections > 0 {
				l.current.Add(-1)
			}
			return false
		}
	}

	return true
}

// release 释放一个连接配额.
func (l *connLimiter) release(ip string) {
	if l.maxConnections > 0 {
		l.current.Add(-1)
	}
	if l.maxConnsPerIP > 0 && ip != "" {
		if v, ok := l.byIP.Load(ip); ok {
			cnt := v.(*atomic.Int32)
			if cnt.Add(-1) <= 0 {
				l.byIP.Delete(ip)
			}
		}
	}
}

// extractIP 从 net.Addr 中提取 IP 地址(去掉端口).
func extractIP(addr net.Addr) string {
	if tcpAddr, ok := addr.(*net.TCPAddr); ok {
		return tcpAddr.IP.String()
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return host
}
