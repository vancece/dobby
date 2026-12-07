# Otto · 可借鉴的架构决策

> Otto 文档集 · 索引见 [README.md](./README.md)

抄决策不抄实现；选择性采用与明确不借鉴。

## 一、可借鉴的架构决策（抄决策，不抄实现）

口径：以下均为成熟开源项目里已验证的**架构决策**，用 Go clean-room 实现即可，不引入其运行时、不产生代码复用义务、不承担上游版本漂移。

### A. Goose agent harness 内核（最值得抄的三条）

| 借鉴点 | Goose 依据 | 落到本设计 |
|---|---|---|
| **Operation + Step + EffectHandler** | `oi-kit-agent` 状态机骨架；`state_machine_builder.rs` 组装 `MaxTurns` / `Steer` / `Retry` / `Compaction` / `Skill` / `ToolApproval` / `Subagent` / `StopHook` 等 20 个 `ops_*` | `core/loop.go`：Turn 循环写成 Operation 列表，新增行为=加一个 Operation，不改循环 |
| **消息元数据记录操作结论** | `Operation::set_message_meta` / `message_meta`，源码注释明确「从持久化会话重建的 pipeline 得出相同结论」 | `spi/message.schema.json` 的 `metadata.operation_note`；直接决定 checkpoint 回放正确性 |
| **组合式 Inspector 链** | `ToolInspectionManager` 持 `Vec<Box<dyn ToolInspector>>` 顺序执行；`InspectionAction{Allow,Deny,RequireApproval}`；`InspectionResult` 带 reason / confidence / inspector_name / finding_id | `core/inspector.go` + 策略门；Otto 额外定义 `AllowAuto`，四态统一写入 Run decision |

**次要但实用**：工具返回超 200,000 字符写临时文件只回引用（`large_response_handler.rs`，对应上下文预算）；`ApprovalState` 从消息本身重建审批状态而非另存（`tool_confirmation.rs`，呼应单一状态所有者）；用 operation_note 防 `SessionStart` 钩子重复触发（`session_hooks.rs`）；指数退避（`retry.rs`）与 turn-budget 提示（`moim.rs`）。

### B. 其他项目的架构决策

| 来源 | 借鉴 | 落到本设计 |
|---|---|---|
| Goose | `ExtensionConfig` 三型、权限五档、SQLite 会话、MCP + ACP 双协议边界、turn-budget | 插件分类章、`spi/`、策略门 |
| OpenHarness | `engine/` 最小循环（permission → Hook → Execute → Hook）、`BaseChannel` + `MessageBus` + `session_key`、`swarm/` 的 mailbox / permission_sync(leader↔worker 审批) / worktree、`plugin.json` 清单 | 插件分类章、`modules/room`、V1 群聊 |
| VSCode | Contribution Points、Activation Events、`activate/deactivate`、Extension Host 独立进程隔离 | 插件分类章对照表、`spi/plugin.schema.json` |
| Cursor | 官方插件规范六类组件、`permissions.json` 与 `sandbox.json` 职责分离 | 插件分类章、`policy/` 两份 yaml |
| Agent Skills | `SKILL.md` 渐进式披露（元数据约 100 token / 正文 < 5000 token / 资源按需） | `skill` Capability；provider 可随插件分发 |
| MCP | Resources / Prompts / Tools 职责分离；Tool 输入输出 schema 与行为 annotations | Knowledge / Skill / Tool 能力本体与调用契约；annotations 不作安全依据 |
| OpenAI Agents SDK | tools / handoffs / guardrails / trace / eval 闭环；审批作为 paused run 恢复 | invocation、Delegate、Inspector、Run trace 与评测门 |
| jcode / fx | append-only context 保 prefix cache、MCP schema 磁盘缓存、异步握手；单二进制与 ACP 形态目标 | `core/context.go`、轻量预算 |
| QwenPaw / Hermes / jcode | 三层 Markdown 记忆与 digest 分类、`MEMORY.md`(环境事实) 与 `USER.md`(个人偏好) 分离、语义记忆图 + verifier 子 Agent | `modules/memory`、V1 verifier |
| OpenHarness `memory/` | `MemoryScope(private/project/team)` 与 frontmatter 溯源字段、`supersedes` 不静默覆盖、team vault 密钥扫描与路径校验、usage 索引按 60 天清理、注入选择带 freshness | [agent-spi.md](./agent-spi.md) 公共记忆小节 |
| Goose `oi-kit-context-management` | 结构化摘要九类字段、渐进丢弃 tool response 控制压缩成本 | `core/context.go` 三层上下文 |
| hyper-mcp / OpenCrust | WASM 插件热插拔与沙箱 | `wasm` 运行形态（后期） |

### C. 明确不借鉴

不 fork 任何上游仓库，不锁 Rust 1.99 / Python 3.10 等运行时，不复用其提示词、命令集、渠道实现与前端，不把 AI 分类器当安全边界。性能数字多为 README 自测或第三方实测，口径不同只按量级参考。

**许可证**：Otto 自身采用 Apache-2.0。架构借鉴不等于代码复用；但实际依赖、嵌入资源、生成产物、代码片段和商标仍需逐项做许可证与 NOTICE 核查，不能用一句“clean-room”替代依赖合规。

### D. 选择性采用（不要全抄）

**取舍判据**：只有能在[agent-v0.md](./agent-v0.md) 固定问题集与评测门上证明任务质量提升，或直接完成端到端闭环、最小公共记忆、插件与安全阻断项的能力才进 V0；通用性作为架构约束保留，不为「未来可能通用」提前实现。

| 档 | 采用什么 | 落到哪 |
|---|---|---|
| **V0 直接落代码** | Operation + Step + EffectHandler | `core/loop.go` |
| | 消息元数据 `operation_note`（回放正确性） | `spi/message.schema.json` |
| | 组合式 Inspector 链四态（含 `AllowAuto`） | `core/inspector.go` + 策略门 |
| | 最小循环 permission → Hook → Execute → Hook | `core/loop.go` |
| | 本地 CLI 入口 + Session 映射 | `channels/cli` / message schema |
| | 贡献点 / 激活事件 / stdio 插件 / 结构化权限 | [架构](./agent-architecture.md)与[SPI](./agent-spi.md) |
| | `SKILL.md` metadata→正文两级披露、append-only context | V0：`skill` 能力、`core/context.go` |
| | 公共记忆的 scope / 溯源 / 版本 / supersede / revoke | `modules/memory` |
| **V1 再取** | Skill 资源文件第三级披露 | `skill` 能力 |
| | `swarm` 的 mailbox / permission_sync / worktree | 群聊 Room |
| | 自动记忆提炼、私有长期记忆、verifier、冲突合并与遗忘策略 | `modules/memory` |
| | turn-budget、大响应写临时文件只回引用 | 上下文预算 |
| | ACP / MCP 完整边界 | 远程认证与 TLS 时 |
| **后期 / 只留接口** | WASM 插件、评测面板、主动触发、子代理树、recipes | 对应运行形态与类型位 |
| **明确不抄** | 32 万行规模、15 crate 分层、Electron/desktop UI、遥测、上游生态耦合的清单路径、43 工具 / 54 命令集、云端分类器 | — |

