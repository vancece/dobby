# Dobby 文档集

> 2026-12-07 · 开源 Agent 项目 · Apache-2.0 · 索引与决策摘要

## 项目简介

Dobby 是一个本地优先的个人 Agent。第一阶段聚焦仓库问答和问题排查，要求答案准确、来源可核验，并在证据不足时明确拒答。后续版本再逐步加入插件、记忆、个人事务和群聊。

## 文档索引（技术细节只在对应文档保留一份）

| 文档                                               | 负责                                                |
| ------------------------------------------------ | ------------------------------------------------- |
| [agent-purpose.md](./agent-purpose.md)           | 项目目标、开发原则与范围边界                                     |
| [agent-capability.md](./agent-capability.md)     | Agent 能力的定义、选择、调用与效果评测                                |
| [agent-runtime.md](./agent-runtime.md)           | Run 状态机、事务、gateway、取消对账、artifact 与数据生命周期                |
| [agent-retrieval.md](./agent-retrieval.md)       | 内置 repo Tool、无索引降级、后台索引与检索就绪模型                       |
| [agent-repo.md](./agent-repo.md)                 | search/read operation、Evidence、Rule 与 owner 路由               |
| [agent-evaluation.md](./agent-evaluation.md)     | case、抗泄漏、指标、消融、外部基线与发布门                             |
| [agent-scenarios.md](./agent-scenarios.md)       | 单会话、子任务委派、个人助手和群聊场景对应的架构要求                         |
| [agent-architecture.md](./agent-architecture.md) | 代码分层、数据所有权、目录结构和插件分类                              |
| [agent-spi.md](./agent-spi.md)                   | V2 插件协议、能力调用格式，以及 V3 公共记忆规则                        |
| [agent-security.md](./agent-security.md)         | 威胁模型、S0/S1/S2、能力调用分级与审批、审批自动模式、客户端设置 mode         |
| [agent-roadmap.md](./agent-roadmap.md)           | V0–V4 的开发顺序、版本范围与完成条件                                |
| [agent-v0.md](./agent-v0.md)                     | V0 仓库助手的范围和验收要求                                     |
| [agent-references.md](./agent-references.md)     | 可借鉴的架构决策、明确不借鉴、选择性采用                              |

## 决策摘要

- 优先保证任务效果：答案准确、步骤受控、减少不必要的用户介入，并确保引用可核验。
- 用真实问题评测：V0 建立 smoke 和检索 probe，V1 加入 Genie incident、消融与公平外部基线。
- 仓库是实时外部状态：V0 通过内置只读 Tool 搜索和读取；索引只做后台加速，不能阻塞首轮可用。
- Agent 能力分为 Knowledge、Skill、Tool 和 Delegate；Rule 与 Mode 属于上下文/运行状态，渠道、模型接入等属于运行时扩展，三者不能混用。
- SQLite 是会话历史的唯一真源；模型流和插件响应只能经 Session writer 提交。旧 attempt 的迟到结果不得污染当前 Run。
- V2 的 Delegate 只做同步只读的 repo-explorer/evidence-reviewer；父 Agent 保留最终责任，V3 才增加后台任务和 worktree 写隔离。
- Session 保存会话状态，插件保存自己的数据，二者不共用数据库。
- 使用 Go 和内嵌 SQLite；能用成熟库解决的事情不自己重写。
- 开发顺序：V0 可信仓库基础，V1 领域仓库助手，V2 能力平台，V3 个人助手，V4 群聊和外部渠道。
- 当前状态：设计阶段，单一基准已拆分为专题文档；尚未开始编码。
