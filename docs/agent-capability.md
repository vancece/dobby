# Dobby · Agent 能力体系

> Dobby 文档集 · 索引见 [README.md](./README.md)

本文定义 Agent 的能力类型、每轮的能力选择与调用流程，以及能力效果的评测方式。插件是能力的交付方式之一，不等同于能力本身。

## 一、Agent 能力体系

Dobby 的实际体验取决于四项核心行为：找到相关知识、选择合适工具、遵循正确流程，并在满足完成条件时及时收敛。协议、存储和沙箱为这些行为提供运行基础与安全边界。

我们关注四件事：答案是否正确、用了多少步骤、需要用户介入多少次、结果能否核对。延迟和 token 成本在固定问题集上实际测量，建立基线后再设置回归阈值。通用性、轻量、安全和可回放属于基本约束，不能拿它们代替任务效果。

### 先分清“Agent 能力”和“运行时扩展”

插件可以贡献很多东西，但不是所有贡献点都应直接成为模型可选择的能力：

| 层 | 类型 | 模型是否直接选择 | 说明 |
|---|---|---|---|
| **Agent Capability** | `knowledge` | 间接选择 | 提供相对稳定的资料与事实，例如文档库、公共记忆和人工维护的仓库地图 |
| **Agent Capability** | `skill` | 是 | 提供 SOP、前置条件、允许工具与成功判据；按需加载正文 |
| **Agent Capability** | `tool` | 是 | 提供确定性动作；V0 先有固定的内置 repo Tool，V2 才开放通用只读 Tool 平台，V3 允许受控副作用 |
| **Agent Capability** | `delegate` | 是，V2 受限开放 | 把边界明确的子目标交给独立执行者；必须定义所有权、预算、工作区与权限上限 |
| **Extension Contribution** | `channel` / `model.provider` / `hook` / `scheduler` | 否 | 宿主扩展点，由运行时使用，不直接投影给模型 |
| **Configuration Entity** | `agent` | 否 | 可复用配置与能力策略，不是 Capability、进程或状态所有者 |

`Capability Registry` 只保存 **Agent Capability**；宿主扩展点进入 `Contribution Registry`。二者可以由同一插件 manifest 声明、共享生命周期基础设施，但不得共用模型可见性、选择与评测语义。

V0 的 `repo.search/read` 是 `host:repo` 内置只读 Tool，直接由模型调用，但不依赖 V2 的动态 Registry、插件或通用 Tool 安装能力。V1 的 `repo.route` 是宿主编排：每个新 turn 固定调用一次，不进入模型 `disclosed/selected`，也不计模型 Tool 步。详细边界见 [仓库工具与检索索引](./agent-retrieval.md)。

### CapabilityDefinition：能力的完整定义

每项 Agent Capability 都要有一条 `CapabilityDefinition`。只给一个插件名或一段模糊介绍不够，至少要说明下面这些信息：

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

Skill 采用 Agent Skills 的目录约定，但权限语义由 Dobby 宿主执行：

1. **Metadata 常驻**：只加载 name、description、when/when-not-to-use 与 compatibility，用于候选检索；
2. **Instructions 按需（V2）**：Skill 被选中后才加载 `SKILL.md` 正文；
3. **Resources 后置 V4**：references、scripts、assets 再按正文引用展开。

Skill 声明的 `allowed_tools` 只允许收窄当前 eligible Tool 集，不能授予 Agent 原本没有的 Tool，也不能绕过 Inspector。Skill 选中、正文版本和实际使用 Tool 都写入 Run。

### 不要混用 Rule、Skill、Tool、Delegate 和 Mode

这五个概念解决的是不同问题。把它们都做成“工具”会让选择、权限和评测失去边界：

| 概念 | 回答的问题 | 运行方式 | 分期 |
|---|---|---|---|
| **Rule** | 哪些约束始终或在特定目录下适用 | 宿主按 scope 和来源装配进上下文，不产生一次 capability invocation | V0 读取仓库规则；V1 补齐来源、优先级与冲突记录 |
| **Skill** | 这类任务应按什么步骤完成 | 候选命中后披露正文，可进一步收窄允许使用的 Tool | V2 |
| **Tool** | 需要执行哪个确定性动作 | 带输入/输出 schema 的一次调用，经过授权、执行和验证 | V0 固定 repo Tool；V2 通用只读 Tool；V3 开放受控副作用 |
| **Delegate** | 是否值得把子任务交给独立上下文执行 | 宿主创建 Child Session / Run，完成后只回传结构化结果 | V2 只读同步；V3 再扩展后台执行与 worktree 写隔离 |
| **Mode** | 当前处于规划、执行还是恢复工作方式 | 映射为 Run 状态与宿主策略，不是持久化状态枚举，也不进入 Capability Registry | 随运行时逐步完善 |

Rule 不是安全边界。必须强制执行的限制应写入 policy、Inspector 或 sandbox，而不是依赖模型遵守一段文字。Mode 也不是一个新 Agent；它只改变当前 Run 允许进行的阶段和动作。

### Delegate：独立上下文，不转移最终责任

Dobby 的委派不是让多个 Agent 共享一份聊天记录。父 Agent 持有原任务和最终责任；Delegate 只承接一项有完成条件的子任务：

```text
父 Run → TaskSpec → Child Session / Run → ResultEnvelope → 父 Run 验证并整合
```

`TaskSpec` 至少包含：任务目标、验收条件、输入 evidence 引用、允许的 Agent profile、Capability allowlist、workspace access、工作区引用、预算、deadline 和取消策略。`ResultEnvelope` 至少包含：状态、结论摘要、claims/evidence、artifact refs、变更引用、验证结果、未解决项和用量。

委派遵守以下所有权规则：

1. Child Session 有独立上下文和消息历史，不继承父会话全文；父 Run 只传递 TaskSpec 明确列出的证据与约束；
2. Child Run 不能写父 Session；其 ResultEnvelope 作为 `delegate.task` 的结果，由父 Session 的单写者提交；
3. 子任务的有效权限是父 Run snapshot、子 Agent 策略、TaskSpec allowlist 与宿主 policy 的交集，只能收窄；
4. 父 Run 负责处理多个结果的冲突、执行最终验证并向用户作出承诺；子 Agent 不能直接改变全局计划；
5. 子 Agent 不能直接批准自己的动作，也不能直接写公共记忆；V3 起最多提出 memory proposal，由既有审批链处理；
6. 大型搜索结果和日志保存为 artifact，ResultEnvelope 只带摘要与引用，不把子会话全文重新塞回父上下文。

V2 只提供宿主持有的 `delegate.task`，以及 `repo-explorer`、`evidence-reviewer` 两个只读 Agent profile：同步执行、最大深度一层、同一父 Run 最多一个在跑子任务，不提供后台任务或并行写入。V3 在评测证明有价值后再加入后台状态、异步取消/恢复、并行只读任务，以及基于独立 worktree / branch 的可写子任务。这里的 `evidence-reviewer` 只复核一次子任务结果，与 V3 以后可能用于记忆治理的 verifier 无关。

### 每一轮的能力生命周期

Knowledge、Skill、Tool 和 Delegate 最终都走同一套 invocation 记录与验证流程。V0 repo Tool 的 Installed/Eligible/Candidate 是固定宿主配置，不需要动态发现；V2 通用 Registry 才实现完整生命周期。Delegate 的 Invoked 阶段由宿主创建 Child Session / Run，Verified 阶段校验 ResultEnvelope 和其中的 evidence：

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

第 6 步的授权不能跳过。“调用返回成功”也不等于任务已经完成，还要检查结果、保存证据，并通过评测观察长期效果。

### 把“好用”拆成七个具体问题

| 层 | 解决什么体验问题 | 核心机制 | 可验收指标 | 规划 |
|---|---|---|---|---|
| ① 检索 | 提升召回、先找对 owner 并控制噪声 | 内置 Tool 的 path/exact live fallback + 异步 FTS；V1 加 owner registry、宿主 `repo.route` 与 scoped Rule | owner 命中率、错误架构进入率、Recall@k、noiseRate、引用可核对率、索引前可用性 | V0：Tool + 异步索引；V1：route 与领域路由 |
| ② 上下文 | 保留关键信息并控制上下文成本 | 三层组装 + 大结果 artifact + 收尾预算投影；后续加入结构化压缩与 prefix 复用 | artifact 合规率、压缩后成功率、首 token 前本地开销、cache 命中 | V0：三层组装 + artifact + 收尾预算投影；压缩/prefix 复用后置 |
| ③ 能力与工具 | 知道有哪些能力、用对工具、按 SOP 做事 | CapabilityDefinition、候选检索、模型投影、defer、`SKILL.md` 分级披露 | 能力选对率、无关能力注入数、SOP 遵循率 | V0：固定内置 repo Tool；V2：插件 SPI、Knowledge/Skill/通用 Tool |
| ④ 循环 | 减少无效探索并及时收敛 | Operation 清单 + 执行前门控 + 最小结果验证 + 收敛判据 | 平均步数、token、任务成功率、空转率 | V0：只读最小循环；V1：Claim gate；V2：Inspector 与 checkpoint |
| ⑤ 记忆沉淀 | 跨会话复用已确认信息 | 最小公共记忆、人工批准、注入回放 | 跨会话复用率、错误记忆注入率、版本可回放 | V3：公共记忆与个人连续性 |
| ⑥ 委派 | 隔离高噪声探索并让独立验证可复用 | TaskSpec、Child Run、ResultEnvelope、权限求交与父级验收 | 委派收益率、结果采纳率、父上下文节省、重复探索率 | V2：同步只读；V3：后台执行与 worktree 写隔离 |
| ⑦ 回放评测 | 能定位为什么没做好，能迭代 | Run trace + 固定问题集 + 脚本化评测门 | 评测通过才允许改能力描述、选择策略或实现 | V0：最小问题集；V1：WorkBuddy 基线与发布门 |

每一层都要明确三个方面：需要解决的问题、采用的机制和可验证的指标。V0 记录最小结果和安全底线；V1 加入 WorkBuddy/Cursor 公平基线、统一的 `dobby-eval` 和发布检查。此后修改默认策略或检索后端均需执行回归评测。

长任务常见的问题包括：上下文过长、模型一直分析却不回答、探索不收敛、工具返回太大、旧证据干扰当前任务。可以参考 Goose 的做法，把每类问题做成独立 Operation，并为它写清触发条件、上限和失败后的处理方式。V0 至少要定义 `max_steps`、停止条件、deadline 和响应大小上限。

Run 状态、历史提交点、取消对账、artifact、owner 路由和 claim/evidence 判定统一见 [运行时契约](./agent-runtime.md)，Capability 实现不得另建一套状态。

### 参考与取长补短

下面这些做法值得参考：

- Goose 把“思考卡住、上下文过长、工具结果太大、任务不收敛”等问题拆成独立 Operation；
- Goose 的 `MaxTurnsOperation::moim_parts` 会根据剩余轮次提醒模型收尾；
- Goose 的 context management 使用结构化摘要；渐进式丢弃旧 tool response 主要参考 OpenHarness 的 microcompact；
- 大响应不直接塞回上下文，而是落盘后只返回引用；
- Agent Skills 通过 frontmatter 先暴露少量 metadata，需要时再加载正文；
- OpenHarness 先做轻量压缩，超过阈值后再做完整结构化摘要，记忆检索还会考虑新鲜度。
- Cursor 让 Subagent 使用独立 context window，只向父 Agent 返回结果；并把 Rules、Skills、Tools、Subagents、Modes 和 worktree 隔离为不同职责。

这里借鉴的是“将常见退化拆分处理”的方法，不直接复用具体实现和默认参数。

不采用它们庞大的工程规模、完整命令集、TUI、Desktop、遥测和生态绑定。检索与评测也会按 Dobby 自己的问题集重新设计。

### Dobby 的初期重点

Dobby 不和通用编码助手比工具数量或界面。它先把仓库知识和工程约定用好：检索结果带可核对引用，能把 `CODEBUDDY.md`、`AGENTS.md` 作为 Rule 按 scope 装配，并把 `SKILL.md` 作为可检索资料或后续 Skill 处理。genie 这类有大量工程文档和约定的仓库正好适合作为测试场景。

实现顺序是：V0 做可信仓库基础，包括立即可用的内置 `repo.search/read`、后台 FTS、基础 Rule、5 个 smoke 与 retrieval probes；V1 做领域仓库助手，包括 owner registry、宿主 `repo.route`、结构化 Claim gate、15–20 个 incident 与消融；V2 做能力平台，包括插件 SPI、Knowledge/Skill/通用只读 Tool、checkpoint/Inspector 和同步只读 Delegate；V3 做个人助手，包括公共记忆、Effects、后台 Delegate 与 worktree 写隔离；V4 再做 Room、群聊和外部渠道。稠密检索与重排等优化，等实际数据表明确有收益再做。

### Agent 配置与 Session 的关联

1. Session 创建时绑定不可变的 `agent_id@version`；
2. V0 Run 开始时只固化最小运行上下文：Agent / 模型 / 提示版本、repo readiness、可选 generation、Rule 策略和实际 invocation；V2 起再计算完整 `capability_snapshot`，包括 eligible/disclosed/selected、定义版本、provider、tool schema hash 和有效策略；
3. 运行中的 Registry、Agent 配置或 policy 变化不影响当前 Run；
4. 恢复 Session 默认继续使用原 Agent 版本；升级必须显式执行 `migrate`，并记录旧新版本；
5. 同一 Session 仍为单写者；Room 通过 branch/snapshot 使用它，不复制可写状态。

### 分版本评测要求

固定问题集从 genie 真实问题取（门禁规则、路由型排查、代码边界等），同一组题跑 Dobby 与 WorkBuddy 基线。每个 case 至少包含 input、expected owner、权威/禁止入口、必须命中的 Rule、允许数据源、期望 Claim、必需/禁止能力、引用断言、拒答类型和 artifact 行为。指标统一为正确率、owner 命中率、错误架构进入率、Rule 遵循率、Claim-evidence 完整率、引用可核对率、任务成功率、能力选对率、平均步数/token、人工介入率、Recall@k / noiseRate 和拒答分类准确率。

V0 先建立 5 个 smoke case、10–15 个 identifier/path retrieval probe 和安全底线。V1 再扩展到 15–20 个真实 incident，加入 domain/generic 消融、WorkBuddy/Cursor 公平基线、统一的 `dobby-eval`、机器可读结果和发布检查。

V1 之后，只要修改 CapabilityDefinition、候选排序、Tool schema、Skill 内容、默认策略或检索后端，都要重新跑评测。版本边界见 [版本路线与验收](./agent-roadmap.md)，仓库检索、Rule 与路由细节以 [仓库 Provider 契约](./agent-repo.md) 为事实源，case、指标、消融和发布门以 [评测与发布门](./agent-evaluation.md) 为事实源；V0 落地要求见 [agent-v0.md](./agent-v0.md)。
