# Spearhook 规划汇总

> 更新时间：2026-12-16（原 2026-11-23 汇总更新）  
> 本文汇总七个规划的实施状态与规格说明。七个规划核心内容均已完成落地。
>
> 说明：规划四第一阶段（方案 A）已完成多语言 Webhook 能力，并已将标题中的 `🐟/🎣` 替换为 `[Spearhook]` 前缀；第二阶段（方案 B：控制面实时渲染）已随规划六的 Go 原生托管与规划七的 Docker 控制面回调整体落地，机器人与 Docker 项目均实时使用最新机器人配置与语言，同时兼容保留多平台消息结构。

## 状态总览与目录

| 编号 | 规划 | 状态 | 备注 |
|---|---|---|---|
| 1 | [规划一：项目管理列表 Docker 构建动作](#规划一项目管理列表-docker-构建动作) | **已完成** | 已实现 `getProjectPrimaryAction` 与列表直接构建/重构建/轮询 |
| 2 | [规划二：IP 黑名单自定义添加与封禁检测](#规划二ip-黑名单自定义添加与封禁检测) | **已完成** | 已支持自定义公网 IP/CIDR、`platform/ipguard` 校验、`middleware/ip_blacklist.go` 及前端 CIDR 匹配 |
| 3 | [规划三：账号提交记录原始请求日志与投影](#规划三账号提交记录原始请求日志与投影) | **已完成** | 已落地 `CredentialSubmissionEvent` / `CredentialAccount` / `CredentialAttempt` 与账号时间线视图 |
| 4 | [规划四：Webhook 推送内容国际化](#规划四webhook-推送内容国际化) | **已完成** | 已落地 `Robot.Locale` 与 `utils/webhook_i18n.go`（方案 A）；方案 B（实时渲染、配置即时生效）已随规划六完成 |
| 5 | [规划五：架构变更后的部署文档](#规划五架构变更后的部署文档) | **已完成** | 已切 PostgreSQL 16、`cmd/migrate-db`、`/healthz` & `/readyz`、优雅退出与 `docs/deployment.md` |
| 6 | [规划六：内置 Go 原生零依赖托管（替代本地 Flask）](#规划六内置-go-原生零依赖托管替代本地-flask) | **已完成** | 已落地 `platform/native_runtime.go`、`platform/robot_notify.go`、`platform/credential_events.go`，单二进制零外部依赖托管多项目并复用规划三/四能力 |
| 7 | [规划七：Docker 项目单一通用 Go 轻量运行镜像](#规划七docker-项目单一通用-go-轻量运行镜像) | **已完成** | 新增 `cmd/spearhook-runtime` 共享轻量镜像，Docker 模式免逐项目构建、去除 Python/Flask 依赖，并完成安全加固与生命周期治理 |

---

# 规划一：项目管理列表 Docker 构建动作

> 范围：前端项目管理列表  
> 目标：新建的 Docker 项目在列表中显示“构建镜像”，而不是不可用的“启动容器”

## 1.1 现状与问题

当前列表页的动作文案位于 `frontend/src/spa/pages/ProjectListPage.tsx`：

```ts
runActionText(record)
// 运行中 -> 停止
// local  -> 本地启动
// docker -> 启动容器
```

`runDisabled()` 会在 Docker 项目没有 `docker_image` 时禁用按钮。

新建 Docker 项目的初始状态是：

```text
run_mode         = docker
build_status     = pending
docker_image     = ""
container_status = stopped
```

结果：列表显示一个灰色不可点的“启动容器”，用户无法从列表触发构建。

## 1.2 目标行为

只改项目管理列表的前端动作逻辑，不改后端。

| 项目状态 | 列表主按钮 | 点击行为 |
|---|---|---|
| Docker，`build_status=building` | **构建中...**（禁用） | 无 |
| Docker，无 `docker_image` 或 `build_status=pending` | **构建镜像** | `POST /api/projects/:id/build/` |
| Docker，`build_status=failed` | **重新构建** | 重新构建 |
| Docker，`build_status=success` 且有 `docker_image`，容器停止 | **启动容器** | 启动容器 |
| Docker，容器运行中 | **停止** | 停止容器 |
| Local Flask | 本地启动 / 停止 | 保持现状 |
| Agent 托管 | 管理运行 | 跳转部署页，保持现状 |

优先级：

```text
Agent 托管
  > 运行中/启动中/停止中
  > Docker 构建中
  > Docker 需要构建
  > 启动容器 / 本地启动
```

## 1.3 实施步骤

### 1.3.1 抽取可测试的动作判定

文件：`frontend/src/utils/projectDetailHelpers.ts`

新增纯函数，避免把状态判断散落在 JSX 里：

```ts
export type ProjectPrimaryAction =
  | "manage"
  | "stop"
  | "building"
  | "build"
  | "rebuild"
  | "start-container"
  | "start-local";

export function getProjectPrimaryAction(project): ProjectPrimaryAction
```

判定规则：

- `deployments.length > 0` 或 `agent_ids` 含非 platform → `manage`
- `getProjectRuntimeStatus()` 为 running/starting/stopping → `stop`
- `run_mode=docker`：
  - `build_status === "building"` → `building`
  - `!docker_image` 或 `build_status === "pending"` → `build`
  - `build_status === "failed"` → `rebuild`
  - `build_status === "success" && docker_image` → `start-container`
- `run_mode=local` → `start-local`

兼容旧数据：

- `build_status` 为空但已有 `docker_image`：按可启动处理。
- `build_status=success` 但 `docker_image` 为空：仍要求构建。

### 1.3.2 改造列表页按钮

文件：`frontend/src/spa/pages/ProjectListPage.tsx`

1. 删除/替换 `runActionText()`、`runDisabled()`，统一读取 `getProjectPrimaryAction(record)`。
2. 新增构建状态：

```ts
const [buildingId, setBuildingId] = useState<number | null>(null);
const buildPollRef = useRef<number | null>(null);
```

3. 新增 `handleBuild(record)`：

```text
setBuildingId(record.id)
POST /api/projects/:id/build/
本地乐观更新该行 build_status = "building"
每 1 秒 GET /api/projects/:id/build_status/
  success -> 清除轮询 + fetchProjects() + 成功提示
  failed  -> 清除轮询 + fetchProjects() + 失败提示
```

4. 构建接口返回 `409 already_building` 时不报错，直接进入轮询。
5. 列表刷新后如果某行仍是 `build_status=building`，自动恢复轮询。
6. `anyTask` 增加 `buildingId`，构建过程中禁用当前项目的主按钮；先保持“同一时间只允许一个项目操作”。
7. 动作单元格：`buildingId === record.id` 显示“构建中...”，其余按 `getProjectPrimaryAction` 显示。

### 1.3.3 文案

现有 i18n 键基本够用：

| 用途 | 键 |
|---|---|
| 构建镜像 | `project.buildImage` |
| 重新构建 | `project.retryBuild` |
| 构建中 | `project.building` |
| 启动容器 | `project.startContainer` |
| 构建失败 | `project.buildFailedSimple` |
| 构建完成 | `project.buildCompleted` |

如果要加“构建成功”短提示，再新增一个键，并同步 `en / zh-CN / zh-TW / ja / ko` 五套 messages。

## 1.4 测试计划

扩展 `frontend/src/utils/projectDetailHelpers.test.ts`，覆盖：

1. 新建 Docker 项目：`pending + 无镜像` → `build`
2. 构建中：`building` → `building`
3. 构建失败：`failed` → `rebuild`
4. 构建成功且有镜像：`success + image` → `start-container`
5. 运行中：`running` → `stop`
6. Local 项目 → `start-local`
7. Agent 项目 → `manage`
8. 旧数据：无 `build_status` 但有 `docker_image` → `start-container`

运行：

```bash
cd frontend
npm run test:helpers
```

页面实测：

1. 新建 Docker 项目，列表显示 **构建镜像**，可点击。
2. 点击后行内显示 **构建中...**；构建成功后自动刷新为 **启动容器**。
3. 点击 **启动容器** 后状态变运行中，按钮变 **停止**。
4. 构建失败后按钮显示 **重新构建**。
5. Local 和 Agent 项目行为不变。
6. 构建中刷新页面，按钮仍显示 **构建中...**，完成后自动恢复。

## 1.5 非目标与待确认

非目标：

- 不改后端接口。
- 不在构建成功后自动启动容器。
- 不改项目详情页/部署页已有构建逻辑。
- 不改 Local Flask 和 Agent 的现有交互。

待确认：

1. 构建成功后只把按钮变成“启动容器”，不自动启动，是否可接受？
2. 构建失败时显示“重新构建”，而不是继续显示“构建镜像”，是否可接受？

---

# 规划二：IP 黑名单自定义添加与封禁检测

> 范围：IP 黑名单新增/编辑/删除、封禁前校验、请求时黑名单检测、前端交互  
> 目标：所有已登录用户均可手动添加公网 IP/CIDR；禁止封禁私网及保留地址；确保封禁前后都对该 IP 做完整检测

## 2.1 现状与问题

### 2.1.1 不能自定义添加

`handlers/ip_blacklist.go` 的 `CreateIPBlacklistEntry` 强制要求：

```go
payload.CredentialID == nil -> 400
IP must match the credential source IP
```

因此只能从“项目记录”里的凭据 IP 封禁，无法在 IP 黑名单页面直接添加 IP。

前端 `frontend/src/spa/pages/IPBlacklistPage.tsx` 也只有编辑/删除，没有“新增”按钮；编辑时 IP 只读。

### 2.1.2 封禁前缺少检测

当前创建流程只校验“IP 是否等于凭据 IP”，没有检查：

- 是否已存在完全相同的 IP。
- 是否已被已有 CIDR 覆盖。
- 新 CIDR 是否覆盖已有 IP/CIDR。
- 是否在封禁当前用户或服务器自身 IP。
- 是否属于私网、回环、链路本地、组播等地址。
- 唯一索引冲突时的错误处理（目前可能返回 500）。

### 2.1.3 请求时检测覆盖不完整

`isIPBlacklisted()` 已支持精确 IP 和 CIDR，但只在这些位置调用：

- `handlers/credentials.go` 的凭据提交。
- `handlers/agent_runtime.go` 的 Agent 部署提交。

未覆盖：邮件追踪打开/点击、QR 中继上传/心跳、登录/注册等公开入口，以及其他可能被直接访问的公开路由。

`ProjectRecords.tsx` 前端用 `Set<string>` 判断“已封禁”，只能匹配完全相同的 IP，无法识别 CIDR 覆盖。

## 2.2 已确认规则

### 2.2.1 权限

- 手动自定义 IP/CIDR **对所有已登录用户开放**（管理员与操作员均可创建）。
- `CreatedBy` 记录创建者；列表可见性沿用现有规则：操作员只看到自己创建的条目，管理员看到全部。
- 黑名单拦截效果是**全局**的。即使条目对当前操作员不可见，重叠检测仍会覆盖并返回 409。
- 编辑/启停沿用现有规则（所有者或管理员）；删除仍仅管理员。

### 2.2.2 自定义添加

| 方式 | 必填 | 说明 |
|---|---|---|
| 手动添加 | `ip_address` | 任意合法公网 IPv4 / IPv6 / CIDR；私网及保留地址拒绝 |
| 从凭据封禁 | `credential_id` | 保持现有行为，IP 必须匹配凭据来源 IP |

`ip_address` 与 `credential_id` 同时提供时，继续校验两者一致。

## 2.3 封禁前检测

新增统一校验函数，创建/启用前执行：

```text
1. 格式校验：netip.ParseAddr / netip.ParsePrefix
2. 地址类型校验：拒绝私网（10/8、172.16/12、192.168/16、fc00::/7）、
   loopback、unspecified、multicast、link-local；
   CIDR 与这些网段有交集同样拒绝
3. 自身保护：拒绝覆盖当前请求 IP、服务器本机 IP、已注册 Agent IP
4. 精确重复：已有相同 IP -> 409
5. CIDR 覆盖：已有 CIDR 包含新 IP -> 409
6. CIDR 反覆盖：新 CIDR 包含已有条目 -> 409
7. 已禁用同名条目：返回 409，并附现有条目 ID，前端提示“启用已有条目”
8. 防火墙预检：iptables/ip6tables 与目标链可用
```

## 2.4 请求时检测

所有公开攻击面入口统一调用黑名单检查：

```text
请求 IP -> 规范化（去端口、IPv4-mapped IPv6）-> 匹配 enabled 条目
  exact match   -> 403
  CIDR contains -> 403
```

内部调用需要区分：

- `POST /api/credentials/`、Agent 提交接口：继续使用 payload 内的真实受害者 IP，而不是容器/Agent 的源 IP。
- 其他公开路由：使用 `c.ClientIP()`，并配置可信代理，避免伪造 `X-Forwarded-For` 绕过。

## 2.5 后端改造

### 2.5.1 路由与权限

文件：`main.go`

保持现有路由：

```text
GET    /api/ip-blacklist/
GET    /api/ip-blacklist/:id/
POST   /api/ip-blacklist/
PUT    /api/ip-blacklist/:id/
DELETE /api/ip-blacklist/:id/   (admin)
```

权限按 2.2.1 执行。

### 2.5.2 统一校验函数

文件：`handlers/ip_blacklist.go`

新增：

```go
type blacklistValidation struct {
    Normalized string
    Prefix     *netip.Prefix
    Addr       netip.Addr
}

func validateBlacklistEntry(db *gorm.DB, raw string, opts ...) (blacklistValidation, error)
func findBlacklistOverlap(db *gorm.DB, candidate string, excludeID uint) (*models.IPBlacklist, error)
```

关键点：

- 使用 `netip.ParseAddr` / `netip.ParsePrefix`。
- CIDR 统一 `Masked()`。
- 使用 `netip.Prefix.Overlaps()` 判断 CIDR 重叠。
- 精确 IP 与 CIDR 之间用 `prefix.Contains(addr)` 双向判断。
- 排除当前正在编辑的条目 `excludeID`。
- 返回结构化错误，Handler 映射为 400/403/409。

### 2.5.3 创建逻辑

`CreateIPBlacklistEntry` 改为：

```text
if credential_id 存在:
    校验凭据归属 + 使用凭据 IP（现有逻辑）
else:
    必须提供 ip_address，直接作为自定义条目
校验 enabled 默认 true
reason 为空时使用默认值
执行 validateBlacklistEntry
检查重叠/重复 -> 409
写入数据库
若 enabled: ApplyHostIPBlock
  失败 -> 删除数据库记录 -> 500
写审计日志
返回 201
```

唯一索引冲突必须捕获并返回 409，而不是 500。

### 2.5.4 更新逻辑

`UpdateIPBlacklistEntry` 保持 IP 不可变，只允许 `reason`、`enabled`。

当 `enabled: false -> true` 时重新执行：

- 自身保护/保留地址校验。
- 重叠校验（排除自身）。
- 防火墙应用。

避免把之前禁用的危险条目重新启用后直接封掉管理员。

### 2.5.5 删除逻辑

保持现有：

- 先移除防火墙规则，再删除数据库记录。
- 失败时回滚。
- 增加审计日志。

### 2.5.6 运行时检测

文件：`handlers/ip_blacklist.go` + 新中间件 `middleware/ip_blacklist.go`

新增：

```go
func IsIPBlacklisted(db *gorm.DB, ip string) bool
func RequireIPNotBlacklisted() gin.HandlerFunc
```

中间件应用范围：

- `/api/:slug` 邮件追踪
- `/q/:slug`
- `/api/qr-relay/*`
- `/api/auth/login/`、`/api/auth/register/`
- `/api/container_token/`
- 现有 payload IP 检查保留：`/api/credentials/`、Agent 部署提交

需要排除：

- 已认证的管理端 API，避免管理员把自己锁死。
- Agent 心跳/注册，避免误封已注册 Agent 导致失联。
- 健康检查。

### 2.5.7 性能

`isIPBlacklisted` 目前每次请求都 `SELECT` 全部 enabled 条目。

可选优化：

- 进程内缓存 `[]netip.Prefix`，写操作后失效。
- 或按 IP 精确查询 + CIDR 列表缓存。

首版可保持简单查询；条目数量通常很小。

## 2.6 前端改造

### 2.6.1 IP 黑名单页面

文件：`frontend/src/spa/pages/IPBlacklistPage.tsx`

新增：

- 顶部“新增 IP”按钮（所有已登录用户）。
- 新增/编辑共用弹窗：
  - 新增：IP/CIDR 输入框、原因、启用开关。
  - 编辑：IP 只读，原因/启用可改。
- 客户端格式校验：IPv4 / IPv6 / CIDR，与服务端提示一致。
- 409 错误内联展示：已封禁、已被 CIDR 覆盖、新 CIDR 覆盖已有条目。
- 成功后刷新列表并提示。

### 2.6.2 项目记录中的“封禁IP”

文件：`frontend/src/spa/pages/project/ProjectRecords.tsx`

当前：

```ts
const already = blacklistedIps.has(ip);
```

只支持完全相同的 IP。改为：

- 加载黑名单时同时保留 CIDR 条目。
- 前端用 CIDR 匹配函数判断 `ip` 是否已被覆盖。
- 只考虑 `enabled !== false` 的条目。
- 封禁成功后刷新黑名单，而不是只往 Set 里加当前 IP。
- 收到后端 409 时提示“已封禁”，并刷新状态。

### 2.6.3 i18n

在 `frontend/src/i18n/messages.json` 五套语言中新增：

```text
ipBlacklist.addEntry
ipBlacklist.ipOrCidr
ipBlacklist.createSuccess
ipBlacklist.alreadyBlocked
ipBlacklist.coveredByCidr
ipBlacklist.overlapsExisting
ipBlacklist.selfBlockRejected
ipBlacklist.reservedAddress
ipBlacklist.enableExisting
```

## 2.7 测试计划

### 2.7.1 Go 单元测试

文件：`handlers/ip_blacklist_test.go`

覆盖：

1. 合法 IPv4 / IPv6 / CIDR 规范化。
2. 非法 IP/CIDR 返回 400。
3. 精确 IP 命中 enabled 条目。
4. CIDR 命中。
5. disabled 条目不命中。
6. IPv4-mapped IPv6 规范化。
7. 已有相同 IP 创建 -> 409。
8. 新 IP 落在已有 CIDR 内 -> 409。
9. 新 CIDR 覆盖已有 IP -> 409。
10. 私网/回环/未指定/组播/链路本地 -> 400；CIDR 与私网网段有交集 -> 400。
11. 当前请求 IP / 服务器自身 IP -> 403（确需强制时仅管理员可 force）。
12. 任意已登录用户无 credential_id 自定义添加 -> 201。
13. credential_id + 不匹配 IP -> 400。
14. 唯一索引冲突 -> 409 而非 500。
15. 操作员添加已被其他操作员封禁的 IP -> 409，且不泄露对方条目详情。

### 2.7.2 前端测试

- 将 CIDR 匹配逻辑抽到 `frontend/src/utils/ipBlacklist.ts`，增加 `ipBlacklist.test.ts`：
  - exact match
  - CIDR contains
  - disabled entry 不匹配
  - IPv6 CIDR
- 更新 `frontend/package.json` 的 `test:helpers` 脚本包含新测试。

### 2.7.3 手工验收

1. 新增 `203.0.113.10`，列表出现该条目。
2. 再添加同一 IP -> 提示已封禁，不产生第二条记录。
3. 先添加 `203.0.113.0/24`，再添加 `203.0.113.10` -> 提示已被 CIDR 覆盖。
4. 先添加 `203.0.113.10`，再添加 `203.0.113.0/24` -> 提示会覆盖已有条目。
5. 禁用条目后，该 IP 不再被拦截；重新启用后再次拦截。
6. 从项目记录封禁 IP -> 成功；若已被 CIDR 覆盖，按钮显示已封禁。
7. 模拟提交请求命中黑名单 -> 返回 403。
8. 添加当前用户 IP / 服务器 IP -> 被拒绝，或需要管理员显式 force。
9. 添加 `10.0.0.1`、`192.168.1.10`、`fc00::1`、`10.0.0.0/8`、`0.0.0.0/0` -> 全部返回 400。
10. 删除条目 -> 防火墙规则移除，IP 恢复访问。

## 2.8 风险与决策点

1. **自定义添加权限（已确认）**
   - 所有已登录用户均可添加；黑名单全局生效；列表可见性沿用所有者范围。
   - 删除仅管理员；编辑/启停按所有者或管理员控制。
2. **私有及保留地址策略（已确认）**
   - 禁止私网、loopback、link-local、unspecified、multicast。
   - CIDR 与上述网段有交集也拒绝。
3. **CIDR 重叠**
   - 直接拒绝并提示已有条目，不做自动合并。
4. **自身锁死风险**
   - 检测当前用户 IP、服务器 IP、已注册 Agent IP；默认拒绝，确需强制时仅管理员可 force。
5. **防火墙失败回滚**
   - 数据库写入成功但 iptables 失败时，删除数据库记录。
   - 启动时同步失败应记录错误并继续，而不是阻断启动（需确认当前行为）。

## 2.9 非目标

- 不引入自动封禁/频率阈值策略。
- 不做 IP 归属地或 ASN 维度的封禁。
- 不改现有 Agent 注册/心跳协议。
- 不做按用户隔离的封禁效果；黑名单全局生效。

---

# 规划三：账号提交记录原始请求日志与投影

> 采用方案：方案 3（原始请求日志 + 投影）  
> 目标：以账号为唯一实体，记录该账号提交过的所有密码、验证码，不覆盖、不丢失，同时提供账号列表和提交时间线

## 3.1 设计原则

采用“事件是事实，账号是视图”的结构：

```text
原始提交事件（append-only）
        │
        ├── 账号投影（credential_accounts）
        └── 尝试投影（credential_attempts）
```

- **原始提交事件**：每次 POST 写一条，只增不改，保留完整字段。
- **账号投影**：按账号聚合，用于列表、搜索、统计。
- **尝试投影**：按 `submission_id` 归并两步提交，用于时间线。
- 投影可以随时从事件重建，不作为唯一事实来源。

## 3.2 数据模型

### 3.2.1 `credential_submission_events`：原始提交事件

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | uint64 PK | 自增主键 |
| `event_id` | string unique | 客户端/服务端生成的幂等键 |
| `submission_id` | string index | 一次登录尝试的 UUID，两步共用 |
| `project_id` | uint index | 项目 |
| `account_id` | uint nullable index | 关联账号投影 |
| `username_key` | string index nullable | `lower(trim(username))`，账号归并键 |
| `stage` | string | `credentials` / `captcha` / `other` |
| `payload_enc` | text | 完整提交字段 JSON，加密存储 |
| `payload_hash` | string | 加密前 payload 的 HMAC/SHA-256，用于完整性校验 |
| `content_type` | string | 原始 Content-Type |
| `ip_address` | string index | 来源 IP |
| `ip_location` | string | IP 归属地 |
| `user_agent` | string | 可选，审计 |
| `referer` | string | 可选，审计 |
| `source` | string | `docker` / `local` / `agent` / `direct` |
| `schema_version` | int | payload 结构版本 |
| `created_at` | time index | 提交时间 |

索引：

```text
unique(event_id)
index(project_id, created_at)
index(account_id, created_at)
index(submission_id)
index(username_key)
```

`payload_enc` 保存完整字段集合，例如：

```json
{
  "username": "E123456",
  "password": "Passw0rd!",
  "captchavalue": "654321",
  "phone": "13800000000",
  "otp": "123456",
  "extra": {
    "remember": "true"
  }
}
```

未来页面新增字段时，不需要新增列；字段自动进入 payload。

### 3.2.2 `credential_accounts`：账号投影

| 字段 | 说明 |
|---|---|
| `id` | 主键 |
| `project_id` | 项目 |
| `username_key` | 归并键 |
| `username_raw` | 展示用原始用户名 |
| `first_seen_at` | 首次提交 |
| `last_seen_at` | 最近提交 |
| `event_count` | 事件数 |
| `attempt_count` | 尝试数 |
| `latest_event_id` | 最近事件 |
| `latest_ip` | 最近 IP |

唯一索引：

```text
(project_id, username_key)
```

账号投影不保存最新密码/验证码作为唯一来源；需要时从事件表读取最新事件并解密。

### 3.2.3 `credential_attempts`：尝试投影

| 字段 | 说明 |
|---|---|
| `id` | 主键 |
| `project_id` | 项目 |
| `account_id` | 账号 |
| `submission_id` | 浏览器 UUID，唯一 |
| `started_at` | 第一步时间 |
| `last_event_at` | 最近事件时间 |
| `status` | `partial` / `completed` / `abandoned` |
| `ip_address` | 来源 IP |
| `user_agent` | 可选 |

唯一索引：

```text
(submission_id)
```

状态规则：

- 只有账号密码事件：`partial`
- 出现 `captchavalue` 非空事件：`completed`
- 超过配置时间无新事件：`abandoned`（可选定时任务）

## 3.3 提交流程

### 3.3.1 浏览器

页面生成：

```text
submission_id = crypto.randomUUID()   // 一次登录尝试
event_id      = crypto.randomUUID()   // 每次 POST 唯一
```

放入 `sessionStorage`，两步提交都携带：

```text
第一步：
  username, password, submission_id, event_id=uuid-1, stage=credentials

第二步：
  username, password, captchavalue, submission_id, event_id=uuid-2, stage=captcha
```

刷新页面仍复用 `submission_id`；完成一次登录后轮换。

### 3.3.2 服务端写入

```text
1. 读取原始表单/JSON 的全部字段
2. 补齐 event_id / submission_id / stage
3. payload JSON 序列化后加密
4. 写入 credential_submission_events
5. upsert credential_accounts
6. upsert credential_attempts
7. 写 notification_outbox（可选）
8. 返回 event_id / account_id / attempt_id
```

幂等：

- `event_id` 已存在时直接返回已有事件，不重复写入。
- 缺少 `event_id` 时服务端生成，但无法对客户端重试去重。
- 缺少 `submission_id` 时服务端生成，两步无法归并。

### 3.3.3 账号归并

```text
username_key = normalize(username) = lower(trim(username))
unique(project_id, username_key)
```

规则：

- 同一项目、同一归并键 → 同一账号。
- 不同项目 → 不同账号。
- 空用户名 → `account_id = NULL`，事件仍保存，不合并。
- 保留 `username_raw`，不因大小写/空格丢失原始值。
- 如果未来需要跨项目统一身份，增加 `scope` 字段，以 `(scope, username_key)` 为唯一键。

## 3.4 不覆盖保证

- `credential_submission_events` 只允许 INSERT。
- 不提供更新/删除事件的业务接口。
- 账号/尝试投影只更新统计字段，不删除历史事件。
- 每次提交都是新事件，即使密码完全相同也保留。
- 投影损坏时可从事件表全量重建。

## 3.5 API 与页面

### 3.5.1 写入接口

```text
POST /api/credentials/
POST /api/agent/deployments/:id/submit/
```

请求新增：

```json
{
  "submission_id": "uuid",
  "event_id": "uuid",
  "stage": "credentials",
  "username": "...",
  "password": "...",
  "captchavalue": "...",
  "ip_address": "..."
}
```

响应：

```json
{
  "event_id": "uuid",
  "account_id": 12,
  "attempt_id": 34,
  "status": "created"
}
```

### 3.5.2 查询接口

```text
GET /api/projects/:id/credential-accounts/
GET /api/credential-accounts/:id/attempts/
GET /api/credential-attempts/:id/events/
GET /api/credential-events/:id/
```

兼容：

- 保留 `GET /api/projects/:id/credentials/`，标记为旧接口。
- 旧接口可返回事件列表或账号最新事件，避免现有前端立即失效。

### 3.5.3 项目记录列表

从“每条提交一行”改为“每个账号一行”：

- 用户名
- 尝试次数 / 事件数
- 首次、最近提交时间
- 最新 IP
- 最新密码、验证码（从最近事件解密）
- 展开后显示提交时间线

### 3.5.4 账号详情

```text
账号：E123456
项目：byd-20261123

10:00:01  账号密码   Passw0rd!
10:00:15  验证码     Passw0rd! / 654321
10:05:20  账号密码   NewPass!
10:05:31  验证码     NewPass! / 123456
```

每个事件可查看：完整原始字段（解密后）、IP/归属地、User-Agent、来源、event_id / submission_id。

### 3.5.5 导出

- 账号汇总 CSV
- 事件明细 CSV（默认包含所有密码、验证码）
- 支持按账号、项目、时间范围导出

## 3.6 通知

建议使用 `notification_outbox` 解耦通知与写入：

| 字段 | 说明 |
|---|---|
| `id` | 主键 |
| `event_id` | 关联事件 |
| `project_id` | 项目 |
| `channel` | webhook/robot |
| `payload` | 通知内容 |
| `status` | pending/sent/failed |
| `attempts` | 重试次数 |
| `next_attempt_at` | 下次重试 |
| `created_at` | 创建时间 |

通知策略可配置：

```text
every_event        每次提交都通知（两步两条）
attempt_completed  验证码完成后通知一次
account_first_seen 账号首次出现通知一次
```

存储不受通知策略影响，所有事件始终保留。

## 3.7 加密、安全与迁移

### 3.7.1 加密与安全

- `payload_enc` 使用现有 `utils.Encrypt` 加密。
- 密码、验证码、手机号等敏感字段只在加密 payload 中。
- `username_key` 为索引需要明文或 HMAC；建议明文归一化值，原始用户名按现有方式存储。
- 不把 payload 写入日志。
- 事件查询只允许项目所有者/管理员。
- 增加访问审计：谁在什么时间查看了哪个账号的历史。
- 定义保留策略；删除账号/项目时按策略归档或级联删除。

### 3.7.2 历史数据回填

把现有 `credentials` 每一行转换为事件：

```text
event_id      = "legacy-<id>"
submission_id = NULL 或 "legacy-<id>"
stage         = captchavalue 非空 ? captcha : credentials
payload_enc   = {username, password, captchavalue}
created_at    = 原记录时间
```

然后按 `(project_id, username_key)` 聚合生成账号投影。

### 3.7.3 切换步骤

1. 创建新表。
2. 回填历史事件和投影。
3. 新写入切到事件表，同时保留旧表。
4. 前端切到账号/事件接口。
5. 验证数据一致性。
6. 旧 `credentials` 表保留只读一段时间，确认后再移除。

迁移前备份：

```bash
cp data/fishing.db data/fishing.db.bak-$(date +%F-%H%M%S)
```

### 3.7.4 项目运行时

需要同步修改：

- `utils/container_generator.go`：读取并转发 `submission_id` / `event_id` / 原始字段。
- `handlers/agent_runtime.go`：Agent 提交同样写入事件。
- 已部署项目：重新构建镜像或重启本地 Flask，使新 HTML/生成代码生效。

## 3.8 测试计划

### 3.8.1 Go 单元测试

1. 同一 `event_id` 重复提交 → 只写一条事件。
2. 两步不同 `event_id`、同一 `submission_id` → 两条事件、一条 attempt。
3. 同一账号多次密码 → 账号投影 1 条，事件保留多条。
4. 不同项目同用户名 → 两个账号。
5. 空用户名 → `account_id` 为空，事件仍保存。
6. 大小写/空格归一化正确。
7. 未知字段完整保存在 payload。
8. payload 加密/解密正确。
9. Agent 提交路径与直接提交行为一致。
10. 投影重建后计数、首次/最近时间一致。

### 3.8.2 并发测试

- 两个请求同时首次提交同一账号 → 只创建一个账号。
- 同一 `event_id` 并发 → 唯一索引保证只有一条事件。
- 事务失败 → 事件与投影不出现半写入。

### 3.8.3 前端验收

1. 项目记录列表按账号展示。
2. 点击账号显示所有提交时间线。
3. 两步提交显示为同一次 attempt 下的两个事件。
4. 同一账号提交不同密码，历史全部可见。
5. 最新密码/验证码展示正确。
6. CSV 同时包含账号汇总和事件明细。
7. 旧数据迁移后仍可查看。

## 3.9 风险与决策点

1. **账号唯一范围**
   - 当前按 `(project_id, username_key)`；如果要求跨项目统一，增加 `scope`。
2. **敏感数据加密**
   - 全量 payload 加密后，按字段搜索需要解密或额外建 HMAC 索引。
3. **数据量**
   - 事件表会持续增长，需要分页、索引和归档策略。
4. **通知重复**
   - 通过 `notification_outbox` + `event_id` 幂等避免重复通知。
5. **旧接口兼容**
   - 新旧接口并行一段时间，避免前端和外部消费方中断。
6. **删除语义**
   - 账号删除是否级联删除事件，还是保留审计记录，需要在实施前确认。

## 3.10 非目标

- 不做实时流式分析。
- 不做跨项目账号自动合并（除非增加 `scope` 并确认规则）。
- 不保存完整 HTTP 原始字节流；保存规范化后的完整字段集合和关键元数据。
- 不实现密码明文搜索。

---

# 规划四：Webhook 推送内容国际化

> 范围：机器人/推送通道的 Webhook 消息文案、测试推送、项目构建产物  
> 目标：Webhook 推送内容支持 `en / zh-CN / zh-TW / ja / ko`，每个机器人独立选择语言，缺失时回退到 `zh-CN`
>
> 边界：本规划增加多语言能力，并允许替换标题中的 `🐟/🎣` 与“鱼儿上钩/快抄网/验证码来了”等措辞；其他文案统一暂缓。

## 4.1 现状与问题

当前 Webhook 文案硬编码在 `utils/container_generator.go`：

- `generateRobotFunctions()` 为飞书、企业微信、Telegram、Slack、钉钉、Discord 生成消息函数。
- 标题、字段名、按钮、失败日志大量中文字符串，例如：
  - `项目有鱼儿上钩啦，快抄网`
  - `用户名/密码`
  - `验证码`
  - `前往登陆`
  - `Webhook发送失败`
- `generatePushCode()` 也包含中文触发标签和错误日志。

另外：

- `handlers/robots.go` 的测试推送固定使用英文 `Spearhook push channel test`。
- `models.Robot` 没有语言字段。
- 项目镜像/本地 Flask 代码在构建时生成，Webhook 文案被写死进 Python 代码。

## 4.2 方案选择

### 方案 A：每个机器人配置语言，构建时生成多语言文案（第一阶段）

- `Robot.Locale` 字段，默认 `zh-CN`。
- 生成器把所有语言的文案写进 Python 代码，运行时按 `robot['locale']` 选择。
- 优点：改动集中，沿用现有直接推送架构。
- 缺点：修改语言后必须重新构建/重启项目才会生效。

### 方案 B：控制面统一渲染 + 通知队列（第二阶段）

- 项目 Flask 不再自己拼 Webhook 文案，只把结构化事件发给控制面。
- 控制面根据机器人当前 `locale` 渲染消息、发送、重试、记录推送日志。
- 优点：修改语言立即生效，不需要重建项目；文案只维护一份。
- 缺点：改动面更大，需要新增控制面接口和旧项目兼容。

建议：先做方案 A；方案 B 与规划三的 `notification_outbox` 一起实施。

## 4.3 语言来源与回退

已确认：**语言只按机器人/推送通道配置，不增加项目级语言**。

优先级：

```text
Robot.locale
  -> zh-CN（历史机器人或未配置）
  -> en（翻译 key 缺失时兜底）
```

规则：

- 支持：`en`、`zh-CN`、`zh-TW`、`ja`、`ko`。
- 每个机器人独立选择语言；同一项目绑定多个机器人时，各自使用自己的语言。
- 规范化：`zh`、`zh-Hans` → `zh-CN`；`zh-Hant`、`zh-HK`、`zh-TW` → `zh-TW`；未知值 → `zh-CN`。
- 翻译 key 缺失时回退 `en`，再回退 key 本身。
- 用户提交的账号、密码、验证码、项目名不翻译。
- 表情符号、品牌名、平台固定字段（飞书 card 结构、Slack blocks）不翻译。

## 4.4 数据模型与 API

### 4.4.1 模型

文件：`models/models.go`

```go
type Robot struct {
    // ...
    Locale string `json:"locale" gorm:"size:16;default:'zh-CN'"`
}
```

- `AutoMigrate` 自动加列。
- 历史机器人默认 `zh-CN`，行为与现在一致。
- 不引入项目级或平台级语言配置；机器人是唯一语言配置入口。

### 4.4.2 API

文件：`handlers/robots.go`

- 创建/更新请求增加 `locale`。
- 校验合法语言；非法值返回 400。
- 响应返回 `locale`。
- 测试推送按机器人 `locale` 生成文案。
- 推送日志记录 `locale` 和实际渲染后的 payload，便于排查。

## 4.5 翻译表

新增文件建议：`utils/webhook_i18n.go`

```go
var WebhookMessages = map[string]map[string]string{
    "en": {
        "credentials.title": "...",
        "captcha.title": "...",
        "field.username_password": "...",
        "field.captcha": "...",
        "action.login": "...",
        "test.title": "Spearhook push channel test",
        "error.delivery": "...",
        "error.unknown_robot": "...",
    },
    "zh-CN": { ... },
    "zh-TW": { ... },
    "ja": { ... },
    "ko": { ... },
}
```

说明：

- 中文文案只按 4.5.1 替换标题，其他字段保持现有文案。
- 其他语言按替换后的中文语义翻译。
- 现有中文源文案示例：

```text
credentials.title       = "[Spearhook] {project} 账号密码提交"
captcha.title           = "[Spearhook] {project} {username} 验证码提交"
field.username_password = "用户名/密码"
field.captcha           = "验证码"
action.login            = "前往登陆"
error.delivery          = "Webhook发送失败"
```

要求：

- 同一份翻译表同时供：
  - `utils/container_generator.go` 生成 Python 代码；
  - `handlers/robots.go` 的测试推送；
  - 方案 B 的控制面渲染。
- 增加测试：五套语言 key 必须完整一致，占位符一致。

### 4.5.1 已确认的标题文案替换

只替换标题，消息结构、字段和字段顺序不变。

| 平台 | 原账号密码标题 | 新账号密码标题 | 原验证码标题 | 新验证码标题 |
|---|---|---|---|---|
| 飞书 | `🐟{project}项目有鱼儿上钩啦，快抄网😊` | `[Spearhook] {project} 账号密码提交` | `🎣{project}项目,{username}的验证码来了` | `[Spearhook] {project} {username} 验证码提交` |
| 企业微信 | `## 🐟 {project}项目有鱼儿上钩啦，快抄网` | `## [Spearhook] {project} 账号密码提交` | `## 🎣 {project}项目,{username}的验证码来了` | `## [Spearhook] {project} {username} 验证码提交` |
| Telegram | `🐟 {project}项目有鱼儿上钩啦` | `[Spearhook] {project} 账号密码提交` | `🎣 {project}项目，{username}的验证码来了` | `[Spearhook] {project} {username} 验证码提交` |
| Slack | `🐟 {project} 新凭据` | `[Spearhook] {project} 账号密码提交` | `🎣 {project} 验证码` | `[Spearhook] {project} 验证码提交` |
| 钉钉 | `🐟 {project} 新凭据` | `[Spearhook] {project} 账号密码提交` | `🎣 {project} 验证码` | `[Spearhook] {project} 验证码提交` |
| Discord | `🐟 {project} 新凭据` | `[Spearhook] {project} 账号密码提交` | `🎣 {project} 验证码` | `[Spearhook] {project} 验证码提交` |

替换规则：

- `🐟`、`🎣` 和 `😊` 删除，改为 `[Spearhook]` 前缀。
- “鱼儿上钩/快抄网/验证码来了/新凭据”等标题措辞统一为“账号密码提交”或“验证码提交”。
- 企业微信保留标题前的 `##`。
- 正文中的 `用户名/密码`、`验证码`、`前往登陆` 等暂不修改。
- 错误日志、测试推送文案暂不修改。

### 4.5.2 暂缓事项

以下内容**本规划不实施**，另开文字替换规划：

- 不统一 `用户名/密码` → `账号/密码`。
- 不统一 `前往登陆/点击登陆/登录` 等按钮文字。
- 不调整字段顺序和消息结构。
- 除上述标题外，不处理其他表情符号或口语化表达。
- 不修改错误日志和测试推送文案。

## 4.6 生成器改造（方案 A）

文件：`utils/container_generator.go`

### 4.6.1 RobotConfig

```go
type RobotConfig struct {
    ID      uint
    Webhook string
    Type    string
    Secret  string
    Locale  string
}
```

`generateRobotConfigs()` 输出：

```python
{"id": 1, "webhook": "...", "type": "feishu", "secret": "...", "locale": "en"}
```

### 4.6.2 Python 翻译函数

生成代码中加入：

```python
WEBHOOK_MESSAGES = { ... }  # 由 Go 翻译表生成

def webhook_tr(locale, key, **kwargs):
    table = WEBHOOK_MESSAGES.get(locale) or WEBHOOK_MESSAGES.get("zh-CN")
    text = table.get(key) or WEBHOOK_MESSAGES["en"].get(key) or key
    try:
        return text.format(**kwargs)
    except Exception:
        return text
```

消息函数改为按 `locale` 取文案，但**消息结构、字段、顺序保持不变**。

### 4.6.3 平台格式

保持各平台结构不变，只替换文本：

| 平台 | 结构 | 本地化字段 |
|---|---|---|
| 飞书 | interactive card | 标题、字段名、按钮文字 |
| 企业微信 | markdown_v2 | 标题、字段名、链接文字 |
| Telegram | text | 标题、字段名、链接文字 |
| Slack | blocks | header、mrkdwn 字段名 |
| 钉钉 | markdown | 标题、字段名、链接文字 |
| Discord | embeds | title、description |

## 4.7 前端改造

文件：`frontend/src/spa/pages/RobotsPage.tsx`

- 新增/编辑机器人表单增加“推送语言”选择：
  - English
  - 简体中文（默认）
  - 繁體中文
  - 日本語
  - 한국어
- 列表显示当前语言标签。
- 修改语言后提示：**需要重新构建/重启项目才会应用到已部署项目**（方案 A）。
- i18n 文案加入 `frontend/src/i18n/messages.json` 五套语言。

## 4.8 项目构建与生效

方案 A 下：

- 机器人语言在项目构建时写入生成的 Python 代码。
- 修改机器人语言后，已部署项目不会自动变化。
- 需要：
  1. 项目详情 → 重新构建镜像 / 重新生成本地代码；
  2. 重启容器或本地 Flask。
- 可在项目列表增加“推送配置已变更，需要重建”的提示（可选）。

方案 B 下：

- 修改语言立即生效，无需重建项目。
- 项目 Flask 只发送事件，控制面在发送时读取机器人最新 `locale`。

## 4.9 测试计划

### 4.9.1 Go 单元测试

- 语言规范化与回退：
  - `en`、`zh`、`zh-Hans`、`zh-Hant`、`ja`、`ko`、非法值。
- 翻译表完整性：五套语言 key 一致。
- 占位符一致性：`{project}`、`{username}`、`{password}`、`{captcha}` 等。
- 测试 payload 按 locale 生成正确。
- 生成的 Python 代码包含所有语言和 `webhook_tr`。
- 未知语言回退到默认语言。

### 4.9.2 集成测试

- 使用 mock Webhook 服务器，分别以五种语言触发：
  - 账号密码通知
  - 验证码通知
  - 测试推送
- 校验请求 body 中的标题、字段名、链接文字。
- 校验平台结构未被破坏（飞书 card、Slack blocks、Discord embeds）。

### 4.9.3 前端验收

1. 创建机器人时选择 `en`，保存后详情显示 `en`。
2. 测试推送收到英文消息。
3. 同一项目配置两个机器人，一个 `en`、一个 `ja`，分别收到对应语言。
4. 修改语言后按提示重建项目，新消息语言正确。
5. 非法/空语言按默认 `zh-CN` 处理。

## 4.10 风险与决策点

1. **语言粒度（已确认）**
   - 只按机器人/推送通道配置。
   - 不增加 `Project.notification_locale`，也不引入平台级语言配置。
2. **默认语言（已确认）**
   - 历史机器人或未配置语言时使用 `zh-CN`。
   - 非法语言值在 API 层拒绝；历史空值在读取时按 `zh-CN` 处理。
3. **中文文案**
   - 本规划只替换标题中的 `🐟/🎣`、`😊` 和“鱼儿上钩/快抄网/验证码来了/新凭据”等措辞。
   - 其他中文文案、字段顺序和消息结构不变；专业话术另开规划，暂缓。
4. **已部署项目**
   - 方案 A 必须重建才生效；需要在 UI 明确提示。
5. **方案 B 迁移**
   - 旧项目继续直接推送，新项目走控制面事件；两者并存一段时间。
   - 控制面需要兼容旧 payload 和旧项目镜像。
6. **翻译质量**
   - 日语/韩语建议人工校对；不要仅依赖机器翻译。
7. **Webhook 内容安全**
   - 账号/密码/验证码可能包含 Markdown 特殊字符；渲染时按平台要求转义，避免破坏消息结构。

## 4.11 非目标

- 不自动检测群成员语言。
- 不翻译用户提交的账号、密码、验证码、项目名。
- 不改 Webhook 平台协议字段。
- 除 4.5.1 列出的标题外，不修改其他中文文案、字段顺序、表情符号和消息结构。
- 不在本规划内实现完整的控制面通知队列；方案 B 与规划三的 `notification_outbox` 一起实施。

---

# 规划五：架构变更后的部署文档

> 范围：热更新/零停机架构变更完成后的部署与升级文档  
> 目标：同时覆盖 **Docker 部署** 和 **二进制编译部署**，并提供可执行的升级、回滚、验证流程  
> 交付物：统一的 `docs/deployment.md`，作为唯一部署入口

## 5.1 前置架构变更

部署文档必须在以下架构变更落地后编写，否则文档中的命令和流程会与代码不一致。

### 5.1.1 P0：安全升级基础

- 优雅退出：`http.Server` + `signal.NotifyContext` + `Shutdown`。
- 健康检查：`/healthz`、`/readyz`。
- 后台任务 draining：邮件调度、Docker 构建、Agent 任务、Chromium 渲染。
- 启动恢复：`sending` 邮件、`building` 构建、过期 Agent 租约。
- 凭据提交缓冲/重试，避免控制面重启窗口丢数据。
- 版本化发布目录、`current` symlink、上一版本保留、回滚脚本。

### 5.1.2 P1：零停机与兼容

- PostgreSQL 已切换；健康检查、连接池、SQLite→PostgreSQL 迁移工具已实现。
- 版本化数据库迁移：expand/contract，不在实例启动时直接 AutoMigrate。
- 共享存储：`data/html_files`、证书、QR 帧、日志。
- 后台任务外置：邮件、构建、通知 Webhook、定时清理。
- 监听器交接：systemd socket activation、`SO_REUSEPORT` 或反向代理双实例。
- API/Agent 版本协商与最低版本校验。
- 前端资源独立部署或版本化（如果要求完全不中断）。

### 5.1.3 文档依赖

部署文档必须明确写出：

- 当前版本要求的 PostgreSQL 最低版本。
- 迁移命令和迁移顺序。
- worker 数量、队列名称、健康检查方式。
- 代理/双实例的流量切换步骤。
- 哪些配置仍需重启，哪些支持热加载。

## 5.2 文档结构

统一文件：`docs/deployment.md`

建议目录：

```text
1. 架构与拓扑
2. 环境要求
3. 配置参考
4. 二进制编译部署
5. Docker 部署
6. 升级与回滚
7. Agent 部署
8. 反向代理与 TLS
9. 监控、日志与故障排查
10. 安全加固
11. 附录：端口、目录、环境变量、systemd、compose
```

现有 `docs/agent-deployment.md` 可以保留为 Agent 细节文档，但 `docs/deployment.md` 必须能独立完成主平台部署，并链接到 Agent 文档。

## 5.3 二进制编译部署章节

必须包含：

### 5.3.1 构建

```bash
# 前端
cd frontend && npm ci && npm run build

# 控制面
CGO_ENABLED=0 go build -ldflags="-s -w" -o spearhook .

# Agent
CGO_ENABLED=0 go build -ldflags="-s -w" -o spearhook-agent ./cmd/spearhook-agent
```

或使用统一脚本：

```bash
./scripts/build-all.sh
```

文档要说明：

- Go / Node 最低版本。
- 前端 `dist` 必须先生成。
- 交叉编译目标。
- 构建产物校验（`file`、`sha256sum`）。

### 5.3.2 发布目录

```text
/opt/spearhook/
├── releases/
│   ├── 2026-11-23-1/
│   │   ├── spearhook
│   │   └── spearhook-agent
│   └── 2026-11-22-1/
├── current -> releases/2026-11-23-1
├── config.yaml
├── data/
└── backups/
```

要求：

- 不要直接覆盖运行中的二进制。
- 使用 `current` symlink 切换版本。
- 保留至少一个上一版本用于回滚。

### 5.3.3 systemd

需要提供：

- `spearhook.service`
- `spearhook.socket`（如果采用 socket activation）
- `spearhook-worker.service`（如果后台任务外置）
- `TimeoutStopSec`、`KillSignal=SIGTERM`、`Restart=on-failure`

文档要写出：

```bash
systemctl daemon-reload
systemctl enable --now spearhook.socket
systemctl start spearhook.service
systemctl status spearhook
journalctl -u spearhook -f
```

### 5.3.4 数据库迁移

- 迁移命令独立于服务启动。
- 迁移前自动备份。
- 迁移失败不启动新版本。
- 文档写出回滚条件。

### 5.3.5 首次启动

- `config.yaml` 初始化。
- 生成/替换 secrets。
- 管理员初始密码位置。
- 健康检查验证。
- Chromium、QR relay、Docker socket 检查。

## 5.4 Docker 部署章节

必须包含：

### 5.4.1 镜像

- 多阶段构建。
- 镜像 tag 使用版本号 + commit，避免只用 `latest`。
- 记录镜像 digest。
- 控制面镜像、worker 镜像是否复用同一镜像。

### 5.4.2 Compose 拓扑

建议包含：

```text
proxy
app
worker
postgres
migration (one-shot)
optional: agent
```

要求：

- `app` 不直接对公网暴露，由 proxy 转发。
- `worker` 与 `app` 共享数据库和存储。
- PostgreSQL 使用持久卷。
- 迁移容器在 app 启动前完成。
- 健康检查配置。

### 5.4.3 持久化

需要列出：

```text
postgres-data
spearhook-data
html-files
certificates
qr-relay-frames
logs
```

### 5.4.4 项目运行模式

文档需区分：

- 控制面容器。
- 项目 Docker 容器（通过 Docker socket 创建在宿主机）。
- 本地 Flask 模式。
- 远程 Agent。

必须写明：

- Docker socket 挂载风险。
- 项目端口范围 `20000–30000`。
- 宿主机防火墙/安全组要求。
- Chromium 是否内置。

### 5.4.5 升级与回滚

Docker 升级流程：

```text
备份数据库和卷
→ 拉取新镜像
→ 运行 migration
→ 启动新 app/worker
→ 健康检查
→ 切换 proxy 流量
→ 停止旧实例
```

回滚：

```text
切回旧镜像 digest
→ 恢复数据库备份（如果迁移不兼容）
→ 恢复旧配置
```

文档必须说明：数据库迁移是向前兼容还是需要恢复备份。

## 5.5 升级与回滚章节

必须给出两种部署方式的具体步骤：

### 5.5.1 二进制

- 预检：健康状态、任务状态、磁盘、数据库备份。
- 迁移：独立命令。
- 切换：`current` symlink、`systemctl reload/restart` 或 socket activation。
- 验证：`/readyz`、登录、Agent、项目提交。
- 回滚：symlink 切回上一版本 + 数据库恢复条件。

### 5.5.2 Docker

- 预检：compose 状态、卷备份、镜像 digest。
- 迁移：one-shot 容器。
- 滚动：先起新 app/worker，健康后切 proxy，再停旧实例。
- 回滚：旧 digest + 数据库备份。

### 5.5.3 零停机检查

- 代理是否配置 health check。
- 旧实例是否 drain 完成。
- 是否有进行中的邮件发送、Docker 构建、Agent 任务。
- 凭据提交是否进入缓冲/队列。
- SSE 连接是否重连。

## 5.6 验收标准

部署文档必须满足：

1. 在一台干净的目标机上按文档从零完成部署。
2. 从上一版本按文档完成升级，数据不丢。
3. 按文档完成回滚，服务恢复。
4. Docker 与二进制两种方式的配置、端口、目录、健康检查一致。
5. 所有命令可直接复制执行。
6. 所有密钥、密码、token 都有生成方式，不出现默认值。
7. 明确标注“需要重启”和“支持热加载”的配置。
8. 文档中的路径、端口、服务名与实际仓库一致。
9. 升级过程中不丢失进行中的凭据提交、邮件任务和 Agent 任务。
10. 文档随版本发布更新，README 链接到该文档。

## 5.7 非目标

- 不写通用 Linux 运维教程。
- 不在文档中硬编码生产密码或私钥。
- 不覆盖 Kubernetes；如需要，另开部署方式。
- 不替代 `docs/agent-deployment.md` 的 Agent 细节。
- 不在架构变更完成前发布最终命令和目录结构。

## 5.8 实施顺序

1. 架构变更 P0 完成，确定配置项、目录、健康检查。
2. 架构变更 P1 完成，确定 PostgreSQL、迁移、worker、代理方案。
3. 编写 `docs/deployment.md` 草稿。
4. 在测试机完成二进制冷部署 + 升级 + 回滚演练。
5. 在测试机完成 Docker Compose 冷部署 + 滚动升级 + 回滚演练。
6. 根据演练修正文档和脚本。
7. 随新版本发布，并在 README 中加入部署入口。
8. 每次发布前检查文档中的版本号、端口、命令、镜像 digest。

---

# 规划六：内置 Go 原生零依赖托管（替代本地 Flask）

> 范围：项目本地运行引擎、凭据直写、机器人 Webhook 推送、平台重启恢复、项目管理 UI  
> 目标：把现有依赖 Python / Flask / pip 的「本地运行模式（`local`）」升级为 Spearhook 进程内置的 Go 原生 `net/http` 托管，实现**单二进制零外部依赖即可部署并同时运行多个项目**，同时保证**全部 6 种机器人 Webhook 推送样式与原 Python 版 100% 一致**。

## 6.1 现状与问题

当前项目本机运行有两条路径，都强依赖外部环境：

1. **Docker 模式**：需要 Docker Daemon、本地/外网拉取 `python:3.9-slim`、构建时从 PyPI 安装依赖，单项目构建耗时数十秒到数分钟，单容器占用约 40–80 MB 内存。
2. **Local Flask 模式**：依赖宿主机安装 `python3` 及 `flask`、`flask_cors`、`requests`，并通过生成 `app.py` 子进程启动，存在以下问题：
   - 必须额外准备 Python 环境，否则无法启动；
   - 凭据与机器人推送日志需要子进程再走 HTTP 回调控制面换 `container_token` 上报，网络或回调异常会丢数据；
   - 平台重启后子进程丢失，运行状态与实际进程脱节；
   - `utils/container_generator.go` 中存在已知签名 Bug：企微分支误调用 `sign_dingtalk`（第 476 行）、钉钉分支误调用 `sign_wecom`（第 534 行），且 `sign_wecom` 中 `\n` 双转义，导致单绑企微或钉钉并填 Secret 时直接 `NameError`。

本质上，生成的 Flask 应用只提供 4 个能力：静态 HTML 渲染输出、健康检查 `/_fp_health`、凭据提交接口 `POST <container_route>`（落库 + Webhook 推送）、CORS 与可选 HTTPS——Go 标准库即可原生承载。

## 6.2 目标架构

在控制面进程内新增轻量管理器 `platform/native_runtime.go`（`NativeProjectManager`）：

```text
Spearhook 单二进制控制面
  ├── Control Plane HTTP (:8000)
  └── NativeProjectManager (map[projectID]*nativeProjectInstance)
        ├── Project #1  ──► net.Listener (:8080, HTTP/HTTPS)
        ├── Project #2  ──► net.Listener (:8081, HTTP/HTTPS)
        └── Project #N  ──► net.Listener (:8443, HTTPS)
              ├── GET  <frontend_route>  → 返回渲染后的落地页 HTML（含占位符替换）
              ├── GET  /_fp_health       → 返回 {"status":"ok","project_id":...,"project_name":...}
              └── POST <container_route> → IP 黑名单校验 → 直写 Credential 表（含 qqwry 归属地）
                                           → 异步并发推送绑定机器人 + 直写 robot_push_logs
                                           → 返回 {"message": "服务繁忙 请稍后再试!"}
```

### 核心特性

1. **零外部环境依赖**：无需 Docker、无需 Python/Flask/pip，单个 `spearhook` 二进制开箱即用。
2. **原生支持单平台多项目并发**：每个项目拥有独立的 `net.Listener`、`*http.Server`、路由、证书与日志缓冲，互不干扰；单机轻松同时托管数十个项目，毫秒级启停。
3. **凭据与推送日志直写数据库**：消除子进程回调控制面换 token 的链路，不再因回调失败丢失凭据或推送日志。
4. **机器人配置实时生效**：提交时实时查询项目当前已绑定的全部机器人（与原 Docker 行为一致，不因 `Robot.Status` 默认 `offline` 而漏推），修改 Webhook / Secret / 语言 / 绑定关系无需重启项目。
5. **平台重启自动恢复**：启动时扫描 `run_mode = local` 且上次为 `running` 的项目，自动重新拉起监听；单个端口冲突记录到项目日志而不阻塞平台主进程启动。
6. **平滑兼容**：对外保留 `run_mode = local` 与既有 API（`/start_local/`、`/stop_local/`、`/restart_local/`、`/container_log/`），前端展示文案升级为「内置运行 / Built-in」（不再强绑 Flask 字样）；Docker 模式与远端 Agent 模式继续保留作为可选项。

## 6.3 Webhook 推送样式 100% 兼容规格

新增共享模块 `platform/robot_notify.go`（复用 `handlers/robots.go` 的 HTTP 投递与响应校验逻辑），逐字对齐原 `utils/container_generator.go` 的 6 种平台 payload（每种含「账号密码」和「验证码」两套模板）：

| 平台 | 消息结构 | 账号密码样式（默认 `zh-CN`，经 `utils.WebhookText` 实时五语渲染） | 验证码样式（默认 `zh-CN`，经 `utils.WebhookText` 实时五语渲染） | 签名/特殊字段 |
|---|---|---|---|---|
| **飞书 (`feishu`)** | `msg_type: "interactive"`，`card.header.template: "turquoise"` | 标题：`[Spearhook] {project} 账号密码提交`<br>字段：`*用户名/密码*` + `{username}/{password}`<br>按钮：`前往登陆`（`url: login_url`） | 标题：`[Spearhook] {project} {username} 验证码提交`<br>字段：`*验证码*` + `{captcha}`<br>按钮：`前往登陆` | 无 |
| **企业微信 (`wecom`)** | `msgtype: "markdown_v2"` | `## [Spearhook] {project} 账号密码提交\n```用户名/密码\n{username}/{password}\n```\n---\n[前往登陆]({login_url})\n\n` | `## [Spearhook] {project} {username} 验证码提交\n```验证码\n{captcha}\n```\n---\n[前往登陆]({login_url})\n\n` | 可选 `secret`：HMAC-SHA256 加签（修复原 Python 误调 `sign_dingtalk` 与 `\n` 转义问题） |
| **钉钉 (`dingtalk`)** | `msgtype: "markdown"` | 标题：`[Spearhook] {project} 账号密码提交`<br>正文：`### [Spearhook] {project} 账号密码提交\n\n用户名/密码：{username}/{password}\n\n---\n\n[前往登陆]({login_url})` | 标题：`[Spearhook] {project} {username} 验证码提交`<br>正文：`### [Spearhook] {project} {username} 验证码提交\n\n用户名：{username}\n\n验证码：{captcha}\n\n---\n\n[前往登陆]({login_url})` | 可选 `secret`：HMAC-SHA256 加签（修复原 Python 误调 `sign_wecom` 问题） |
| **Telegram (`telegram`)** | `text` + `disable_web_page_preview: true` | `[Spearhook] {project} 账号密码提交\n\n用户名/密码：{username}/{password}\n\n登录地址：{login_url}` | `[Spearhook] {project} {username} 验证码提交\n\n验证码：{captcha}\n\n登录地址：{login_url}` | `chat_id` 取自 `robot.Secret` |
| **Slack (`slack`)** | `text` + `blocks`（header + 2×section） | `[Spearhook] {project} 账号密码提交` + `*用户名/密码*：{username}/{password}` + `<{login_url}\|前往登陆>` | `[Spearhook] {project} {username} 验证码提交` + `*用户名*：{username}\n*验证码*：{captcha}` + `<{login_url}\|前往登陆>` | 无 |
| **Discord (`discord`)** | `content` + `embeds`（`color: 3447003`） | 标题：`[Spearhook] {project} 账号密码提交`，描述：`用户名/密码：{username}/{password}`，`url: login_url` | 标题：`[Spearhook] {project} {username} 验证码提交`，描述：`用户名：{username}\n验证码：{captcha}`，`url: login_url` | 无 |

> **与规划三 / 规划四的衔接**：主分支已落地 `CredentialSubmissionEvent` / 投影（规划三）和 `utils/webhook_i18n.go` 五语翻译表（规划四方案 A）。实施规划六时：
> - 凭据提交直接复用规划三的统一事件与投影写入路径，不再走子进程 HTTP 回调；
> - Webhook 推送直接复用 `utils/webhook_i18n.go` 并严格保留与当前 Python 模板一致的 6 平台消息结构（飞书 card、企微 `markdown_v2`、钉钉 `markdown`、Telegram `text`、Slack `blocks`、Discord `embeds`），同时天然达成规划四「方案 B（改语言与机器人配置即时生效，无需重建或重启项目）」。

## 6.4 后端实施拆解

### 6.4.1 运行时管理器：`platform/native_runtime.go`

- `StartNativeProject(project *models.Project) error`
  - 校验 `HtmlFilePath` 存在、通过 `ValidatePublicPort(project.Port)`、端口未被其他运行中项目或进程占用；
  - 若开启 `UseHTTPS`，提前用 `tls.LoadX509KeyPair(cert, key)` 校验证书与私钥合法性；
  - 用 `utils.RenderProjectHTMLFile(project.HtmlFilePath, ProjectHTMLVars(project))` 渲染静态 HTML；
  - 构造独立 `http.ServeMux`（处理 CORS `OPTIONS`、`GET <frontend_route>`、`GET /_fp_health`、`POST <container_route>`）；
  - 绑定 `net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port))`（确保端口监听成功后再返回，避免假启动），异步 `Serve` / `ServeTLS`；
  - 写入结构化运行日志到 `data/local_apps/project_<id>/runtime.log`（兼容现有 `GET /api/projects/:id/container_log/` 查看）；
  - 更新 `ContainerStatus = running`、`ContainerID = "native:<projectID>"`。
- `StopNativeProject(projectID uint) error`
  - 从 map 移除并调用 `server.Shutdown(5s)` 优雅关闭释放端口，更新状态为 `stopped`。
- `RestartNativeProject(project *models.Project) error`
  - 先停止旧 listener，再重新渲染 HTML 与证书并启动。
- `RestoreRunningNativeProjects()`
  - 在 `main.go` 启动流程调用，自动恢复所有 `run_mode = local` 且 `container_status = running` 的项目。
  - 在进程退出信号处理（`SIGINT`/`SIGTERM`）时统一 `ShutdownAll()`。

### 6.4.2 凭据提交与推送接入

- `POST <container_route>` 处理逻辑：
  1. 同时支持 `application/json`、`application/x-www-form-urlencoded`、`multipart/form-data`；
  2. 提取 `username`、`password`、`captchavalue` 与客户端真实 IP（`X-Forwarded-For` / `X-Real-IP` / `RemoteAddr`）；
  3. 调用统一 IP 黑名单检查（命中则直接返回 `403`）；
  4. 直接写入 `models.Credential`（加密密码 + `utils.LookupIPLocation` 解析 IP 归属地）；
  5. 启动 goroutine 读取项目当前绑定且启用的 `Robots`，调用 `platform.NotifyProjectRobots(...)` 并发推送并写入 `models.RobotPushLog`；
  6. 立即返回 `200 {"message": "服务繁忙 请稍后再试!"}`（不等待外部 Webhook 超时）。

### 6.4.3 兼容与清理

- `platform/local_project.go` 与 `handlers/projects.go`：`StartLocalFlask` / `StopLocalFlask` / `RestartLocalFlask` 路由保持不变，底层切换为调用 `NativeProjectManager`。
- `chattools/tools_projects.go`：`project_action` 的 `target=local` 直接走 Go 原生托管，同步更新工具描述与系统提示词。
- `platform/envcheck.go` 与项目管理页面：移除不再需要的本机 Flask/Python 依赖检测（仅当用户选用 Docker 模式时才需关注 Docker 守护进程）。
- **默认运行模式**：新建项目默认改为内置原生模式（`local`），端口可自由选 `1–65535`（可选自动避让已用端口）；Docker 与远端 Agent 保持可选。

## 6.5 测试与验收计划

### 6.5.1 Go 单元测试

1. `platform/robot_notify_test.go`：
   - 针对全部 6 种机器人（`feishu`、`wecom`、`dingtalk`、`telegram`、`slack`、`discord`），分别测试「账号密码」和「验证码」共 12 组 payload，断言结构、标题、emoji、字段文案、颜色、按钮链接与原 Python 版完全一致；
   - 测试企微、钉钉 HMAC-SHA256 签名 URL 拼接正确；
   - 使用 `httptest.NewServer` 模拟 Webhook 成功、HTTP 500、业务 `errcode != 0`、`ok: false`，断言 `robot_push_logs` 记录准确。
2. `platform/native_runtime_test.go`：
   - 单平台同时启动 2 个不同端口的项目，验证 `GET` 各自返回独立 HTML、`/_fp_health` 返回各自 ID；
   - 停止项目 A 不影响项目 B 正常响应；
   - 端口冲突时返回明确错误且不破坏已运行项目；
   - `POST /api/submit`（JSON 与 Form 两种方式）成功写入 `Credential` 表（含归属地）并异步触发 mock Webhook + 写推送日志；
   - 重启项目后更新的 HTML 立即生效；
   - 开启 HTTPS 时使用测试自签名证书正常握手并响应。

### 6.5.2 手工验收

1. 在无 Docker、无 Python Flask 依赖的干净机器上仅运行 `./spearhook`；
2. 创建两个内置模式项目（不同端口），点击启动均为毫秒级就绪；
3. 访问两个项目页面并提交账号密码/验证码：凭据记录入库、IP 归属地正确、飞书/企微/钉钉等机器人收到与原 Python 版完全一致的卡片消息、推送日志可见；
4. 修改机器人配置后不重启项目再次提交，新配置立即生效；
5. 重启 `./spearhook`，原运行中项目自动恢复监听。

## 6.6 后续演进（非本阶段必做）

- **远端 Agent 零依赖化**：将 `NativeProjectManager` 复用到 `cmd/spearhook-agent`，使远端节点也支持免 Docker 原生托管项目。
- **同端口多域名虚拟主机（可选）**：支持多个项目共享 `80`/`443` 端口，按请求 `Host` 头分发到对应项目。
- **新建项目自动分配空闲端口**：默认自动跳过已被其他项目或本机占用的端口。

## 6.7 实施完成记录（2026-12-16）

- **原生运行时**：新增 `platform/native_runtime.go`，实现 `NativeProjectManager`、HTTP/HTTPS 独立监听、CORS、健康检查、HTML 热渲染、`native:<projectID>` 标识、优雅停止与 `runtime.log` 日志；`main.go` 启动时调用 `RestoreRunningNativeProjects()`，退出时 `ShutdownAll()`，重启后自动恢复运行中项目。
- **凭据与事件直写**：提交接口支持 JSON / Form / Multipart，保留 IP 黑名单校验与 qqwry 归属地写入，直接复用 `platform/credential_events.go`（`RecordCredentialSubmission`）完成 `CredentialSubmissionEvent` / `CredentialAccount` / `CredentialAttempt` 投影写入，异步触发机器人推送，响应不阻塞于 Webhook 超时。
- **机器人推送兼容**：新增 `platform/robot_notify.go`，完整复刻飞书、企业微信、钉钉、Telegram、Slack、Discord 六平台「账号密码 / 验证码」payload，并通过 `utils.WebhookText` 支持五语实时渲染；修复生成器中企微/钉钉签名函数错配与换行转义问题（`utils/container_generator.go`），推送日志直写 `robot_push_logs`。
- **兼容清理**：`StartLocalFlask` / `StopLocalFlask` / `RestartLocalFlask` 及 `chattools` 工具保持路由兼容并切换至 Go 原生托管；环境检测移除 Flask/Python 依赖项；新建项目默认 `run_mode=local`；前端项目管理页与五语 i18n 文案更新为「内置运行 / Built-in」。
- **测试**：新增 `platform/robot_notify_test.go`（12 组 payload、签名、成功/失败响应与推送日志）与 `platform/native_runtime_test.go`（多项目隔离、停止互不影响、端口冲突、JSON/Form/Multipart 提交与未知字段保留、同路径 GET/POST 防路由冲突、异步推送、重启更新 HTML、HTTPS 自签名握手、IP 黑名单与重启恢复）；`go test ./...` 全部通过。
- **Bug 修复与残留清理**：
  - `platform/native_runtime.go`：改用显式路径+方法分发，消除 `FrontendRoute == ContainerRoute` 或 `/_fp_health` 冲突时的 `ServeMux` panic 风险；提交事件保留 `parseSubmissionFields` 解析的全部额外字段。
  - `chattools/tools_projects.go` 与 `handlers/projects.go`：修复 `local` 模式创建项目误自动绑定在线 Agent 的冲突，补齐 `local` 模式拒绝绑定 Agent、`BuildProject` 改为 HTML 预检不再生成 Flask 脚本、`ContainerLog` 覆盖未启动的 `local` 项目、`inspectProjectRuntime` 优先按 `IsNativeProjectRunning` 精确判定。
  - `Dockerfile`、`scripts/deploy.sh`、`utils/local_flask.go`、`frontend/src/spa/pages/project/ProjectDeployments.tsx` 及相关文案/文档：移除运行时镜像与部署脚本中的 Python/Flask 依赖、精简 `utils/local_flask.go` 死代码、隐藏内置运行项目部署页多余的“生成运行代码”按钮。

---

# 规划七：Docker 项目单一通用 Go 轻量运行镜像

> 范围：Docker 项目运行模式（`platform/docker_build.go`、`platform/local_docker.go`、`platform/local_project.go`、`utils/docker.go`、`handlers/projects.go`、`handlers/credentials.go`、`cmd/spearhook-runtime/`）  
> 目标：所有 Docker 项目共享单一轻量 Go 运行镜像，免逐项目构建，彻底去除项目容器的 Python/Flask/PyPI 依赖，并同步完成配套安全加固与生命周期治理。

## 7.1 背景

原 Docker 模式为每个项目动态生成 `app.py` / `requirements.txt`，每次构建都从 `python:3.9-slim` 创建带时间戳的独立镜像并安装 Flask、requests 等依赖，存在构建慢、网络依赖强、镜像垃圾堆积、容器权限过宽、运行配置（如机器人语言）需重建容器才生效等问题。

## 7.2 方案设计

1. **独立运行时 `cmd/spearhook-runtime`**：零三方依赖的 Go 静态二进制（`net/http`），提供：
   - `GET <FRONTEND_ROUTE>` 只读挂载渲染后的 `index.html`；
   - `GET /_fp_health` 健康检查；
   - CORS 与 `OPTIONS` 预检；
   - 可选 HTTPS（只读挂载证书/私钥）；
   - `POST <CONTAINER_ROUTE>` 接收 JSON / Form / Multipart 全部字段并提取真实来源 IP，通过 `container_token` 获取 JWT 回调控制面（指数退避重试），同步返回 `200 {"message": "服务繁忙 请稍后再试!"}`。
2. **共享镜像 `spearhook-runtime:latest`**：基于 `scratch` 的单层镜像，控制面在首次启动 Docker 项目时按需构建；优先使用随控制面分发的预编译 `spearhook-runtime` 二进制，否则使用内嵌 Go 源码（`golang:1.24-alpine` 多阶段构建）；零 Python/Flask/PyPI。
3. **控制面统一事件与推送**：Docker 运行时只上报结构化字段，控制面 `POST /api/credentials/` 保留全部字段、校验 IP 黑名单、写入归属地、调用 `RecordCredentialSubmission` 投影并异步 `NotifyProjectRobots`；机器人配置与语言修改对所有运行模式即时生效。
4. **免逐项目构建与生命周期治理**：Docker 项目的构建动作仅渲染 `index.html` 到 `data/docker_apps/project_<id>/` 并准备共享镜像；启动时以只读卷挂载页面（HTTPS 时挂载证书）并通过环境变量传入 `PROJECT_ID`、`PROJECT_NAME`、`FRONTEND_ROUTE`、`CONTAINER_ROUTE`、`BACKEND_BASE_URL`、`CONTAINER_SECRET`、`USE_HTTPS` 等；删除项目自动停止并移除容器；`BACKEND_BASE_URL` 动态读取 `config.ServerPort()`，修复硬编码 8000 端口问题。
5. **容器安全加固**：Memory 128 MiB / NanoCPUs 1 / PidsLimit 128、非 root（`65534:65534`）、`ReadonlyRootfs`、`CapDrop: ALL`、`no-new-privileges`、json-file 日志轮转（`max-size=10m`、`max-file=3`）、Docker Labels（`spearhook.managed=true`、`spearhook.project_id`）与 `/_fp_health` HEALTHCHECK。

## 7.3 实施完成记录（2026-12-16）

- **运行时与共享镜像**：新增 `cmd/spearhook-runtime/main.go` 与 `runtime_embed.go`；`platform/docker_build.go` 改为渲染项目页面 + 按需构建 `spearhook-runtime:latest`（支持预编译二进制、内嵌源码与宿主机 CA）；`Dockerfile` / `scripts/deploy.sh` 构建并分发 `spearhook-runtime` 二进制；删除 `utils/container_generator.go` 的 Flask `app.py` 生成逻辑。
- **控制面回调与推送**：`handlers/credentials.go` 支持 JSON / Form / Multipart，保留全部提交字段，执行 IP 黑名单与归属地写入，复用 `platform.RecordCredentialSubmission` 事件/投影并异步调用 `platform.NotifyProjectRobots`，机器人配置与语言修改即时生效；`cmd/spearhook-runtime` 使用 `container_token` 鉴权与指数退避重试上报。
- **Docker 生命周期与安全**：`utils/docker.go` 新增 `CreateProjectContainer`、`RemoveProjectContainers` 与 `ContainerBackendBaseURL`（动态端口）；`platform/local_docker.go` 启动前按需 `EnsureRuntimeImage` 并只读挂载渲染页面/证书；`handlers/projects.go` 删除重复的 `buildProjectInBackground` 死代码，`DeleteProject` 自动停止并移除容器与运行目录；容器启用资源限制、非 root、只读根文件系统、能力裁剪、`no-new-privileges`、日志轮转、Labels 与 HEALTHCHECK。
- **测试**：新增 `cmd/spearhook-runtime/main_test.go`（落地页/健康检查/CORS、JSON/Form/Multipart 提交、token 鉴权与重试、真实 IP、healthcheck 模式）、`handlers/credentials_docker_test.go`（完整字段保留、事件投影、IP 黑名单、异步 Webhook 推送与语言即时生效），并补充 `platform/docker_build_test.go`、`config/runtime_config_test.go` 的运行时配置/渲染/镜像构建测试；`go test ./...`、`go build ./...` 全部通过。
- **多架构与分发加固**：`utils/docker.go` 增加 `NormalizeDockerArch`、`DaemonArchitecture`、`ImageArchitecture`；`platform/docker_build.go` 按目标 Docker Daemon 架构筛选并通过 `debug/elf` 校验 Linux ELF（自动跳过不兼容二进制并在镜像架构不匹配时重建，源码构建阶段从 Alpine 复制 CA 证书）；`.github/workflows/build.yml` 与 `scripts/build-all.sh` 修复单文件 `main.go` 遗漏 `runtime_embed.go` 的问题并同步产出 `spearhook-runtime-linux-{amd64,arm64}`；`Dockerfile` 改为 `$BUILDPLATFORM` + `$TARGETARCH` 原生交叉编译；容器内 HTTPS 默认改用非特权端口 `8443`。
- **文档**：更新 `docs/deployment.md`、`docs/agent-deployment.md`、`docs/ai-native-architecture.md`、五语 `README*.md`、`frontend/src/demo/mock.ts`，移除 Docker 模式对 `python:3.9-slim` / Flask 的依赖说明并同步多架构分发与回调架构图。

