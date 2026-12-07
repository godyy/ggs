// gen_errcode 校验并汇总错误码登记.
//
// 覆盖两类错误码:
//   - Actor 协议侧: proto 枚举 common.ErrCode(从 descriptor.pb 解析), 要求值唯一且落在段位约定内;
//   - HTTP 服务侧: 各服务 app/<svc>/internal/base/errs/errcode.go(go/parser 解析),
//     按服务独立命名空间(值可跨服务重叠), 要求服务内值唯一, 且 const 与 errCodeStrings 映射一一对应.
//
// 校验通过后, gen 模式会生成汇总文档(默认 docs/ops/error-codes.md).
//
// 用法:
//
//	go run ./internal/tools/gen_errcode -mode=gen   -descriptor-set=./internal/infra/actor/protocol/registry/descriptor.pb -services-root=. -out=./docs/ops/error-codes.md
//	go run ./internal/tools/gen_errcode -mode=check -descriptor-set=./internal/infra/actor/protocol/registry/descriptor.pb -services-root=.
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	pkgerrors "github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

// protoErrCodeEnum Actor 协议错误码枚举全名.
const protoErrCodeEnum = "common.ErrCode"

// protoErrCode Actor 协议错误码项.
type protoErrCode struct {
	Name    string // 枚举名, 如 ECSuccess
	Value   int32  // 枚举值
	Comment string // 源码注释
	Segment string // 所属段位名
}

// serviceErrCode HTTP 服务错误码项.
type serviceErrCode struct {
	Name    string // const 名, 如 ErrCodeOK
	Value   int64  // 错误码值
	Comment string // const 行注释(中文描述)
	Msg     string // errCodeStrings 中的消息
}

// serviceErrCodes 单个服务的错误码集合.
type serviceErrCodes struct {
	Service    string            // 服务名, 如 login
	Path       string            // errcode.go 路径
	Codes      []serviceErrCode  // const 声明(按声明顺序)
	MsgOf      map[string]string // const 名 -> errCodeStrings 消息
	HasMapping bool              // 是否声明了 errCodeStrings 映射
}

// errCodeSegment Actor 协议错误码段位.
type errCodeSegment struct {
	Name string
	Min  int32
	Max  int32
}

// errCodeSegments Actor 协议错误码段位约定, 新增系统需同步 error.proto 注释与本表.
var errCodeSegments = []errCodeSegment{
	{Name: "通用", Min: 0, Max: 999},
	{Name: "道具", Min: 1000, Max: 1999},
	{Name: "聊天", Min: 2000, Max: 2999},
}

// segmentOf 返回错误码所属段位, 未落段位返回 nil.
func segmentOf(v int32) *errCodeSegment {
	for i := range errCodeSegments {
		if v >= errCodeSegments[i].Min && v <= errCodeSegments[i].Max {
			return &errCodeSegments[i]
		}
	}
	return nil
}

func main() {
	mode := flag.String("mode", "gen", "运行模式: gen 生成文档, check 仅校验")
	descriptorSet := flag.String("descriptor-set", "", "protoc 生成的 FileDescriptorSet 文件路径")
	servicesRoot := flag.String("services-root", ".", "仓库根目录(用于定位各服务 errcode.go)")
	out := flag.String("out", "", "gen 模式输出文档路径")
	flag.Parse()

	if *descriptorSet == "" {
		fmt.Fprintln(os.Stderr, "must set -descriptor-set")
		os.Exit(2)
	}
	if *mode == "gen" && *out == "" {
		fmt.Fprintln(os.Stderr, "gen 模式必须设置 -out")
		os.Exit(2)
	}

	if err := run(*mode, *descriptorSet, *servicesRoot, *out); err != nil {
		fmt.Fprintf(os.Stderr, "gen_errcode failed: %v\n", err)
		os.Exit(1)
	}
}

func run(mode, descriptorSet, servicesRoot, out string) error {
	protoCodes, err := parseProtoErrCodes(descriptorSet)
	if err != nil {
		return err
	}

	services, err := parseServiceErrCodes(servicesRoot)
	if err != nil {
		return err
	}

	// 汇总全部问题一次性上报, 避免逐个修复.
	var problems []string
	problems = append(problems, validateProtoCodes(protoCodes)...)
	for _, s := range services {
		problems = append(problems, validateServiceErrCodes(s)...)
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		for _, p := range problems {
			fmt.Fprintf(os.Stderr, "::error::%s\n", p)
		}
		return fmt.Errorf("错误码登记存在 %d 处问题", len(problems))
	}

	if mode == "gen" {
		return writeDoc(out, protoCodes, services)
	}
	fmt.Printf("错误码登记校验通过: Actor 协议 %d 项, HTTP 服务 %d 个\n", len(protoCodes), len(services))
	return nil
}

// parseProtoErrCodes 从 descriptor set 解析 Actor 协议错误码枚举.
func parseProtoErrCodes(descriptorSet string) ([]protoErrCode, error) {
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

	desc, err := files.FindDescriptorByName(protoErrCodeEnum)
	if err != nil {
		return nil, pkgerrors.WithMessagef(err, "find enum %s(需先 make protos 生成 descriptor.pb)", protoErrCodeEnum)
	}
	ed, ok := desc.(protoreflect.EnumDescriptor)
	if !ok {
		return nil, pkgerrors.Errorf("%s 不是枚举", protoErrCodeEnum)
	}

	vals := ed.Values()
	codes := make([]protoErrCode, 0, vals.Len())
	for i := 0; i < vals.Len(); i++ {
		vd := vals.Get(i)
		loc := vd.ParentFile().SourceLocations().ByDescriptor(vd)
		code := protoErrCode{
			Name:    string(vd.Name()),
			Value:   int32(vd.Number()),
			Comment: normalizeComment(firstNonEmpty(loc.TrailingComments, loc.LeadingComments)),
		}
		if seg := segmentOf(code.Value); seg != nil {
			code.Segment = seg.Name
		}
		codes = append(codes, code)
	}
	sort.Slice(codes, func(i, j int) bool { return codes[i].Value < codes[j].Value })
	return codes, nil
}

// validateProtoCodes 校验 Actor 协议错误码: 值唯一 + 落段位.
func validateProtoCodes(codes []protoErrCode) []string {
	var problems []string
	byValue := make(map[int32][]string)
	for _, c := range codes {
		byValue[c.Value] = append(byValue[c.Value], c.Name)
		if c.Segment == "" {
			problems = append(problems, fmt.Sprintf("Actor 协议错误码未落段位: %s=%d", c.Name, c.Value))
		}
	}
	for v, names := range byValue {
		if len(names) > 1 {
			problems = append(problems, fmt.Sprintf("Actor 协议错误码值重复: %d -> %s", v, strings.Join(names, ", ")))
		}
	}
	return problems
}

// parseServiceErrCodes 解析各服务的 errcode.go.
func parseServiceErrCodes(root string) ([]serviceErrCodes, error) {
	pattern := filepath.Join(root, "app", "*", "internal", "base", "errs", "errcode.go")
	paths, err := filepath.Glob(pattern)
	if err != nil {
		return nil, pkgerrors.WithMessagef(err, "glob %s", pattern)
	}
	if len(paths) == 0 {
		return nil, pkgerrors.Errorf("未找到 errcode.go: %s", pattern)
	}
	sort.Strings(paths)

	services := make([]serviceErrCodes, 0, len(paths))
	for _, p := range paths {
		svc, err := parseErrcodeGo(root, p)
		if err != nil {
			return nil, err
		}
		services = append(services, svc)
	}
	return services, nil
}

// parseErrcodeGo 用 go/parser 解析单个服务的 errcode.go.
func parseErrcodeGo(root, path string) (serviceErrCodes, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return serviceErrCodes{}, pkgerrors.WithMessagef(err, "parse %s", path)
	}

	svc := serviceErrCodes{
		Service: serviceNameOf(root, path),
		Path:    path,
		MsgOf:   make(map[string]string),
	}

	constComments := make(map[string]string) // const 名 -> 行注释
	seen := make(map[string]struct{})

	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		switch gd.Tok {
		case token.CONST:
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range vs.Names {
					if len(vs.Values) <= i {
						continue
					}
					v, err := parseIntExpr(vs.Values[i])
					if err != nil {
						return serviceErrCodes{}, pkgerrors.WithMessagef(err, "%s: const %s", path, name.Name)
					}
					if _, ok := seen[name.Name]; !ok {
						seen[name.Name] = struct{}{}
						svc.Codes = append(svc.Codes, serviceErrCode{Name: name.Name, Value: v})
					}
					constComments[name.Name] = normalizeComment(commentOf(vs))
				}
			}
		case token.VAR:
			// 定位 errCodeStrings 这类 map[ErrCode]string 映射(按类型识别, 不依赖变量名).
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, v := range vs.Values {
					cl, ok := v.(*ast.CompositeLit)
					if !ok || !isErrCodeMsgMap(cl.Type) {
						continue
					}
					svc.HasMapping = true
					if err := collectMapEntries(path, cl, svc.MsgOf); err != nil {
						return serviceErrCodes{}, err
					}
				}
			}
		}
	}

	// 回填 const 注释与映射消息.
	for i := range svc.Codes {
		svc.Codes[i].Comment = constComments[svc.Codes[i].Name]
		svc.Codes[i].Msg = svc.MsgOf[svc.Codes[i].Name]
	}
	return svc, nil
}

// collectMapEntries 收集 map[ErrCode]string 的键值.
func collectMapEntries(path string, cl *ast.CompositeLit, out map[string]string) error {
	for _, elt := range cl.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		keyID, ok := kv.Key.(*ast.Ident)
		if !ok {
			continue
		}
		valLit, ok := kv.Value.(*ast.BasicLit)
		if !ok || valLit.Kind != token.STRING {
			continue
		}
		msg, err := strconv.Unquote(valLit.Value)
		if err != nil {
			return pkgerrors.WithMessagef(err, "%s: unquote %s", path, valLit.Value)
		}
		out[keyID.Name] = msg
	}
	return nil
}

// isErrCodeMsgMap 判断类型是否为 map[ErrCode]string.
func isErrCodeMsgMap(t ast.Expr) bool {
	mt, ok := t.(*ast.MapType)
	if !ok {
		return false
	}
	keyID, ok := mt.Key.(*ast.Ident)
	if !ok || keyID.Name != "ErrCode" {
		return false
	}
	valID, ok := mt.Value.(*ast.Ident)
	return ok && valID.Name == "string"
}

// parseIntExpr 解析 const 值表达式, 兼容字面量与 ErrCode(0) 形式.
func parseIntExpr(e ast.Expr) (int64, error) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind != token.INT {
			return 0, pkgerrors.Errorf("非整型字面量: %s", v.Value)
		}
		return strconv.ParseInt(v.Value, 0, 64)
	case *ast.CallExpr:
		// 形如 ErrCode(0) 的类型转换.
		if len(v.Args) != 1 {
			return 0, pkgerrors.New("不支持的转换表达式")
		}
		return parseIntExpr(v.Args[0])
	default:
		return 0, pkgerrors.New("不支持的 const 值表达式")
	}
}

// commentOf 返回 ValueSpec 的行注释(优先行尾, 回退声明块前置注释).
func commentOf(vs *ast.ValueSpec) string {
	if vs.Comment != nil {
		return vs.Comment.Text()
	}
	if vs.Doc != nil {
		return vs.Doc.Text()
	}
	return ""
}

// validateServiceErrCodes 校验单个服务: 值唯一 + const↔映射一致.
func validateServiceErrCodes(s serviceErrCodes) []string {
	var problems []string

	byValue := make(map[int64][]string)
	for _, c := range s.Codes {
		byValue[c.Value] = append(byValue[c.Value], c.Name)
	}
	for v, names := range byValue {
		if len(names) > 1 {
			problems = append(problems, fmt.Sprintf("[%s] 错误码值重复: %d -> %s", s.Service, v, strings.Join(names, ", ")))
		}
	}

	if !s.HasMapping {
		problems = append(problems, fmt.Sprintf("[%s] 未找到 map[ErrCode]string 映射(errCodeStrings)", s.Service))
		return problems
	}

	constSet := make(map[string]struct{}, len(s.Codes))
	for _, c := range s.Codes {
		constSet[c.Name] = struct{}{}
		if _, ok := s.MsgOf[c.Name]; !ok {
			problems = append(problems, fmt.Sprintf("[%s] const 未登记到 errCodeStrings: %s", s.Service, c.Name))
		}
	}
	for name := range s.MsgOf {
		if _, ok := constSet[name]; !ok {
			problems = append(problems, fmt.Sprintf("[%s] errCodeStrings 存在未定义的 const: %s", s.Service, name))
		}
	}
	return problems
}

// serviceNameOf 从 errcode.go 路径提取服务名(取 app 之后的一段).
func serviceNameOf(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		rel = path
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, p := range parts {
		if p == "app" && i+1 < len(parts) {
			return parts[i+1]
		}
	}
	// 兜底: 取 errs 目录的上一级.
	return filepath.Base(filepath.Dir(filepath.Dir(path)))
}

// normalizeComment 压缩注释为单行.
func normalizeComment(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimSpace(s)
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return s
}

// firstNonEmpty 返回第一个非空字符串.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// writeDoc 生成错误码汇总文档.
func writeDoc(out string, protoCodes []protoErrCode, services []serviceErrCodes) error {
	var b strings.Builder

	b.WriteString("# 错误码登记\n\n")
	b.WriteString("> 本文件由 `internal/tools/gen_errcode` 生成, **不要手工编辑**。\n")
	b.WriteString("> 刷新: `make gen-errcode`(随 `make protos` 一并执行); 校验: `make check-errcode`。\n\n")

	b.WriteString("## 1. 背景\n\n")
	b.WriteString("错误码分散在两类载体, 容易产生「值冲突 / 越段 / `const` 与映射不一致」等静默问题:\n\n")
	b.WriteString("- **Actor 协议侧**: proto 枚举 `common.ErrCode`, 定义于 `internal/infra/actor/protocol/protos/common/error.proto`。\n")
	b.WriteString("- **HTTP 服务侧**: 各服务 `app/<service>/internal/base/errs/errcode.go`, 由 `const` 块 + `errCodeStrings` 映射手写维护。\n\n")
	b.WriteString("本文件集中登记全部错误码, 并由工具在 CI 中执行门禁校验, 把口头约定变成可执行约束。\n\n")

	b.WriteString("## 2. 段位约定\n\n")
	b.WriteString("### 2.1 Actor 协议(`common.ErrCode`)\n\n")
	b.WriteString("各系统占用独立段位, 值必须落在段位内:\n\n")
	b.WriteString("| 段位 | 范围 | 说明 |\n| --- | --- | --- |\n")
	b.WriteString("| 通用 | 0 ~ 999 | 成功 / 内部错误 / 协议与鉴权等通用错误 |\n")
	b.WriteString("| 道具 | 1000 ~ 1999 | 道具系统 |\n")
	b.WriteString("| 聊天 | 2000 ~ 2999 | 聊天系统 |\n\n")
	b.WriteString("新增系统需在 `error.proto` 中追加段位注释, 并同步本表与工具 `errCodeSegments`。\n\n")

	b.WriteString("### 2.2 HTTP 服务\n\n")
	b.WriteString("各服务为**独立命名空间**, 允许跨服务值重叠(如 `login` 与 `platform` 都从 `0` 起)。")
	b.WriteString("服务内要求: 值唯一, 且每个 `const` 与 `errCodeStrings` 一一对应。\n\n")

	b.WriteString("## 3. Actor 协议错误码(`common.ErrCode`)\n\n")
	b.WriteString(fmt.Sprintf("共 %d 项。\n\n", len(protoCodes)))
	b.WriteString("| 值 | 名称 | 段位 | 说明 |\n| --- | --- | --- | --- |\n")
	for _, c := range protoCodes {
		b.WriteString(fmt.Sprintf("| %d | `%s` | %s | %s |\n", c.Value, c.Name, c.Segment, c.Comment))
	}
	b.WriteString("\n")

	b.WriteString("## 4. HTTP 服务错误码\n\n")
	for i, s := range services {
		rel := filepath.ToSlash(s.Path)
		b.WriteString(fmt.Sprintf("### 4.%d %s\n\n", i+1, s.Service))
		b.WriteString(fmt.Sprintf("来源: `%s`, 共 %d 项。\n\n", rel, len(s.Codes)))
		b.WriteString("| 值 | 名称 | 说明 | 消息 |\n| --- | --- | --- | --- |\n")
		for _, c := range s.Codes {
			b.WriteString(fmt.Sprintf("| %d | `%s` | %s | %s |\n", c.Value, c.Name, c.Comment, c.Msg))
		}
		b.WriteString("\n")
	}

	b.WriteString("## 5. 门禁机制\n\n")
	b.WriteString("- `make protos` 在刷新协议与 PID 锁的同时重新生成本文件; CI `gen-drift` 校验生成物无漂移。\n")
	b.WriteString("- `make check-errcode`(CI 同名步骤)校验: Actor 协议值唯一且落段位、HTTP 服务内值唯一、`const` 与映射一致。\n\n")

	b.WriteString("## 6. 本地命令\n\n")
	b.WriteString("```bash\n")
	b.WriteString("# 校验错误码登记\n")
	b.WriteString("make check-errcode\n\n")
	b.WriteString("# 重新生成本文件(随 make protos 自动执行)\n")
	b.WriteString("make gen-errcode\n")
	b.WriteString("```\n")

	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		return pkgerrors.WithMessagef(err, "write doc %s", out)
	}
	fmt.Printf("错误码汇总文档已生成: %s (Actor 协议 %d 项, HTTP 服务 %d 个)\n", out, len(protoCodes), len(services))
	return nil
}
