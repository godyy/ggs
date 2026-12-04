package utils

import (
	"crypto"
	"encoding/json"
	"time"

	"github.com/godyy/ggs/internal/models"
	authjwt "github.com/godyy/ggskit/base/auth/jwt"
	"github.com/godyy/ggskit/base/env"
	pkgerrors "github.com/pkg/errors"
)

// LoadSignKey 加载 token 签名私钥.
func LoadSignKey(path string) (crypto.PrivateKey, error) {
	return authjwt.LoadPrivKey(path)
}

// GenUserToken 为指定用户生成登录 token.
func GenUserToken(priKey crypto.PrivateKey, uid string) (string, error) {
	info := &models.UserInfo{UID: uid}
	sub, err := json.Marshal(info)
	if err != nil {
		return "", pkgerrors.WithMessage(err, "marshal user info")
	}
	return authjwt.SignToken(priKey, env.Get().Stage(), string(sub), 5*time.Minute, time.Now())
}
