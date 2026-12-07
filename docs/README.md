# Otto 文档集

> 2026-12-07 · 开源 Agent 项目 · Apache-2.0 · 索引与决策摘要

## 一句话

以**任务完成质量**为目标函数，用六层能力链路把真实专业任务做对；通用架子是底座，安全靠最小权限、隔离与审批，性能靠测量。

## 文档索引（技术细节只在对应文档保留一份）

| 文档                                               | 负责                                                |
| ------------------------------------------------ | ------------------------------------------------- |
| [agent-purpose.md](./agent-purpose.md)           | 目的、设计目标、第一原则、明确不做、分期、一句骨架                         |
| [agent-capability.md](./agent-capability.md)     | **主角**：能力本体、每轮十步生命周期、六层体验链路、Agent/Session 绑定与评测基线 |
| [agent-scenarios.md](./agent-scenarios.md)       | 预期使用场景、场景倒逼的架构决策、Room 架构契约                        |
| [agent-architecture.md](./agent-architecture.md) | 能力范围、架子与插槽、语言与形态、第三方库、数据库与知识库口径、目录骨架、插件分类         |
| [agent-spi.md](./agent-spi.md)                   | V1 插件 SPI、能力投影与调用信封，以及 V2 记忆语义                    |
| [agent-security.md](./agent-security.md)         | 威胁模型、S0/S1/S2、能力调用分级与审批、审批自动模式、客户端设置 mode         |
| [agent-roadmap.md](./agent-roadmap.md)           | **V0–V3 分期、每版范围、明确不做与独立出口**                       |
| [agent-v0.md](./agent-v0.md)                     | 收窄后的 V0 仓库问答纵向闭环与验收                               |
| [agent-references.md](./agent-references.md)     | 可借鉴的架构决策、明确不借鉴、选择性采用                              |

## 决策摘要

- 目标函数：高正确率、少步数、少人工介入、答案可核对；通用性/轻量/安全/可回放是护栏。
- 尺子：固定问题集（genie 真实问题）+ WorkBuddy 基线 + 评测门；基线未建立前不宣称「比 WorkBuddy 优秀」。
- 能力：Knowledge / Skill / Tool / Delegate 与宿主扩展点分层；installed → eligible → candidate → disclosed → selected → authorized → invoked → verified → recorded → improved。
- 架子：版本化 `spi/` 协议、Capability / Contribution 双 Registry、独立进程插件、Session 唯一状态所有者、三库唯一所有权、S0–S2 安全等级。
- 语言与形态：Go + `modernc.org/sqlite`（纯 Go 零 CGO），`agentd` 单二进制，成熟第三方库优先。
- 分期：V0 证明仓库任务价值；V1 证明能力平台通用性；V2 加公共记忆与个人助手；V3 实现 Room、Delegate 与外部渠道。
- 当前状态：设计阶段，单一基准已拆分为专题文档；尚未开始编码。
