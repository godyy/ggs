# 协议向后兼容规则

> 适用范围：`internal/infra/actor/protocol/protos` 下的 C2S / S2S / common 协议。
> 配套：锁文件 `internal/infra/actor/protocol/registry/pid.lock.json`，生成/校验工具 `tools/gen_pidlock`。

## 1. 背景

协议消息的 PID **不是显式分配，而是由消息全名（`proto` package + message 名）做 FNV-32a 哈希**得出
（实现见 `ggskit/base/protocol.Registry`）。因此：

- **改消息名、改 `package`，都会静默改变 PID**，导致客户端无法解码，且编译期不报错。
- 字段号才是线上的真实契约；字段名会影响 protojson 客户端（如 `app/client`）。

为把兼容性从「口头约定」变成「可执行门禁」，采用 **锁文件 + CI 校验**：把当前每个消息的 PID 与字段签名固化到
`registry/pid.lock.json`，CI 拿当前代码与基线分支的锁文件比对，发现破坏性变更即失败。

## 2. 规则

### 2.1 破坏性变更（禁止，如需必须走新协议 + 弃用旧协议）

- 删除或改名一个**已存在的消息**。
- 改消息的 **`package`** 或 **`go_package`**（现有消息）。
- 删除、改名、重编号一个**已存在的字段**。
- 修改**已存在字段的类型**。
- 删除或重编号**枚举值**（如 `common.ErrCode`）。

### 2.2 兼容变更（允许）

- 新增消息。
- 新增字段（使用**未使用过的、更大的字段号**）。
- 新增枚举值（追加在末尾，保持既有值不变）。

### 2.3 字段号约定

- 字段号**只增不复用、不重编号**。
- 删除字段时，用 `reserved` 标记字段号与字段名，防止后续误复用：

```proto
message Foo {
  reserved 3;        // 不要复用 3 号字段
  reserved "oldName"; // 不要复用 oldName
}
```

## 3. 门禁机制

- `make protos` 会在生成 `register.go` 的同时，用 `protoc` 产出 `FileDescriptorSet`，并由 `gen_pidlock`
  **刷新** `registry/pid.lock.json`（锁文件需随 PR 提交）。
- CI `gen-drift` job 中：
  1. 生成物漂移校验：`make protos` 后工作区必须无 diff（保证锁文件与代码同步）。
  2. **向后兼容校验**：取基线分支（PR 为 `base_ref`，否则 `main`）的锁文件，用 `gen_pidlock -mode=check`
     校验当前协议，出现破坏性变更即失败。

## 4. 本地命令

```bash
# 重新生成协议、register.go 与 PID 锁(随代码一起提交)
make protos

# 与指定基线锁文件做向后兼容校验(默认与当前锁文件比对)
make check-proto-compat

# 与自定义基线比对, 例如与 main 分支
make check-proto-compat compat_base_lock=/tmp/main.pid.lock.json
```

## 5. 注意

- `registry/pid.lock.json` 是生成物，**不要手工编辑**；改协议后执行 `make protos`。
- `registry/descriptor.pb` 是中间产物，已被 `.gitignore` 忽略。
- 新增可注册协议还须遵守消息命名后缀约定（`Req` / `Resp` / `Push` / `Ntf`），见 `tools/gen_register`。
