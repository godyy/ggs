package agent

import (
	"net"

	"github.com/godyy/ggs/app/agent/internal"
	"github.com/godyy/ggs/app/agent/internal/app"
	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggs/internal/base/crypto"
	"github.com/godyy/ggs/internal/base/lifecycle"
	inet "github.com/godyy/ggs/internal/base/net"
	authjwt "github.com/godyy/ggskit/base/auth/jwt"
	codecc2s "github.com/godyy/ggskit/base/codec/c2s"
	pkgerrors "github.com/pkg/errors"
)

var (
	// tokenKey 令牌密钥.
	tokenKey any

	// packetReadWriter 数据包读写器.
	packetReadWriter *inet.PacketReadWriterWithCryptor
)

func init() {
	internal.StartAgent = func(conn net.Conn, sessionKey []byte, readInsideIndependentRoutine bool) error {
		agent, err := NewAgent(conn, sessionKey)
		if err != nil {
			return err
		}
		agent.Start(readInsideIndependentRoutine)
		return nil
	}

	lifecycle.Register(lifecycle.BeforeStart, func() error {
		if err := initTokenKey(); err != nil {
			return err
		}
		initPacketReadWriter()
		return nil
	})
}

func initTokenKey() error {
	pubKey, err := authjwt.LoadPubKey(app.Config().TokenKeyPath)
	if err != nil {
		return pkgerrors.WithMessage(err, "load token key")
	}
	tokenKey = pubKey
	return nil
}

func initPacketReadWriter() {
	tmpKey := make([]byte, 16)
	tmpCrypto, _ := crypto.CreateAESCrypto(tmpKey)
	minLen := uint32(tmpCrypto.EncryptedLen(codecc2s.HeadLen))
	maxLen := uint32(128 * 1024)
	packetReadWriter = inet.NewPacketReadWriterWithCryptor(minLen, maxLen, consts.ReadWriteTimeout)
}
