# Dobby · 架构与形态

> Dobby 文档集 · 索引见 [README.md](./README.md)

本文说明代码分层、数据所有权、插件接入方式及各模块之间的依赖边界。

## 一、能力范围

| 能力域 | 形态 | 具体功能 | 落点 |
|---|---|---|---|
| 运行时 | 内核 | Session / Run / Turn 状态机、attempt owner、历史唯一提交点、取消与 ToolFinalization、模型网关与流式投影；checkpoint V2 引入 | `core/`；契约见 [agent-runtime.md](./agent-runtime.md) |
| 协议与注册 | 内核 | V0 提供 agent / message / run schema；V2 增加 plugin / capability schema、双 Registry、能力协商与 `origin` / `provenance` | `spi/` + `core/registry` |
| 插件生命周期 | 内核 | V2：握手、调用、取消、超时强杀、崩溃隔离、停止与版本校验；心跳、流式背压、自动重启和远程插件后置 | `core/pluginhost` |
| 安全治理 | 内核横切 | 结构化能力授权、OS 沙箱、人工审批、审计、凭据 broker；默认拒绝、审批超时即拒绝 | `policy/` + `sandbox/` |
| 上下文 | 内核 | Rule、稳定指令、任务消息与证据按需组装；V2 起 Skill 正文与 Tool schema 延迟披露；Session 保持单一写入者 | `core/context` |
| 委派 | V2 内核能力 | `delegate.task` 创建独立 Child Session / Run；V2 只读同步，V3 增加后台执行与独立 worktree / branch | `core/delegate.go` |
| 个人助手 | V3 系统能力 | 跨会话偏好与待办、持久调度、主动提醒、日常事务编排 | `modules/assistant` + 插件 |
| 仓库访问 | 内置 Tool → Capability 插件 | V0 提供立即可用的 `repo.search/read` 与异步索引；V1 增加宿主 `repo.route`、owner 与 Claim；V2 迁为外部插件 | `core/repo` → `plugins/repo` |
| 记忆 | V3 系统能力 + 后续治理 | 最小公共记忆：显式提议/批准、scope、溯源、版本、撤回与注入回放；自动提炼、私有长期记忆和 verifier 按实测后置 | `modules/memory` |
| 协作 | V4 系统能力 | Room、participant、MessageBus、策略求交与轮次上限；可复用 Delegate，但 Session 仍为状态所有者 | `modules/room` |
| 多模态输入 | 后续插件 | 图片、文件、PDF 解析；OCR 按需开启；媒体落盘与脱敏 | `plugins/input-*` |
| **仓库知识库** | **内置 provider → 插件** | 通用仓库契约：扫描语料、工程约定与两层 ignore；V2 迁外部插件 | `core/repo.go` → `plugins/repo/` |
| **企业微信机器人** | **V4 插件（平级）** | 统一 `Message` 与 `session_key`；与 CLI、Web 渠道同级 | `plugins/channel-wecom/` |
| 其他渠道 | V4 插件（平级） | CLI、Web 等 | `plugins/channel-*` |
| 部署 | 配置 | launchd / systemd、认证与 TLS、来源白名单；平台差异由配置吸收 | `deploy/` |

内置能力和外部插件使用同一份 Capability 契约，区别只是外部插件还要通过版本化通信协议。

Knowledge、Skill、Tool、Delegate 是 Capability 类型；V2 起由完整 Registry 管理。V0 的 `host:repo` Tool 使用固定注册，不依赖动态插件平台。Channel、Model Provider、Hook、Scheduler 放进 Contribution Registry。Agent 本身只是一份配置。

五个阶段保持单向增量：V0 建立 runtime 与 `repo.search/read`；V1 增加 `repo.route`、owner、Claim 和 eval；V2 引入 plugin SPI、Skill / Tool、checkpoint / Inspector 与只读 Delegate；V3 增加 memory、assistant、后台 Delegate 和 worktree；V4 再引入 Room 与 channel。

### 委派不是共享会话，也不是群聊

V2 的 `delegate.task` 是宿主持有的编排能力，不允许插件自行创建不受控的 Agent 进程。一次委派创建一个独立 Child Session / Run，并通过两份版本化数据交换：

- `TaskSpec`：目标、验收条件、证据引用、允许的 child Agent、Capability allowlist、workspace access、workspace、预算、deadline 与取消策略；
- `ResultEnvelope`：状态、摘要、claims/evidence、artifact refs、变更引用、验证结果、未解决项与用量。

父 Session 不与 Child Session 共享可写消息历史；Child Session 同样遵守单写者和单 active Run。Child Run 完成后，`ResultEnvelope` 作为一次 Delegate invocation 的结果，由父 Session 单写者提交。父 Agent 保留最终决策、冲突处理、验证和用户承诺。Child Run 使用新的 `run_id`，通过 `parent_run_id`、同一 root trace 与 invocation id 关联；迟到结果必须核对父 Run attempt，不匹配时只追加 `discarded_callback(reason=stale_owner)` 审计，不能提交 ResultEnvelope 或覆盖父状态。

V2 只允许同步、只读、最大一层委派。V3 才加入后台状态、并行任务，以及可写任务的独立 worktree / branch。Room 是 V4 的长期参与者和消息编排容器，可以调用 Delegate，但不能把一次性 Child Run 当作 participant，也不能让 Room 成为第二个 Session 写入者。

### 内核与可替换实现的边界

内核只保留所有场景都需要的机制，具体功能通过内置 provider 或插件提供：

| 组成 | 内容 | 是否可插拔 |
|---|---|---|
| **最小内核** | Session / Run / Turn、模型网关、上下文组装、策略、验证与审计；V2 增加 checkpoint、Inspector 与双 Registry | 自带，不插拔 |
| **统一插槽协议** | V2 起提供版本化 schema、能力协商、stdio / JSON-RPC、取消与超时、`origin` / `provenance`、审批链 | 自带，不插拔 |
| **内置入口与能力** | V0 的 CLI Contribution 与 `host:repo` 只读 Tool；使用进程内接口，不走 IPC | 默认随发行版提供 |
| **外部插件** | V2 起把 repo 等 provider 迁到独立进程；V4 接企微/Web Channel | 独立产物，按需启动 |

通用机制位于内核，具体实现位于 provider 或插件。内核负责能力发现、授权和调用，但不包含企微、特定仓库、PDF 或某种向量库的业务逻辑。插件默认不常驻，按需启动。“热注销”指停止插件进程并从 Registry 移除能力，不涉及在 daemon 进程中卸载动态库。

未来系统可以辅助生成配置或插件工程，但生成、构建、安装与启用属于四个独立阶段。生成物必须经过契约校验、来源记录、人工批准和隔离试运行，不得直接修改内核。V2 仅支持人工安装插件，不实现自动生成。

## 二、语言与形态

Go。`agentd` 单二进制 + 内嵌 SQLite；Mac 本地跑通，同一代码库分别构建 Mac/Linux 发布产物。外部进程插件作为独立产物分发。

轻量预算先作为观测项：发布体积、冷/暖启动、空闲与稳态 RSS、常驻进程数、插件拉起耗时。指标在基准实现测量后再设门槛。**不为代码行数设硬指标**；只要求职责单一、可读可改。

### 能用成熟库就不要重写

SQLite、配置解析、schema 校验、CLI 等通用问题交给成熟库。Dobby 自己实现的是项目特有的部分：Operation 状态机、SPI、Registry、能力选择、插件生命周期、权限检查、结果验证和回放。

| 领域 | 处理原则 |
|---|---|
| SQLite 驱动与迁移、FTS5 | `modernc.org/sqlite`（纯 Go 转译、无 CGO、**FTS5 内置编译**）+ 成熟迁移库；`CGO_ENABLED=0` 构建，避开 `mattn/go-sqlite3` 的 CGO |
| JSON-RPC / schema 校验 / YAML 配置 | 现成编解码与校验库，不手写解析器 |
| CLI 框架、HTTP/SSE 辅助、重试/限流/退避、token 估算 | 优先标准库，其次活跃维护的小依赖 |
| OS 隔离（Landlock 等） | 使用成熟绑定，不自己封装系统调用 |
| 测试与契约校验 | `testing` + 现成断言/schema 工具 |

依赖优先选择标准库、纯 Go 和无 CGO 的实现。可以引入进程内库，但不能要求用户额外维护常驻服务。每个依赖都要检查许可证、NOTICE 和商标要求，并记入依赖清单。库的具体类型只留在 `core/store`、`core/pluginhost` 等边界模块中，不要泄漏到 `spi/`。

引入库会增加发布体积和依赖数量，但通常比自己重写通用组件更省代码，也更可靠。体积和内存按 [V0 性能基线](./agent-v0.md) 实际测量，不为了少一个依赖重复造轮子。

数据库使用内嵌 SQLite。Session、公共记忆和 repo 索引分别保存在三个文件里，每个文件只有一个写入者，具体见下一节。

驱动使用 `modernc.org/sqlite`。它是纯 Go 实现，内置 FTS5，不需要 C 工具链，Mac 和 Linux 都可以用 `CGO_ENABLED=0` 构建。代价是不能加载 `sqlite-vec` 这类 C 扩展。V0 以 path/exact live fallback 保证立即可用，FTS5 在后台增量构建；以后是否加入向量检索，要先看 Recall@k、MRR 和 noiseRate。schema 迁移、备份和保留策略由各数据库所有者负责。

仓库不是整体注入模型的 Knowledge，而是可查询的实时外部状态。V0 先用进程内 `host:repo` Tool 跑通 search/read、无索引 fallback、后台 FTS 和引用；V1 增加宿主 route、owner 与 Claim；V2 再迁到独立插件进程，上层调用方式不变。就绪与降级模型见 [仓库工具与检索索引](./agent-retrieval.md)。

repo provider 负责 live search/read、工程约定、ignore、内容哈希、dirty overlay、后台 FTS 和 `index_generation`。`agentd` 不读取它的内部表，只把本次回答实际使用的结果复制成 Run evidence。公共记忆从 V3 开始，使用另一条写入路径，见 [agent-spi.md](./agent-spi.md)。

### SQLite 与数据所有权

禁止 `agentd` 与插件共同打开或迁移同一个 SQLite 文件，也不做跨进程分布式事务：

| 数据 | 唯一所有者 | 存储 |
|---|---|---|
| Session（含 Child Session 的 `kind`、`parent_session_id`、`root_session_id`、`branch_of_session_id`）、Message、Run、Invocation、Evidence、Artifact metadata、Registry 元数据、审批与审计；V2 起增加 checkpoint 行 | `agentd` 的 `core/store` | `data/dobby.db` |
| Artifact 文件 | `agentd` 的 artifact store | `data/artifacts/` |
| 公共记忆条目、版本、scope、审批状态与撤回记录 | `agentd` 的 `modules/memory` | `data/memory.db` |
| 仓库文件元数据、内容哈希、FTS5 索引、索引 generation | V0–V1 为 `agentd` 的内置 repo provider；V2 起为 `plugins/repo`，任一时刻仅一个所有者 | `data/repo/index.db` |
| 其他插件私有状态 | 对应插件 | `data/plugins/<plugin_id>/` |

会话历史的事实源是 `Message`（仅 user 与 final assistant）加按序排列的 `Invocation` transcript；流式增量、推理草稿和临时投影不是历史事实源。Child Session 使用同一模型，并通过上述四个 Session 字段表达类型、父子、根和分支关系。

repo 插件按 operation 通过 SPI 返回版本化的 `SearchResult`、`ReadResult` 或 `RouteResult`。SearchResult 含逐 mode backend/coverage、limit 状态与可空 generation；ReadResult 含 live 内容和 hash；RouteResult 含 owner、权威入口和结构化 search ops。`agentd` 将实际使用的结果复制为 Run evidence，保证审计与回放；它不查询 repo 的内部表。

索引更新和对话 Run 不做跨库事务。有 committed index 时检索绑定 generation；首次索引未完成时 Run 固定 `ready_degraded` 并使用 live fallback。后台 generation 完成后只供后续 Run 使用；首次失败保持 degraded，增量失败保留旧 generation 并让未覆盖最新变更的 FTS 标记 stale。各所有者独立负责 schema migration、备份与保留策略。

## 三、目录骨架

```
dobby/
├── go.mod
├── cmd/
│   ├── agentd/main.go            # daemon 入口
│   └── dobby-eval/main.go         # V1：固定问题集与发布评测门 CLI
├── spi/                          # V0 基础 schema；V2 增加插件 SPI
│   ├── plugin.schema.json       # V2：外部插件 manifest
│   ├── capability.schema.json   # V2：Agent 可用能力的单一事实源
│   ├── agent.schema.json        # Agent 配置
│   ├── message.schema.json
│   ├── run.schema.json
│   └── generate.go               # go:generate，生成 Go 类型
├── core/                         # ★ 最小运行时，扁平文件不拆子目录
│   ├── loop.go                   # 组装 → 模型 → 解析调用 → 门控 → Hook → 执行 → 验证 → 收敛
│   ├── session.go                # Session 单写者；V2 增加 SQLite checkpoint
│   ├── run.go                    # V0 状态机；V1 增加 owner、Claim、admission / commit
│   ├── repo.go                   # V0 search/read；V1 route；V2 迁外部插件
│   ├── artifact.go               # 大结果落盘、预览、scope 与保留
│   ├── delegate.go               # V2：只读 TaskSpec → Child Session/Run → ResultEnvelope
│   ├── gateway.go                # 本地 HTTP + SSE 接口
│   ├── registry.go               # V2：Capability / Contribution 注册、查询与停用
│   ├── projection.go             # V2：筛选本轮提供给模型的能力
│   ├── pluginhost.go             # V2：握手、调用、取消、超时强杀、停止
│   ├── inspector.go              # V2：所有 invocation 执行前的组合式门控
│   ├── verifier.go               # schema / evidence / postcondition 最小验证
│   ├── model.go                  # 统一模型网关（Provider trait）
│   ├── context.go                # 稳定指令 / 任务 / 证据三层上下文
│   └── store.go                  # SQLite 迁移、Session / Run；V2 checkpoint
├── policy/                       # 策略即配置，不硬编码
│   ├── policy.yaml               # capability allow / approval / deny；审批自动模式；超时即拒绝
│   └── sandbox.yaml              # 所需 S0/S1/S2 / 工作区边界 / protected paths
├── plugins/                      # V2 起支持外部插件进程
│   ├── repo/                     # 通用仓库契约（独立二进制，stdio）
│   │   ├── plugin.yaml
│   │   ├── main.go
│   │   └── store.go              # 独占 repo index.db 与 FTS5 migration
├── channels/
│   └── cli/                      # V0 内置入口；V4 可替换成 channel 插件
├── modules/
│   ├── memory/                   # V3：公共记忆与个人连续性
│   ├── assistant/                # V3：待办、持久调度、主动提醒
│   └── room/                     # V4：Room / participant / MessageBus
├── deploy/
│   ├── config.example.yaml       # 平台差异全部在此吸收
│   ├── launchd.plist
│   └── systemd.service
├── data/                         # 运行时创建，不提交
│   ├── dobby.db                   # 仅 agentd 打开
│   ├── memory.db                 # 仅 modules/memory 打开
│   ├── artifacts/                # agentd 管理的大结果文件
│   └── repo/index.db             # V0–V1 内置 provider；V2 起仅 repo 插件打开
├── tests/
    ├── spi/                      # V2 契约测试：插件实现必过
    ├── fixtures/plugin-echo-tool # V2 用另一类插件检查 SPI 是否通用
    ├── architecture/session_test.go # V1 固化 owner / Claim / Session 不变量
    ├── architecture/room_test.go # V4 固化 Room / Session 不变量
    ├── security/                 # V2 插件边界；OS sandbox 按平台后置
    └── e2e/                      # V0：加载仓库 → 回答并引用 → 重启恢复
└── eval/
│   ├── cases/                    # 固定问题集
│   ├── baselines/                # V1：WorkBuddy / Dobby 已批准基线
│   └── gate.yaml                 # V1：零容忍、绝对与相对门槛
```

`core/` 先保持扁平，等文件确实多起来再拆目录。V2 起插件各自是独立二进制，通过 stdio + JSON-RPC 通信，默认不常驻。进程隔离只保证插件崩溃不拖垮内核，不等于 OS sandbox；文件、网络和系统调用隔离仍需独立的沙箱机制。

## 四、插件贡献类型

V2 起，插件可以提供两类东西：一类是模型完成任务时会使用的 Agent Capability；另一类是运行时自己使用的 Extension Contribution。下面列的是第一批类型，以后可以通过协议版本继续扩展。

**Agent Capability：模型完成任务时可发现、选择或间接使用**

| 类型 | 提供什么 | 例子 |
|---|---|---|
| `knowledge` | 相对稳定、由宿主检索注入的资料 | 文档库、公共记忆、人工维护的仓库地图 |
| `tool` | 模型主动调用的确定性能力 | V0 `repo.search/read`；V2 只读 SQL、git 检索 |
| `skill` | 流程与 SOP（`SKILL.md` 渐进式披露） | 排查手册、发布流程 |
| `delegate` | 宿主编排的独立 Child Run（V2 只读同步） | repo-explorer、evidence-reviewer |

**Extension Contribution：由宿主使用，不直接投影给模型**

| 类型 | 提供什么 | 例子 |
|---|---|---|
| `channel` | 消息入站/出站 | V0 内置 CLI、V4 企微/Web |
| `input.parser` | 输入标准化 | 图片、文件、PDF/OCR |
| `hook` | 生命周期钩子 | PreToolUse / PostToolUse |
| `model.provider` | 模型接入 | 云 API、本地 Ollama |
| `scheduler.task` | 定时任务与主动触发 | 日报、巡检 |

Agent 角色配置、Rule、Mode 和 policy 都不是 Capability：Agent 决定默认能力策略；Rule 由宿主按 scope 和来源装配进上下文；Mode 表示 Run 阶段；policy 始终由宿主执行。Skill 是可选择的任务流程，不能用来替代 Rule 或 policy。

**运行形态** —— 参考 Goose `ExtensionConfig` 三型

| 形态 | 说明 |
|---|---|
| `builtin` | 随发行版提供、实现同一 Capability 接口；仅用于可信且延迟敏感的极少数能力 |
| `binary / stdio` | **默认**：独立进程 + JSON-RPC，崩溃不拖垮内核 |
| `http` | V4+；用于远程插件，必须先具备认证、TLS、限流与身份映射 |
| `wasm` | 后期选项（hyper-mcp / OpenCrust 路线），更轻且天然沙箱 |

Capability 与 Contribution 的契约放在 SPI；索引、检索、企微和具体仓库适配由插件实现。内核只负责发现、筛选、授权、调用、验证和保存证据。

**Capability id 使用开放命名空间字符串，不做封闭枚举**，例如 `repo.route`、`repo.search`、`repo.read`；三者的 `kind` 均为 `tool`，其中 route 为 `host_only`。Registry 不按业务名称写 `switch`；新增全新 operation contract 仍需升级 SPI，不能用“只改声明”掩盖协议变化。

### 与 VSCode 插件概念的关系（现在仍成立的部分）

| VSCode 概念 | 是否沿用 | 落到哪里 |
|---|---|---|
| **Contribution Points**（静态声明贡献点） | ✅ 成立 | `contributes`；内核不加载插件就能读，前端据此生成配置表单 |
| **Activation Events**（按需激活） | ✅ 成立 | `activation`；禁 `*` 全量激活，插件默认不常驻 |
| `activate()` / `deactivate()` 生命周期 | ✅ 成立 | 仅调用一次、异步清理，对应插件进程启停 |
| **Extension Host 独立进程隔离** | ✅ 成立 | `binary/stdio` 默认形态，仅提供崩溃隔离，不等于 OS sandbox |
| VS Code API（进程内 JS API） | ❌ 改造 | 我们是 stdio JSON-RPC 协议，不是进程内 API |
| `package.json` manifest / 编辑器 UI 贡献点 | ❌ 不沿用 | 用开放插件规范 + `SKILL.md`，不背编辑器生态 |

补充：Cursor 官方插件规范（`.cursor-plugin/plugin.json` 六类组件 skills / agents / rules / hooks / commands / mcpServers，文件化零构建）与 Agent Skills 开放标准，是同一套思想在 Agent 时代的延伸，可直接对齐命名；VSCode 1.74+ 起 `contributes.commands` 声明的命令会自动激活，不必再写 `onCommand`。
