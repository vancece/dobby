# Otto · Agent 能力体系

> Otto 文档集 · 索引见 [README.md](./README.md)

**本文件是主角**：能力本体、每轮能力生命周期、六层体验链路与评测基线。插件协议只是能力的承载方式，不等于能力本身。

## 一、Agent 能力体系

**本章是主角，不是附录。** [目的](./agent-purpose.md)与[场景](./agent-scenarios.md)说明为什么做、做什么；架子、协议、数据所有权与安全等级，都是让这套能力体系可插拔的**底座与护栏**。目的是做一个**体验极致的 Agent**：高效完成专业任务，而不是「为了做 agent 而做 agent」。

**目标函数**：高正确率、少步数、少人工介入、答案可核对。「可接受时延与成本」由固定问题集上的 p50/p95 与 token 预算定义，基线建立后设回归阈值，未实测不宣称达标。通用性、轻量、安全、可回放是**护栏**，不是目标 —— 它们约束「不为了能力破坏架子」，不参与衡量任务完成得好不好。

### 能力与扩展点必须分层

插件可以贡献很多东西，但不是所有贡献点都应直接成为模型可选择的能力：

| 层 | 类型 | 模型是否直接选择 | 说明 |
|---|---|---|---|
| **Agent Capability** | `knowledge` | 间接选择 | 提供事实与证据；操作为 `search` / `fetch` |
| **Agent Capability** | `skill` | 是 | 提供 SOP、前置条件、允许工具与成功判据；按需加载正文 |
| **Agent Capability** | `tool` | 是 | 提供确定性读取或副作用；必须有输入/输出 schema |
| **Agent Capability** | `delegate` | 是，V3 | 把子目标交给专门执行者；必须定义所有权、预算与权限上限 |
| **Extension Contribution** | `channel` / `model.provider` / `hook` / `scheduler` | 否 | 宿主扩展点，由运行时使用，不直接投影给模型 |
| **Configuration Entity** | `agent` | 否 | 可复用配置与能力策略，不是 Capability、进程或状态所有者 |

`Capability Registry` 只保存 **Agent Capability**；宿主扩展点进入 `Contribution Registry`。二者可以由同一插件 manifest 声明、共享生命周期基础设施，但不得共用模型可见性、选择与评测语义。

### CapabilityDefinition：能力的单一事实源

每项 Agent Capability 必须归一成一条 `CapabilityDefinition`，不能只靠插件名和自然语言描述：

| 字段组 | 最小字段 | 用途 |
|---|---|---|
| Identity | `id` / `kind` / `provider` / `version` / `contract_version` | 唯一定位、协商与回放 |
| Discovery | `title` / `description` / `when_to_use` / `when_not_to_use` / `tags` / examples | 候选检索与模型选择 |
| Contract | operations、`input_schema` / `output_schema` / `evidence_schema` / error codes | 调用、校验和错误处理 |
| Behavior | `read_only` / `destructive` / `idempotent` / `open_world` | 门控、审批和重试 |
| Cost | latency、token、调用次数提示 | 候选排序与预算控制；仅作提示，不作安全依据 |
| Requirements | `security_level` / dependencies / data scopes / allowed tools | 资格求交和执行前检查 |
| Visibility | `host_only` / `model_visible`，`always` / `discover` / `defer` | 控制模型工具面与上下文成本 |
| Verification | postconditions、结果校验器、引用规则、fallback | 判断能力是否真的完成目标 |
| Evaluation | fixture cases、成功指标、最近一次回归结果 | 防止描述或实现升级造成能力回退 |

行为 annotations 只作为选择和 UI 提示；来自插件的声明不可信。真实权限仍由宿主 policy、Inspector 与 sandbox 执行。

### Skill 的分期披露模型

Skill 采用 Agent Skills 的目录约定，但权限语义由 Otto 宿主执行：

1. **Metadata 常驻**：只加载 name、description、when/when-not-to-use 与 compatibility，用于候选检索；
2. **Instructions 按需（V1）**：Skill 被选中后才加载 `SKILL.md` 正文；
3. **Resources 后置 V3**：references、scripts、assets 再按正文引用展开。

Skill 声明的 `allowed_tools` 只允许收窄当前 eligible Tool 集，不能授予 Agent 原本没有的 Tool，也不能绕过 Inspector。Skill 选中、正文版本和实际使用 Tool 都写入 Run。

### 每一轮的能力生命周期

以下十步是能力运行的单一真源，所有 Knowledge、Skill、Tool 都必须能映射进去：

1. **Installed**：校验 manifest、版本、来源、契约与平台安全等级；
2. **Eligible**：全局启用集 ∩ Agent 策略 ∩ provider permissions ∩ Channel scope ∩ Session role ∩ Policy，得到资格集；
3. **Candidate**：按任务意图检索能力 metadata，处理同名和多实现者；
4. **Disclosed**：只把候选摘要投影给模型；Skill 正文、Tool schema 和资源按需展开；
5. **Selected**：模型或宿主选中能力，记录候选、入选与拒绝原因；
6. **Authorized**：在执行前完成参数校验、Inspector、审批与安全等级检查；
7. **Invoked**：有界执行，携带 deadline、cancel 与可选 idempotency key；
8. **Verified**：校验 output schema、postcondition、evidence 与引用一致性；
9. **Recorded**：写入 Run 的 capability snapshot、invocation、结果、证据和指标；
10. **Improved**：失败样本进入固定问题集；修改描述、选择策略或实现后跑回归。

不得跳过第 6 步直接执行，也不得把“调用成功”当成“任务完成”。能力是否好用最终由第 8–10 步证明。

### 六层能力链路

| 层 | 解决什么体验问题 | 核心机制 | 可验收指标 | 规划 |
|---|---|---|---|---|
| ① 检索 | 找得到、不塞噪音 | 稀疏 FTS5 + 相关性下限/覆盖率折扣 → 稠密 → RRF 融合 → 重排 → 注入上限 | Recall@k、MRR、noiseRate、引用可核对率 | V0 目标：FTS5 + 引用；其余后置 |
| ② 上下文 | 装得下、不丢关键、不重复付费 | 三层组装 + 结构化压缩 + 预算提示 + append-only prefix 复用 | 压缩后成功率不降、首 token 前本地开销、cache 命中 | V0 目标：三层组装；压缩/预算提示后置 |
| ③ 能力与工具 | 知道有哪些能力、用对工具、按 SOP 做事 | CapabilityDefinition、候选检索、模型投影、defer、`SKILL.md` 三级披露 | 能力选对率、无关能力注入数、SOP 遵循率 | V0：内置 Knowledge；V1：Knowledge/Skill/Tool + 两级披露 |
| ④ 循环 | 少走弯路、知道收尾 | Operation 清单 + 执行前门控 + 最小结果验证 + 收敛判据 | 平均步数、token、任务成功率、空转率 | V0：只读最小循环；V1：完整门控、验证与 checkpoint |
| ⑤ 记忆沉淀 | 越用越好、不重复犯错 | 最小公共记忆、人工批准、注入回放 | 跨会话复用率、错误记忆注入率、版本可回放 | V2：公共记忆与个人连续性 |
| ⑥ 回放评测 | 能定位为什么没做好，能迭代 | Run trace + 固定问题集 + 脚本化评测门 | 评测通过才允许改能力描述、选择策略或实现 | V0：最小问题集；V1：WorkBuddy 基线与发布门 |

**体系化的判据**：不是「有没有这些功能」，而是每一层都能回答「解决哪种退化 → 用什么机制 → 怎么证明变好」。上表指标在固定问题集上测量；V0 记录最小结果与零容忍，V1 增加 WorkBuddy 同题基线、统一 `otto-eval` 与发布 gate，此后修改默认策略或开启新检索后端必须过评测门，V1 起设回归阈值。参照 Goose 20 个 `ops_*` 的思路：把 Agent 在长任务里的每种退化（上下文撑爆、只思考不回答、探索不收敛、工具返回过大、旧证据变噪音）识别出来，做成有阈值、有兜底、可观测的 Operation；V0 的 Operation 清单与阈值在 `core/loop.go` 落地时逐项定义（至少含 `max_turns`、停止判据、deadline、响应字节上限），每项必须有触发条件、上限与兜底。

### 参考与取长补短

**值得抄**（本地源码实证）：Goose `thinking_recovery`（最多 3 次）、`context_relevance`（`KEEP_LAST=6` / `MAX_CANDIDATES=12` / `EXCERPT_CHARS=800`）、`tool_pair_compaction`、`auto_effort`、`stop_hook`、`retry`；`moim.rs` 的 turn-budget 提示；`oi-kit-context-management` 的 `StructuredSummary` 九类字段与 `[0,10,20,50,100]` 渐进丢弃 tool response；`large_response_handler` 超 20 万字符只回引用；`skills/discovery.rs` 的 frontmatter。OpenHarness `services/compact` 的 microcompact → full LLM 结构化摘要 → 超阈值自动触发；`memory/relevance.py` 注入选择带 freshness。**核心是抄「把退化变成 Operation」的方法，不是抄实现。**

**只取思想、不抄**：32 万行 / 15 crate 的规模、54 命令与 TUI、Desktop / ACP / 遥测。两者检索层都偏弱（MCP 工具、grep/ripgrep + ToolSearch），没有稀疏+稠密融合、重排与评测门；回放评测也不成体系。

**我们能赢的地方**：两者都是通用编码助手，Otto 不在工具数量或 UI 上竞争，优势只能来自**领域纵深** —— `repo` Source + 混合检索 + 引用可核对；工程约定与排查 SOP（`CODEBUDDY.md` / `AGENTS.md` / `SKILL.md`）；公共记忆把已确认结论沉淀成可注入、可追责、可回放的知识；Run 全量回放 + 固定问题集评测门让答案质量可度量、可迭代。靶场就是 genie 这类有明确领域语料和工程约定的仓库。**落地路径**：V0 先证明内置 repo Knowledge + 引用可核对；V1 再实现 Knowledge/Skill/Tool 通用平台和发布评测门；V2 加公共记忆与个人助手；V3 加 Delegate/Room 与渠道。稠密检索和重排只在实测证明收益后进入。未走到对应阶段不宣称该项优势。

### Agent 与 Session 的绑定决策

1. Session 创建时绑定不可变的 `agent_id@version`；
2. Run 开始时计算并固化 `capability_snapshot`，包括定义版本、provider、tool schema hash 和有效策略；
3. 运行中的 Registry、Agent 配置或 policy 变化不影响当前 Run；
4. 恢复 Session 默认继续使用原 Agent 版本；升级必须显式执行 `migrate`，并记录旧新版本；
5. 同一 Session 仍为单写者；Room 通过 branch/snapshot 使用它，不复制可写状态。

### 分期评测口径

固定问题集从 genie 真实问题取（门禁规则、路由型排查、代码边界等），同一组题跑 Otto 与 WorkBuddy 基线。每个 case 至少包含 input、允许数据源、期望事实、必需/禁止能力、引用断言和拒答条件。指标统一为正确率、引用可核对率、任务成功率、能力选对率、平均步数/token、人工介入率、Recall@k / noiseRate 和答不上来时不编造。

V0 只建立 10–20 个问题的最小结果记录和零容忍规则；V1 增加 WorkBuddy 同题基线、统一 `otto-eval`、机器可读结果与发布 gate。此后修改 CapabilityDefinition、候选排序、Tool schema、Skill 内容、默认策略或检索后端时必须回归。详细分期见 [agent-roadmap.md](./agent-roadmap.md)，V0 判据见 [agent-v0.md](./agent-v0.md)。
