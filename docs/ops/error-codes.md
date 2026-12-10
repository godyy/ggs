# 错误码登记

> 本文件由 `internal/tools/gen_errcode` 生成, **不要手工编辑**。
> 刷新: `make gen-errcode`(随 `make protos` 一并执行); 校验: `make check-errcode`。

## 1. 背景

错误码分散在两类载体, 容易产生「值冲突 / 越段 / `const` 与映射不一致」等静默问题:

- **Actor 协议侧**: proto 枚举 `common.ErrCode`, 定义于 `internal/infra/actor/protocol/protos/common/error.proto`。
- **HTTP 服务侧**: 各服务 `app/<service>/internal/base/errs/errcode.go`, 由 `const` 块 + `errCodeStrings` 映射手写维护。

本文件集中登记全部错误码, 并由工具在 CI 中执行门禁校验, 把口头约定变成可执行约束。

## 2. 段位约定

### 2.1 Actor 协议(`common.ErrCode`)

各系统占用独立段位, 值必须落在段位内:

| 段位 | 范围 | 说明 |
| --- | --- | --- |
| 通用 | 0 ~ 999 | 成功 / 内部错误 / 协议与鉴权等通用错误 |
| 道具 | 1000 ~ 1999 | 道具系统 |
| 聊天 | 2000 ~ 2999 | 聊天系统 |

新增系统需在 `error.proto` 中追加段位注释, 并同步本表与工具 `errCodeSegments`。

### 2.2 HTTP 服务

各服务为**独立命名空间**, 允许跨服务值重叠(如 `login` 与 `platform` 都从 `0` 起)。服务内要求: 值唯一, 且每个 `const` 与 `errCodeStrings` 一一对应。

## 3. Actor 协议错误码(`common.ErrCode`)

共 26 项。

| 值 | 名称 | 段位 | 说明 |
| --- | --- | --- | --- |
| 0 | `ECSuccess` | 通用 | 成功. |
| 1 | `ECInternalError` | 通用 | 内部错误. |
| 2 | `ECInvalidPacket` | 通用 | 无效的数据包. |
| 3 | `ECInvalidToken` | 通用 | 无效的令牌. |
| 4 | `ECLoginTimeout` | 通用 | 登陆超时. |
| 5 | `ECProtocolVersionMismatch` | 通用 | 协议版本不匹配. |
| 6 | `ECInvalidParam` | 通用 | 参数非法. |
| 1000 | `ECItemNotEnough` | 道具 | 道具数量不足. |
| 1001 | `ECItemNotExists` | 道具 | 道具不存在. |
| 2000 | `ECChatRoomNotExists` | 聊天 | 聊天室不存在. |
| 2001 | `ECChatRoomMemberIsSelf` | 聊天 | 成员是自己. |
| 2002 | `ECChatRoomMemberEmpty` | 聊天 | 成员列表为空. |
| 2003 | `ECChatRoomMemberDuplicate` | 聊天 | 成员重复. |
| 2004 | `ECChatRoomMemberNotInRoom` | 聊天 | 成员不在聊天室. |
| 2005 | `ECChatRoomCreateFailed` | 聊天 | 创建聊天室失败. |
| 2006 | `ECChatRoomMemberAlreadyInRoom` | 聊天 | 成员已在聊天室. |
| 2007 | `ECChatRoomCantLeave` | 聊天 | 不能退出聊天室. |
| 2008 | `ECChatRoomMemberIsOwner` | 聊天 | 成员是群主. |
| 2009 | `ECChatRoomInviteTargetEmpty` | 聊天 | 邀请目标为空. |
| 2010 | `ECChatRoomInviteTargetDuplicate` | 聊天 | 邀请目标重复. |
| 2011 | `ECChatRoomNoPriviledge` | 聊天 | 没有权限. |
| 2012 | `ECChatRoomTypeCantInvite` | 聊天 | 聊天室类型不能邀请. |
| 2013 | `ECChatRoomMemberCountExceed` | 聊天 | 成员数量超过最大限制. |
| 2014 | `ECChatRoomTypeInvalid` | 聊天 | 聊天室类型无效. |
| 2015 | `ECChatContentTooLong` | 聊天 | 聊天内容过长. |
| 2016 | `ECChatTooFrequent` | 聊天 | 聊天发言过于频繁. |

## 4. HTTP 服务错误码

### 4.1 login

来源: `app/login/internal/base/errs/errcode.go`, 共 8 项。

| 值 | 名称 | 说明 | 消息 |
| --- | --- | --- | --- |
| 0 | `ErrCodeOK` | OK | OK |
| 1 | `ErrCodeInternalError` | 服务器内部错误 | internal error |
| 2 | `ErrCodeAuthFailed` | 鉴权失败 | auth failed |
| 3 | `ErrCodeServerUnavailable` | 服务器不可用 | server unavailable |
| 4 | `ErrCodeCharacterCountLimited` | 角色数量达到上限 | character count limited |
| 5 | `ErrCodeServerCharacterCountLimited` | 服务器角色数量达到上限 | server character count limited |
| 6 | `ErrCodeCharacterNotExist` | 角色不存在 | character not exist |
| 7 | `ErrCodeTooManyRequests` | 请求过于频繁 | too many requests |

### 4.2 platform

来源: `app/platform/internal/base/errs/errcode.go`, 共 3 项。

| 值 | 名称 | 说明 | 消息 |
| --- | --- | --- | --- |
| 0 | `ErrCodeOK` | OK | OK |
| 1 | `ErrCodeInternalError` | 服务器内部错误 | internal error |
| 2 | `ErrCodeTooManyRequests` | 请求过于频繁 | too many requests |

## 5. 门禁机制

- `make protos` 在刷新协议与 PID 锁的同时重新生成本文件; CI `gen-drift` 校验生成物无漂移。
- `make check-errcode`(CI 同名步骤)校验: Actor 协议值唯一且落段位、HTTP 服务内值唯一、`const` 与映射一致。

## 6. 本地命令

```bash
# 校验错误码登记
make check-errcode

# 重新生成本文件(随 make protos 自动执行)
make gen-errcode
```
