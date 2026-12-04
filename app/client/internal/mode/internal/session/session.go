// Package session 封装客户端的网关连接, 支持并发在途请求与延迟测量.
package session

import (
	"crypto/rand"
	"net"
	"sync"
	"time"

	inet "github.com/godyy/ggs/app/client/internal/net"
	icrypto "github.com/godyy/ggs/internal/base/crypto"
	codecc2s "github.com/godyy/ggskit/base/codec/c2s"
	pkgerrors "github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

// reqTimeout 单条请求的等待超时.
const reqTimeout = 5 * time.Second

var (
	// ErrTimeout 请求超时.
	ErrTimeout = pkgerrors.New("request timeout")
	// ErrClosed 会话已关闭.
	ErrClosed = pkgerrors.New("session closed")
)

// Observer 请求结果观测者, 用于延迟与成功率统计.
type Observer interface {
	// OnReqResult 在请求结束时回调, rtt 为往返耗时, err 非空表示失败.
	OnReqResult(rtt time.Duration, err error)
}

// pendingReq 一条在途请求.
type pendingReq struct {
	sendAt time.Time          // 发送时间, 用于计算往返耗时
	ch     chan proto.Message // 响应通道, 容量1避免投递阻塞
}

// Session 客户端会话, 管理与网关的连接并支持并发在途请求.
type Session struct {
	stream  *inet.Stream
	obs     Observer
	onPush  func(proto.Message)
	onClose func(error)

	mtx     sync.Mutex
	seqIncr uint32                 // Seq自增键
	pending map[uint32]*pendingReq // seq -> 在途请求
	closed  bool

	done chan struct{} // 连接关闭时关闭
}

// Dial 连接网关、交换密钥并创建会话.
func Dial(addr string, obs Observer, onPush func(proto.Message), onClose func(error)) (*Session, error) {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}

	// 交换密钥.
	sessionKey, err := exchangeSecretKey(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}

	s := &Session{
		obs:     obs,
		onPush:  onPush,
		onClose: onClose,
		pending: make(map[uint32]*pendingReq),
		done:    make(chan struct{}),
	}

	stream, err := inet.NewStream(conn, sessionKey, s)
	if err != nil {
		conn.Close()
		return nil, err
	}
	s.stream = stream
	return s, nil
}

// SendReq 发送请求并等待响应, 同时记录往返耗时.
func (s *Session) SendReq(msg proto.Message) (proto.Message, error) {
	seq, pr, err := s.register()
	if err != nil {
		return nil, err
	}

	if err := s.stream.SendReq(seq, msg); err != nil {
		s.unregister(seq)
		s.observe(pr, err)
		return nil, err
	}

	timer := time.NewTimer(reqTimeout)
	defer timer.Stop()

	select {
	case rsp := <-pr.ch:
		s.observe(pr, nil)
		return rsp, nil
	case <-timer.C:
		s.unregister(seq)
		s.observe(pr, ErrTimeout)
		return nil, ErrTimeout
	case <-s.done:
		s.unregister(seq)
		s.observe(pr, ErrClosed)
		return nil, ErrClosed
	}
}

// SendReqNoWait 连续发送 count 条请求, 不等待响应. 用于突发压测.
func (s *Session) SendReqNoWait(msg proto.Message, count int) error {
	for i := 0; i < count; i++ {
		seq, err := s.nextSeq()
		if err != nil {
			return err
		}
		if err := s.stream.SendReq(seq, msg); err != nil {
			return pkgerrors.WithMessagef(err, "send request, seq %d", seq)
		}
	}
	return nil
}

// Close 关闭会话.
func (s *Session) Close() {
	s.stream.Close()
	s.shutdown(nil)
}

// Done 返回会话关闭信号.
func (s *Session) Done() <-chan struct{} {
	return s.done
}

// register 注册一条在途请求并分配 Seq.
func (s *Session) register() (uint32, *pendingReq, error) {
	s.mtx.Lock()
	defer s.mtx.Unlock()
	if s.closed {
		return 0, nil, ErrClosed
	}
	s.seqIncr++
	pr := &pendingReq{sendAt: time.Now(), ch: make(chan proto.Message, 1)}
	s.pending[s.seqIncr] = pr
	return s.seqIncr, pr, nil
}

// nextSeq 分配 Seq, 不注册在途请求.
func (s *Session) nextSeq() (uint32, error) {
	s.mtx.Lock()
	defer s.mtx.Unlock()
	if s.closed {
		return 0, ErrClosed
	}
	s.seqIncr++
	return s.seqIncr, nil
}

// unregister 移除在途请求.
func (s *Session) unregister(seq uint32) {
	s.mtx.Lock()
	delete(s.pending, seq)
	s.mtx.Unlock()
}

// observe 回调请求结果.
func (s *Session) observe(pr *pendingReq, err error) {
	if s.obs != nil {
		s.obs.OnReqResult(time.Since(pr.sendAt), err)
	}
}

// OnStreamMsg 处理流消息, 实现 inet.Handler.
func (s *Session) OnStreamMsg(msg inet.Msg) {
	switch msg.Pt {
	case codecc2s.PtResp:
		s.deliverResp(msg.Seq, msg.Msg)
	case codecc2s.PtPush:
		if s.onPush != nil {
			s.onPush(msg.Msg)
		}
	}
}

// deliverResp 将响应投递给对应的在途请求.
func (s *Session) deliverResp(seq uint32, msg proto.Message) {
	s.mtx.Lock()
	pr := s.pending[seq]
	delete(s.pending, seq)
	s.mtx.Unlock()
	if pr == nil {
		return
	}
	pr.ch <- msg
}

// OnStreamClose 处理流关闭事件, 实现 inet.Handler.
func (s *Session) OnStreamClose(err error) {
	s.shutdown(err)
}

// shutdown 将会话置为关闭态并通知等待方.
func (s *Session) shutdown(err error) {
	s.mtx.Lock()
	if s.closed {
		s.mtx.Unlock()
		return
	}
	s.closed = true
	s.mtx.Unlock()

	close(s.done)
	if s.onClose != nil {
		s.onClose(err)
	}
}

// exchangeSecretKey 交换密钥.
func exchangeSecretKey(conn net.Conn) ([]byte, error) {
	// 生成临时secret key
	tmpKey := make([]byte, 16)
	rand.Read(tmpKey)

	// 创建加密器
	entryptor, err := icrypto.CreateRSAEncryptor()
	if err != nil {
		return nil, pkgerrors.WithMessage(err, "create encryptor failed")
	}

	// 发送临时secret key
	if err := inet.PacketReadWriter.EncryptAndWritePacket(conn, tmpKey, entryptor); err != nil {
		return nil, pkgerrors.WithMessage(err, "encrypt and write tmpKey failed")
	}

	// 接收会话密钥
	sessionKeyDecryptor, err := icrypto.CreateAESCrypto(tmpKey)
	if err != nil {
		return nil, pkgerrors.WithMessage(err, "create sessionKey decryptor failed")
	}
	sessionKey, err := inet.PacketReadWriter.ReadAndDecryptPacket(conn, sessionKeyDecryptor)
	if err != nil {
		return nil, pkgerrors.WithMessage(err, "read and decrypt sessionKey failed")
	}

	return sessionKey, nil
}
