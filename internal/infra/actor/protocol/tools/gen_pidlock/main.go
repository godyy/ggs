// gen_pidlock 生成 / 校验协议向后兼容锁文件.
//
// 锁文件记录每个协议消息的 PID 与字段签名, 用于在 CI 中拦截破坏性变更:
//   - 消息被删除 / 改名(PID 由消息全名哈希而来, 改名即改变 PID);
//   - 已存在字段被删除 / 改名 / 改类型 / 重编号.
//
// 新增消息或新增字段属于兼容变更, 不拦截.
//
// 用法:
//
//	go run tools/gen_pidlock/main.go -mode=gen   -descriptor-set=./registry/descriptor.pb -lock=./registry/pid.lock.json
//	go run tools/gen_pidlock/main.go -mode=check -descriptor-set=./registry/descriptor.pb -lock=./registry/pid.lock.json
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"

	"github.com/godyy/ggs/internal/infra/actor/protocol/tools/internal/protocolgen"
	"github.com/godyy/ggskit/base/protocol"
	pkgerrors "github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

// lockVersion 锁文件格式版本.
const lockVersion = 1

// protocolPackages 需要纳入锁的 proto 包(其余导入类型忽略).
var protocolPackages = map[string]struct{}{
	"c2s":    {},
	"s2s":    {},
	"common": {},
}

// fieldSig 字段签名.
type fieldSig struct {
	Number int    `json:"number"` // 字段号
	Name   string `json:"name"`   // 字段名
	Type   string `json:"type"`   // 字段类型
	Label  string `json:"label"`  // 字段标签(optional/repeated)
}

// msgSig 消息签名.
type msgSig struct {
	// PID 仅对可注册协议消息有意义, 非注册消息为空.
	PID    *uint32    `json:"pid,omitempty"`
	Fields []fieldSig `json:"fields"`
}

// lockFile 锁文件结构.
type lockFile struct {
	Version  int                `json:"version"`
	Messages map[string]*msgSig `json:"messages"`
}

func main() {
	mode := flag.String("mode", "gen", "运行模式: gen 生成锁文件, check 校验兼容性")
	descriptorSet := flag.String("descriptor-set", "", "protoc 生成的 FileDescriptorSet 文件路径")
	lockPath := flag.String("lock", "", "锁文件路径")
	flag.Parse()

	if *descriptorSet == "" || *lockPath == "" {
		fmt.Fprintln(os.Stderr, "must set -descriptor-set and -lock")
		os.Exit(2)
	}

	if err := run(*mode, *descriptorSet, *lockPath); err != nil {
		fmt.Fprintf(os.Stderr, "gen_pidlock failed: %v\n", err)
		os.Exit(1)
	}
}

func run(mode, descriptorSet, lockPath string) error {
	current, err := buildLock(descriptorSet)
	if err != nil {
		return err
	}

	switch mode {
	case "gen":
		return writeLock(lockPath, current)
	case "check":
		base, err := readLock(lockPath)
		if err != nil {
			return err
		}
		return checkCompat(base, current)
	default:
		return fmt.Errorf("unknown mode %q", mode)
	}
}

// buildLock 从 descriptor set 构建当前锁.
func buildLock(descriptorSet string) (*lockFile, error) {
	data, err := os.ReadFile(descriptorSet)
	if err != nil {
		return nil, pkgerrors.WithMessagef(err, "read descriptor set %s", descriptorSet)
	}

	fdset := &descriptorpb.FileDescriptorSet{}
	if err := proto.Unmarshal(data, fdset); err != nil {
		return nil, pkgerrors.WithMessage(err, "unmarshal descriptor set")
	}

	files, err := protodesc.NewFiles(fdset)
	if err != nil {
		return nil, pkgerrors.WithMessage(err, "build file descriptors")
	}

	lock := &lockFile{
		Version:  lockVersion,
		Messages: make(map[string]*msgSig),
	}

	files.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		pkg := string(fd.Package())
		if _, ok := protocolPackages[pkg]; !ok {
			return true
		}
		msgs := fd.Messages()
		for i := 0; i < msgs.Len(); i++ {
			md := msgs.Get(i)
			lock.Messages[string(md.FullName())] = messageSig(pkg, md)
		}
		return true
	})

	if len(lock.Messages) == 0 {
		return nil, pkgerrors.New("no protocol messages found in descriptor set")
	}
	return lock, nil
}

// messageSig 计算单个消息的签名.
func messageSig(pkg string, md protoreflect.MessageDescriptor) *msgSig {
	sig := &msgSig{Fields: make([]fieldSig, 0, md.Fields().Len())}

	// 仅可注册为协议的消息才计算 PID.
	if isRegistrable(pkg, string(md.Name())) {
		pid := protocol.HashPID(string(md.FullName()))
		sig.PID = &pid
	}

	fields := md.Fields()
	for i := 0; i < fields.Len(); i++ {
		f := fields.Get(i)
		sig.Fields = append(sig.Fields, fieldSig{
			Number: int(f.Number()),
			Name:   string(f.Name()),
			Type:   f.Kind().String(),
			Label:  fieldLabel(f),
		})
	}
	sort.Slice(sig.Fields, func(i, j int) bool {
		return sig.Fields[i].Number < sig.Fields[j].Number
	})
	return sig
}

// fieldLabel 返回字段标签.
func fieldLabel(f protoreflect.FieldDescriptor) string {
	if f.IsList() {
		return "repeated"
	}
	if f.HasOptionalKeyword() {
		return "optional"
	}
	return "singular"
}

// isRegistrable 判断消息是否会被注册为协议, 约定与 tools/gen_register 共用在 protocolgen.
func isRegistrable(pkg, name string) bool {
	if pkg == "common" && protocolgen.IsCommonMessage(name) {
		return true
	}
	return protocolgen.IsRegistrableMessageName(name)
}

// writeLock 写入锁文件.
func writeLock(path string, lock *lockFile) error {
	data, err := json.MarshalIndent(lock, "", "  ")
	if err != nil {
		return pkgerrors.WithMessage(err, "marshal lock")
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return pkgerrors.WithMessagef(err, "write lock %s", path)
	}
	fmt.Printf("pid lock written: %s (%d messages)\n", path, len(lock.Messages))
	return nil
}

// readLock 读取锁文件.
func readLock(path string) (*lockFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, pkgerrors.WithMessagef(err, "read lock %s", path)
	}
	lock := &lockFile{}
	if err := json.Unmarshal(data, lock); err != nil {
		return nil, pkgerrors.WithMessagef(err, "unmarshal lock %s", path)
	}
	return lock, nil
}

// checkCompat 校验当前协议相对基线锁是否为兼容变更.
func checkCompat(base, current *lockFile) error {
	var breaking []string

	for name, b := range base.Messages {
		c, ok := current.Messages[name]
		if !ok {
			breaking = append(breaking, fmt.Sprintf("消息被删除或改名: %s", name))
			continue
		}
		if b.PID != nil && (c.PID == nil || *c.PID != *b.PID) {
			breaking = append(breaking, fmt.Sprintf("消息 PID 变化: %s", name))
		}
		curFields := make(map[int]fieldSig, len(c.Fields))
		for _, f := range c.Fields {
			curFields[f.Number] = f
		}
		for _, bf := range b.Fields {
			cf, ok := curFields[bf.Number]
			if !ok {
				breaking = append(breaking, fmt.Sprintf("字段被删除: %s#%d(%s)", name, bf.Number, bf.Name))
				continue
			}
			if cf.Name != bf.Name {
				breaking = append(breaking, fmt.Sprintf("字段改名或重编号: %s#%d %s -> %s", name, bf.Number, bf.Name, cf.Name))
			}
			if cf.Type != bf.Type {
				breaking = append(breaking, fmt.Sprintf("字段类型变化: %s#%d(%s) %s -> %s", name, bf.Number, bf.Name, bf.Type, cf.Type))
			}
		}
	}

	// 新增消息 / 字段属兼容变更, 仅提示.
	var added int
	for name := range current.Messages {
		if _, ok := base.Messages[name]; !ok {
			added++
		}
	}

	if len(breaking) > 0 {
		sort.Strings(breaking)
		for _, b := range breaking {
			fmt.Fprintf(os.Stderr, "::error::破坏性协议变更: %s\n", b)
		}
		return fmt.Errorf("检测到 %d 处破坏性协议变更", len(breaking))
	}

	fmt.Printf("协议向后兼容校验通过 (新增消息 %d 个为兼容变更)\n", added)
	return nil
}
