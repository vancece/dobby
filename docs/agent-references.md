# Dobby · 可借鉴的架构决策

> Dobby 文档集 · 索引见 [README.md](./README.md)

这篇记录 Dobby 从哪些项目借鉴了什么，以及哪些部分明确不采用。目的是留下设计依据，不是给项目堆一串名字。

## 一、采用的设计思路

下面借鉴的是设计方法，不是代码。Dobby 会用 Go 重新实现，不引入这些项目的运行时，也不会复制提示词、命令集或产品界面。

### A. Goose 中最值得参考的三点

| 借鉴点 | Goose 依据 | 落到本设计 |
|---|---|---|
| **Operation + Step + EffectHandler** | `oi-kit-agent` 状态机骨架；`state_machine_builder.rs` 组装 20+ 个 Operation，其中约 18 个来自 `ops_*.rs`，包括 `MaxTurns` / `Steer` / `Retry` / `Compaction` / `Skill` / `ToolApproval` / `Subagent` / `StopHook` | `core/loop.go`：Turn 循环写成 Operation 列表，新增行为=加一个 Operation，不改循环 |
| **消息元数据记录操作结论** | `Operation::set_message_meta` / `message_meta`，源码注释明确「从持久化会话重建的 pipeline 得出相同结论」 | `spi/message.schema.json` 的 `metadata.operation_note`；直接决定 checkpoint 回放正确性 |
| **组合式 Inspector 链** | `ToolInspectionManager` 持 `Vec<Box<dyn ToolInspector>>` 顺序执行；`InspectionAction{Allow,Deny,RequireApproval}`；`InspectionResult` 带 reason / confidence / inspector_name / finding_id | `core/inspector.go` + 策略门；Dobby 额外定义 `AllowAuto`，四态统一写入 Run decision |

**次要但实用**：工具返回超 200,000 字符写临时文件只回引用（`large_response_handler.rs`，对应上下文预算）；`ApprovalState` 从消息本身重建审批状态而非另存（`tool_confirmation.rs`，呼应单一状态所有者）；用 operation_note 防 `SessionStart` 钩子重复触发（`session_hooks.rs`）；provider 指数退避位于 `oi-kit-provider-types/src/retry.rs`，turn-budget 提示位于 `MaxTurnsOperation::moim_parts`。`ops_retry.rs` 处理 recipe retry，不应与 provider 退避混写。

### B. 其他项目的架构决策

| 来源 | 借鉴 | 落到本设计 |
|---|---|---|
| Goose | `ExtensionConfig` 三型、SQLite 会话、MCP + ACP；仓库探索使用 tree → shell `rg` → `cat/sed`，并按需用 tree-sitter analyze，不等待或持久化全仓索引 | 插件分类、策略门、repo Tool 无索引基线 |
| OpenHarness | `grep/glob/read_file/bash` 结构化工具；`rg` 优先、Python fallback；最小循环、MessageBus、swarm/worktree | repo Tool 降级、插件分类、`modules/room` |
| VSCode | Contribution Points、Activation Events、`activate/deactivate`、Extension Host 独立进程隔离 | 插件分类章对照表、`spi/plugin.schema.json` |
| Cursor | Rules / Skills / Tools / Subagents / Modes 职责分离；仓库通过 Search/Read Tool 按需访问；Instant Grep 本地增量索引只做加速并可退回普通搜索 | repo Tool 与异步索引、V2 `delegate.task`、V3 worktree |
| Agent Skills | `SKILL.md` 渐进式披露（元数据约 100 token / 正文 < 5000 token / 资源按需） | `skill` Capability；provider 可随插件分发 |
| MCP | Resources / Prompts / Tools 职责分离；Tool 输入输出 schema 与行为 annotations | Knowledge / Skill / Tool 能力本体与调用契约；annotations 不作安全依据 |
| OpenAI Agents SDK | tools / handoffs / guardrails / trace / eval 闭环；审批作为 paused run 恢复 | invocation、Delegate、Inspector、Run trace 与评测门 |
| jcode / fx | append-only context 保 prefix cache、MCP schema 磁盘缓存、异步握手；单二进制与 ACP 形态目标 | `core/context.go`、轻量预算 |
| QwenPaw / Hermes / jcode | 三层 Markdown 记忆与 digest 分类、`MEMORY.md`(环境事实) 与 `USER.md`(个人偏好) 分离、语义记忆图 + verifier 子 Agent | `modules/memory`、V3 起按数据逐项采用 |
| OpenHarness `memory/` | `MemoryScope(private/project/team)` 与 frontmatter 溯源字段、team vault 密钥扫描与路径校验、usage 索引按 60 天清理、注入选择带 freshness；`supersedes` 主要是 metadata，Dobby 需自行实现过滤与撤回语义 | [agent-spi.md](./agent-spi.md) 公共记忆小节 |
| Goose `oi-kit-context-management` + OpenHarness microcompact | Goose 提供结构化摘要；渐进丢弃旧 tool response 主要来自 OpenHarness microcompact | `core/context.go` 三层上下文 |
| hyper-mcp / OpenCrust | WASM 插件热插拔与沙箱 | `wasm` 运行形态（后期） |

Cursor 相关判断以官方文档为准：[Search / Instant Grep](https://cursor.com/docs/agent/tools/search)、[Agent overview](https://cursor.com/docs/agent/overview)、[Subagents](https://cursor.com/docs/agent/subagents)、[Rules](https://cursor.com/docs/context/rules) 和 [Worktrees](https://cursor.com/docs/configuration/worktrees)。Dobby 只采用公开的职责、工具和增量模型，不用旧的远端 embedding 方案推断当前实现。

### C. 明确不采用的部分

不 fork 任何上游仓库，不锁 Rust 1.99 / Python 3.10 等运行时，不复用其提示词、命令集、渠道实现与前端，不把 AI 分类器当安全边界。性能数字多为 README 自测或第三方实测，口径不同只按量级参考。

**许可证**：Dobby 自身采用 Apache-2.0。架构借鉴不等于代码复用；但实际依赖、嵌入资源、生成产物、代码片段和商标仍需逐项做许可证与 NOTICE 核查，不能用一句“clean-room”替代依赖合规。

### D. 分版本采用

V0 只加入可信运行和基础仓库检索。V1 建领域路由与评测优势，插件平台、公共记忆和协作分别放到 V2、V3、V4。一个做法即使在其他项目里很好，也要等 Dobby 的真实问题和评测说明它有用后再引入。

| 档 | 采用什么 | 落到哪 |
|---|---|---|
| **V0 可信仓库基础** | 最小只读 Run 状态机、attempt owner、历史唯一提交点与取消对账 | `core/loop.go` + `core/run.go` |
| | 本地 CLI 入口 + Session 映射 | `channels/cli` / message schema |
| | 内置 `repo.search/read` Tool + 无索引 fallback + 后台 FTS + artifact | [agent-retrieval.md](./agent-retrieval.md) + 进程内 repo provider |
| **V1 领域仓库助手** | `repo.route`、owner registry、结构化 Claim gate、incident suite、领域配置消融 | 进程内 repo provider + `eval/` |
| **V2 能力平台** | Operation / Step、Inspector 四态、stdio 插件、结构化权限、Skill/Tool、同步只读 Delegate | `core/` + `spi/` |
| **V3 个人助手** | 公共记忆 scope / 溯源 / 版本 / supersede / revoke；受控后台 Delegate 与 worktree | `modules/memory` + `core/delegate.go` |
| **V4 协作与渠道** | mailbox / permission_sync、Room 复用 Delegate、远程认证与 TLS | Room 与外部 Channel |
| **后期 / 只留决策** | WASM 插件、评测面板、向量检索、自生成插件、recipes | 出现真实收益后再设计 |
| **不采用** | 32 万行规模、15 crate 分层、Electron/desktop UI、遥测、上游生态耦合的清单路径、43 工具 / 54 命令集、云端分类器 | — |

