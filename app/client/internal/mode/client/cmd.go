package client

import (
	"fmt"
	"log"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/chzyer/readline"
	"github.com/godyy/ggs/internal/infra/actor/protocol/registry/c2s"
	pkgerrors "github.com/pkg/errors"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

type cmdExecFunc func(c *cmd, cli *Client, args string) bool

type cmdExec func(cli *Client, args string) bool

type cmd struct {
	name          string                            // 命令名称
	desc          string                            // 描述
	usage         string                            // 用法
	exec          cmdExecFunc                       // 执行逻辑
	autoCompleter readline.PrefixCompleterInterface // 自动补全
}

func (c *cmd) execute(cli *Client, args string) bool {
	return c.exec(c, cli, args)
}

var (
	cmdList    []*cmd
	cmdExecMap map[string]cmdExec
)

const cmdNameSep = "|"

func registerCmd(c ...*cmd) {
	for _, c := range c {
		names := strings.Split(c.name, cmdNameSep)
		for _, name := range names {
			if _, ok := cmdExecMap[name]; ok {
				panic("cmd " + name + " already registered!")
			}
			cmdExecMap[name] = c.execute
		}
		cmdList = append(cmdList, c)
	}
}

func getCmdExec(name string) func(cli *Client, args string) bool {
	return cmdExecMap[name]
}

func cmdAllUsage() {
	log.Println("commands: name..desc..usage")
	for _, cmd := range cmdList {
		log.Printf("\t%s\t\t%s.\t\t%s", cmd.name, cmd.desc, cmd.usage)
	}
}

func cmdUsage(c *cmd) {
	log.Println("usage: " + c.usage)
}

func init() {
	cmdExecMap = make(map[string]cmdExec)
	registerCmd(
		&cmd{
			name: "help|h|?",
			desc: "print commands",
			exec: func(_ *cmd, c *Client, args string) bool {
				cmdAllUsage()
				return false
			},
			autoCompleter: readline.PcItemDynamic(func(s string) []string {
				return []string{"help", "h", "?"}
			}),
		},
		&cmd{
			name: "exit|quit|q",
			desc: "exit client",
			exec: func(_ *cmd, c *Client, args string) bool {
				return true
			},
			autoCompleter: readline.PcItemDynamic(func(s string) []string {
				return []string{"exit", "quit", "q"}
			}),
		},
		&cmd{
			name: "sendreq",
			desc: "send request message to server",
			// usage:         "sendreq msgname[Req]" + cmdSendReqArgsSp + "msgjsonbody",
			usage: `sendreq msgname {key1:value1[,key2:value2,...]}`,
			exec: func(c *cmd, cli *Client, args string) bool {
				// parts := strings.Split(args, cmdSendReqArgsSp)
				// if len(parts) < 2 {
				// 	cmdUsage(c)
				// 	return false
				// }

				parts := cmdSendReqArgsRegex.FindStringSubmatch(args)
				if len(parts) != 3 {
					cmdUsage(c)
					return false
				}

				msg := parts[1]
				body := parts[2]
				log.Printf("name:%s\t json:%s", msg, body)
				if !strings.HasSuffix(msg, "Req") {
					msg = msg + "Req"
				}

				fullName := protoreflect.FullName("c2s." + msg)
				mt, err := protoregistry.GlobalTypes.FindMessageByName(fullName)
				if err != nil {
					log.Println(pkgerrors.WithMessagef(err, "find message type %s", fullName))
					return false
				}

				req := mt.New().Interface()
				if _, ok := c2s.Registry.GetPid(req); !ok {
					log.Println(fmt.Errorf("message not registered: %s", fullName))
					return false
				}

				err = protojson.Unmarshal([]byte(body), req)
				if err != nil {
					log.Println(err)
					return false
				}

				resp, err := cli.sendReq(req)
				if err != nil {
					log.Println(err)
					return false
				}

				log.Printf("%s:{%+v}", reflect.TypeOf(resp).Elem().Name(), resp)
				return false
			},
			autoCompleter: genSendreqAutoCompleter(),
		},
		&cmd{
			name:  "burst",
			desc:  "burst-send the same request N times without waiting (load test)",
			usage: `burst msgname count {key1:value1[,key2:value2,...]}`,
			exec: func(c *cmd, cli *Client, args string) bool {
				parts := cmdBurstArgsRegex.FindStringSubmatch(args)
				if len(parts) != 4 {
					cmdUsage(c)
					return false
				}

				msg := parts[1]
				count, err := strconv.Atoi(parts[2])
				if err != nil || count <= 0 {
					log.Printf("invalid count: %s", parts[2])
					return false
				}
				body := parts[3]
				log.Printf("name:%s\t count:%d\t json:%s", msg, count, body)
				if !strings.HasSuffix(msg, "Req") {
					msg = msg + "Req"
				}

				fullName := protoreflect.FullName("c2s." + msg)
				mt, err := protoregistry.GlobalTypes.FindMessageByName(fullName)
				if err != nil {
					log.Println(pkgerrors.WithMessagef(err, "find message type %s", fullName))
					return false
				}

				req := mt.New().Interface()
				if _, ok := c2s.Registry.GetPid(req); !ok {
					log.Println(fmt.Errorf("message not registered: %s", fullName))
					return false
				}

				if err = protojson.Unmarshal([]byte(body), req); err != nil {
					log.Println(err)
					return false
				}

				if err = cli.burstReq(req, count); err != nil {
					log.Println(err)
					return false
				}

				log.Printf("burst sent %d %s", count, msg)
				return false
			},
			autoCompleter: genBurstAutoCompleter(),
		},
	)
}

var (
	cmdSendReqArgsRegex = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_]*)\s+({.*})$`)
	// cmdBurstArgsRegex 匹配 "msgname count {jsonbody}".
	cmdBurstArgsRegex = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_]*)\s+(\d+)\s+({.*})$`)
)

// genC2SReqCompleterChildren 生成 c2s 请求消息的自动补全子项.
func genC2SReqCompleterChildren() []readline.PrefixCompleterInterface {
	marshalOptions := protojson.MarshalOptions{
		EmitUnpopulated: true,
	}
	var children []readline.PrefixCompleterInterface
	protoregistry.GlobalTypes.RangeMessages(func(mt protoreflect.MessageType) bool {
		if mt.Descriptor().FullName().Parent() == "c2s" && strings.HasSuffix(string(mt.Descriptor().Name()), "Req") {
			jb, _ := marshalOptions.Marshal(mt.New().Interface())
			children = append(children, readline.PcItem(string(mt.Descriptor().Name()), readline.PcItem(string(jb))))
		}
		return true
	})
	return children
}

func genSendreqAutoCompleter() readline.PrefixCompleterInterface {
	return readline.PcItem("sendreq", genC2SReqCompleterChildren()...)
}

func genBurstAutoCompleter() readline.PrefixCompleterInterface {
	return readline.PcItem("burst", genC2SReqCompleterChildren()...)
}
