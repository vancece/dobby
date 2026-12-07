# Otto 文档集

> 2026-12-07 · 开源 Agent 项目 · Apache-2.0 · 索引与决策摘要

## 项目简介

Otto 是一个本地优先的个人 Agent。第一阶段聚焦仓库问答和问题排查，要求答案准确、来源可核验，并在证据不足时明确拒答。后续版本再逐步加入插件、记忆、个人事务和群聊。

## 文档索引（技术细节只在对应文档保留一份）

| 文档                                               | 负责                                                |
| ------------------------------------------------ | ------------------------------------------------- |
| [agent-purpose.md](./agent-purpose.md)           | 项目目标、开发原则与范围边界                                     |
| [agent-capability.md](./agent-capability.md)     | Agent 能力的定义、选择、调用与效果评测                                |
| [agent-scenarios.md](./agent-scenarios.md)       | 单会话、个人助手和群聊场景对应的架构要求                               |
| [agent-architecture.md](./agent-architecture.md) | 代码分层、数据所有权、目录结构和插件分类                              |
| [agent-spi.md](./agent-spi.md)                   | V1 插件协议、能力调用格式，以及 V2 公共记忆规则                        |
| [agent-security.md](./agent-security.md)         | 威胁模型、S0/S1/S2、能力调用分级与审批、审批自动模式、客户端设置 mode         |
| [agent-roadmap.md](./agent-roadmap.md)           | V0–V3 的开发顺序、版本范围与完成条件                                |
| [agent-v0.md](./agent-v0.md)                     | V0 仓库助手的范围和验收要求                                     |
| [agent-references.md](./agent-references.md)     | 可借鉴的架构决策、明确不借鉴、选择性采用                              |

## 决策摘要

- 优先保证任务效果：答案准确、步骤受控、减少不必要的用户介入，并确保引用可核验。
- 用真实问题评测：先建立 genie 问题集，V1 再加入 WorkBuddy 同题基线。
- Agent 能力分为 Knowledge、Skill、Tool 和 Delegate；渠道、模型接入等属于运行时扩展，不让模型直接选择。
- Session 保存会话状态，插件保存自己的数据，二者不共用数据库。
- 使用 Go 和内嵌 SQLite；能用成熟库解决的事情不自己重写。
- 开发顺序：V0 仓库助手，V1 插件和能力平台，V2 记忆与个人助手，V3 群聊和外部渠道。
- 当前状态：设计阶段，单一基准已拆分为专题文档；尚未开始编码。
