package utils

import (
	"strings"

	"github.com/godyy/ggs/internal/infra/actor/protocol/registry/c2s"
	pkgerrors "github.com/pkg/errors"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// BuildC2SReq 根据消息名与 JSON 体构造已注册的 c2s 请求消息.
// name 可省略 "Req" 后缀.
func BuildC2SReq(name, body string) (proto.Message, error) {
	if !strings.HasSuffix(name, "Req") {
		name += "Req"
	}

	fullName := protoreflect.FullName("c2s." + name)
	mt, err := protoregistry.GlobalTypes.FindMessageByName(fullName)
	if err != nil {
		return nil, pkgerrors.WithMessagef(err, "find message type %s", fullName)
	}

	req := mt.New().Interface()
	if _, ok := c2s.Registry.GetPid(req); !ok {
		return nil, pkgerrors.Errorf("message not registered: %s", fullName)
	}

	if err := protojson.Unmarshal([]byte(body), req); err != nil {
		return nil, pkgerrors.WithMessage(err, "unmarshal message body")
	}
	return req, nil
}
