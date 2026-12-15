# Spearhook 做成 AI Native 平台：目标形态与架构

> 目标读者：产品与架构读者。  
> 本文回答两件事：**做成 AI Native 应该是什么样**，以及 **用什么架构支撑**。  
> 可行性与差距见 [ai-native-assessment.md](ai-native-assessment.md)；工程师实现规格见 [ai-native-architecture.md](ai-native-architecture.md)。

---

## 0. 一句话目标

Spearhook 的 AI Native 形态是 **AI Native Ops Console（作业台）**：

- 自然语言是高频红队作业的**一等入口**
- 平台真实能力全部以**白名单 Tool**暴露；模型只编排，平台只执行
- 一句话能跑通「搜集 → 镜像 → 建项 → 部署 → 草稿发信」等闭环
- 工作台表单**保留**，用于精细编辑、表格核对与审计回看
- 高危写操作人在回路；权限仍走 JWT + ownership；落地页 HTML 绝不由模型直接发明写入

对照业界：这是「带 Tool Calling 的控制面 Agent」，不是通用 ChatGPT 皮肤，也不是删掉所有按钮只剩对话框的产品。

---

## 1. 应该是什么样（产品形态）

### 1.1 对本项目的 AI Native 定义（可验收维度）

| 维度 | 目标态含义 | 可观察结果 |
|------|------------|------------|
| **默认入口** | 高频操作优先用自然语言完成；表单/工作台是精细编辑与审计回看，不是唯一路径 | 打开控制台即可从 Chat / Playbook 启动主路径；成功后深链跳到项目、页面库、搜集任务、邮件活动 |
| **能力即工具** | 克隆、建项、部署、发信、搜集、QR、黑名单等真实能力全部以可调用 Tool 暴露；模型不直连 DB、不编造状态 | 状态变更只发生在 Tool 执行之后；Chat 拒绝「口头克隆 / 脑内部署」 |
| **多步编排** | 一句话串起闭环；长任务在同一会话可见进度；失败可建议下一步并可重试 | 「克隆并部署」「搜集联系人」「页 → 项 → 信」等配方可跑通；SSE 有 progress |
| **人在回路** | 读自动、写可配确认、不可逆/高危强制确认；写操作可审计 | 发信、导出凭据等暂停确认；audit_logs 可复盘 tool 调用 |
| **同一大脑** | 对话、镜像改写、信息搜集共用一致的 AI Profile 策略与工具语义；提示词不各自为政 | 启用中的 Profile 驱动 Chat / 镜像 / 搜集；工具描述与 system prompt 同源 |

以上五维是目标验收清单，不是营销口号。

### 1.2 操作员体验（一天怎么用）

1. **进场**：登录后 Chat 是作业入口之一；空会话展示建议语与 Playbook 芯片（例如「克隆并部署」「搜集联系信息」「绑定推送通道」）。
2. **下指令**：用自然语言描述目标（可贴 URL、项目名、域名）；编排器理解意图并调用白名单工具，而不是让模型自己写 HTML 或假造 ID。
3. **看过程**：thinking → token 流式回复 → tool 卡片 → 长任务 progress；需要确认时弹出确认条（尤其是发信类）。
4. **拿结果**：工具结果带可点击链接（页面库 / 项目 / 搜集 job / 邮件活动）；摘要只引用真实 tool_result。
5. **精修与回看**：跳到工作台改 HTML 变量、核对 CSV、看 Agent 日志、查审计；需要时再回 Chat 继续编排。

### 1.3 Chat 与工作台如何共存

| 表面 | 职责 |
|------|------|
| **Chat** | 闭环启动、多步编排、进度感知、深链跳转、高危确认 |
| **工作台 / 表单** | 精细编辑、批量表格、人工核对、配置类安全项、审计检索 |
| **两者共享** | 同一套业务 API / GORM 模型 / ownership；Chat Tool 是薄封装，不另起业务后端 |

**明确不做的产品形态：**

- 删掉工作台，只留聊天框
- 让模型直接生成钓鱼落地页 HTML 写入项目（绕过页面库、Absolutize、审计）
- 在 Chat 里改加密密钥、JWT、Basic Auth 等安全配置
- 暴露任意 shell / SQL / 读本地文件的 Tool

### 1.4 目标闭环（产品故事）

完整 AI Native 作业台至少能用自然语言稳定跑通这些闭环：

```text
A. 克隆并部署
   list_agents? → clone_page → create_project / update_project → project_action / build_project

B. 搜集并回看
   start_info_gather →（progress）→ get_info_gather / list_info_findings

C. 页到信（草稿 → 确认发送）
   list_pages / clone_page → create_mail_draft → preview_mail →（确认）send_mail_campaign

D. 通知与中继
   list_robots → bind_robot；list_qr_relays → create_project/update_project 绑 QR
```

配方（Playbook）在目标态可以是「预设自然语言 + 可选步骤门禁」：空态一键填入提示，进阶则带半程暂停与失败重试，但仍走同一编排器与同一工具白名单。

---

## 2. 什么架构（目标控制面）

### 2.1 核心原则

**模型只编排，平台只执行。**

- 模型决定「调用哪个 Tool、参数是什么、下一步说什么」
- 平台决定「是否允许、是否确认、如何执行、如何落库、如何审计、如何回灌 SSE」
- 所有状态变更必须经过白名单 Tool；不新开第二套业务后端

### 2.2 分层结果（outcome-level）

包名与目录可以演进；目标态要保住的是这些**层与数据流**：

```text
┌──────────────────────────────────────────────────────────────────┐
│ SPA：/chat + 工作台                                                │
│  会话 · 流式回复 · tool 卡片 · confirm · progress · Playbook · 深链 │
└────────────────────────────┬─────────────────────────────────────┘
                             │ JWT Bearer（+ 可选 HTTP Basic）
                             │ Chat 消息 / 确认 / 事件（SSE）
                             ▼
┌──────────────────────────────────────────────────────────────────┐
│ 编排器（Orchestrator）                                              │
│  限流 → 历史/摘要 → system prompt → LLM tool-calling 循环           │
│  意图钩子（如强制 clone）→ 按 Risk 确认门 → 发射 SSE                  │
└───────────────┬─────────────────────────────┬────────────────────┘
                │                             │
                ▼                             ▼
┌───────────────────────────┐   ┌──────────────────────────────────┐
│ LLM 适配（OpenAI 兼容）     │   │ 白名单 Tool 执行面                  │
│ 流式 completions + tools   │   │ Registry · Risk · Execute · Links │
└───────────────────────────┘   └──────────────┬───────────────────┘
                                               │ 薄封装现有能力
                 ┌─────────────────────────────┼─────────────────────┐
                 ▼                             ▼                     ▼
          页面镜像 / AI 改写              信息搜集 jobs           项目 / Agent /
          Absolutize · 入库               findings · CSV          邮件 / QR / 黑名单
                                               │
                                               ▼
                         共享 AI Profile · GORM/PostgreSQL · ownership · audit_logs
```

### 2.3 各层职责

| 层 | 负责什么 | 不负责什么 |
|----|----------|------------|
| **SPA Chat + 工作台** | 交互、确认 UI、进度展示、深链、Playbook 芯片 | 直接改库、持有模型密钥 |
| **编排器** | 会话状态、tool 循环、意图强制、确认策略、SSE、上下文压缩 | 具体业务写库细节（交给 Tool / 现有 handlers） |
| **LLM 适配** | chat/completions（含 stream）与 tools 协议 | 业务权限判断 |
| **白名单 Tool 执行面** | 参数校验、ownership、Risk、调用真实平台能力、返回 summary/links、写审计 | 让模型绕过自己「口头完成」 |
| **平台能力（现有）** | 镜像流水线、搜集、部署、发信、QR、机器人等 | 被第二套「AI 专用后端」复制 |
| **共享 AI 配置** | 启用中的 AI Profile（密钥服务端保管） | 浏览器暴露密钥 |
| **审计** | 写/破坏类 Tool 与关键 API 可复盘 | 阻断业务主路径（写失败只记日志） |

### 2.4 人在回路与 Risk

目标确认策略（可配置，语义固定）：

| Risk | 默认行为 |
|------|----------|
| `read` | 自动执行 |
| `write` | 默认可自动；运营可打开「写操作确认」 |
| `destructive` | 强制确认（如真发信、导出凭据） |

权限模型不因 AI 而旁路：JWT、admin/operator、`created_by` ownership 进入 Tool 执行上下文。

### 2.5 实时回灌（SSE）

目标事件集合（名称可微调，语义要齐）：

| 事件 | 用途 |
|------|------|
| `thinking` | 计划 / 工具 / 克隆等阶段提示 |
| `token` | 真流式正文 |
| `tool_start` / `tool_result` | 工具卡片与结果、深链 |
| `progress` | 长任务进度（镜像、搜集等） |
| `confirm_required` | 高危暂停 |
| `done` / `error` | 结束与失败 |

长任务进度可由作业总线汇入同一会话，避免「调完工具就静音」。

### 2.6 安全边界（与现有文档一致）

以下边界在目标态**仍然成立**，不因「更 AI Native」而放松：

1. 模型**不得**直接发明或粘贴钓鱼页 HTML 入库；克隆必须走 `clone_page`（及页面库流水线）。
2. 模型**不得**直连数据库 / 任意 SQL，也不得获得 shell / 读本地任意文件的 Tool。
3. 不提供 Chat 内修改 AI 安全配置、加密密钥、认证门槛的 Tool。
4. 不把控制台做成纯对话产品；工作台与审计表面保留。
5. 工具白名单外的请求：简短拒绝并说明现有能力，禁止用通识「假装完成」。

实现细节（包路径、工具 JSON Schema、PR 切片）以 [ai-native-architecture.md](ai-native-architecture.md) 为准；本文固定的是**结果形态与原则**，不把某一版目录树冻成唯一合法布局。

---

## 3. 今天 vs 目标（做成 AI Native 还差什么）

底座已经是 AI Native 骨架：编排器、流式 LLM、`chattools` 白名单、Risk/确认、审计、Playbook 芯片、搜集/邮件/项目等大量工具均已存在。差距主要在**产品入口与编排深度**，不是推倒重来。

| 能力 | 今天（近似） | AI Native 目标态 |
|------|--------------|------------------|
| 入口 | Chat 是强能力并列 Tab | Chat / 自然语言是高频默认作业入口之一 |
| 工具覆盖 | 主路径工具已较全 | 核心闭环稳定可配方化；结果 links 全覆盖 |
| 编排 | 多轮 tool calling + 少量 Playbook 提示 | 端到端配方（含页→信）+ 可选步骤门禁与失败恢复 |
| 长任务 | progress / 事件总线已有基础 | 镜像/搜集等在对话内统一可跟进度、可续问 |
| 模型角色 | 单一启用 AI Profile | 仍可同一 Provider；可选「编排快模型 / 改写强模型」 |
| 运营闸门 | 限流与历史压缩有基础 | 产品化 QPS / 日限额 / 确认策略开关 |
| 安全 | 白名单 + ownership + 禁发明 HTML | **保持不变并持续测试** |

**最短路径到可对外宣称的 AI Native 作业台：**

1. 强化 Chat 作为默认入口的空态与成功后深链体验  
2. 产品化 1～2 条端到端 Playbook（尤其「页 → 项 → 信」）  
3. 统一长任务进度与失败下一步建议  
4. 可选拆分编排/改写模型角色  
5. 产品化确认策略与用量限额  

详细工具表与工程师改造切片见 [ai-native-architecture.md](ai-native-architecture.md)；早期可行性论述见 [ai-native-assessment.md](ai-native-assessment.md)（其中部分「仅 7 个工具 / 非流式」表述已落后于代码，以本文与实现规格为准）。

---

## 4. 相关文档

| 文档 | 用途 |
|------|------|
| [ai-native-target.md](ai-native-target.md)（本文） | 目标产品形态 + 目标架构原则 |
| [ai-native-assessment.md](ai-native-assessment.md) | 可行性、历史差距与路径建议 |
| [ai-native-architecture.md](ai-native-architecture.md) | 工程师实现规格（工具目录、SSE、包职责） |

---

*维护：产品定义或安全边界变化时先改本文；工具增删以 architecture 文档与 `chattools` 注册表为准，并保持「模型只编排，平台只执行」。*
