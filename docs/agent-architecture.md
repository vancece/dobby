# Otto · 架构与形态

> Otto 文档集 · 索引见 [README.md](./README.md)

能力范围、架子与插槽、语言与第三方库、数据库与知识库口径、目录骨架、插件分类。

## 一、能力范围

| 能力域 | 形态 | 具体功能 | 落点 |
|---|---|---|---|
| 运行时 | 内核 | Session / Run / Turn 状态机、取消与超时、checkpoint、模型网关、流式输出、`trace_id` 串联 | `core/` |
| 协议与注册 | 内核 | 版本化 plugin / capability / agent / message / run schema；Capability 与 Contribution 双 Registry；能力协商、`origin` / `provenance` | `spi/` + `core/registry` |
| 插件生命周期 | 内核 | V0：握手、调用、取消、超时强杀、崩溃隔离、停止与版本校验；心跳、流式背压、自动重启和远程插件后置 | `core/pluginhost` |
| 安全治理 | 内核横切 | 结构化能力授权、OS 沙箱、人工审批、审计、凭据 broker；默认拒绝、审批超时即拒绝 | `policy/` + `sandbox/` |
| 上下文 | 内核 | 当前 Run 所需的稳定指令、任务消息与证据组装；Session 保持单一写入者 | `core/context` |
| 个人助手 | 后续系统能力 | 跨会话偏好与待办、持久调度、主动提醒、日常事务编排 | `modules/assistant` + 插件 |
| RAG | Capability 契约 + 插件实现 | `knowledge` operations 在 `spi/`；切分、索引、检索与引用在插件；V0 仅 FTS5 词法检索，向量与重排后置 | `spi/` + `plugins/repo` |
| 记忆 | V0 基础能力 + 后续治理 | V0 提供最小公共记忆：显式提议/批准、scope、溯源、版本、撤回与注入回放；自动提炼、私有长期记忆和 verifier 后置 | `modules/memory` |
| 协作 | 后续系统能力 | Room、异步委派、策略求交、轮次上限；Session 仍为状态所有者 | `modules/room` |
| 多模态输入 | 后续插件 | 图片、文件、PDF 解析；OCR 按需开启；媒体落盘与脱敏 | `plugins/input-*` |
| **仓库知识库** | **插件（平级）** | 通用仓库契约：扫描语料、`SKILL.md`、工程约定、工具；两层 ignore | `plugins/repo/` |
| **企业微信机器人** | **插件（平级）** | 统一 `Message` 与 `session_key`；与 CLI、Web 渠道同级 | `plugins/channel-wecom/` |
| 其他渠道 | 插件（平级） | CLI、Web 等 | `plugins/channel-*` |
| 部署 | 配置 | launchd / systemd、认证与 TLS、来源白名单；平台差异由配置吸收 | `deploy/` |

**插件层级不是能力优先级**：内置能力和外部插件遵守同一份 Capability 契约；外部插件额外使用版本化 wire protocol。Knowledge、Skill、Tool、Delegate 进入 Capability Registry；Channel、Model Provider、Hook、Scheduler 进入 Contribution Registry；Agent 是配置实体。两类 Registry 共享插件生命周期，但只有 Capability Registry 的候选子集会投影给模型。

### 架子与插槽（架构定义）

系统是一个**架子**，不是一堆功能的集合：

| 组成 | 内容 | 是否可插拔 |
|---|---|---|
| **最小内核** | Session / Run / Turn、checkpoint、模型网关、能力投影、上下文组装、双 Registry、策略、验证与审计 | 自带，不插拔 |
| **统一插槽协议** | 版本化 schema、能力协商、stdio / JSON-RPC、取消与超时、`origin` / `provenance`、审批链 | 自带，不插拔 |
| **内置能力** | V0 的本地 CLI；实现同一 Capability 接口，不走 IPC | 默认随发行版提供 |
| **外部插件** | V0 的 repo Source + FTS5；后续企微/Web、其他 Source、输入解析与工具 | 独立产物，按需启动 |

**判据：机制在内核，实例在插件。** 内核定义 Capability 和调用生命周期，不理解企微、仓库、PDF 或某种向量库。插件默认不常驻，按激活事件拉起；“热注销”指停止插件进程并从 Registry 移除能力，不是在 daemon 地址空间内卸载动态库。

**自我扩展边界**：系统未来可以生成声明式配置或插件工程，但生成、构建、安装与启用是不同阶段。所有产物必须经过契约校验、来源记录、人工批准和隔离试运行；内核全程只读。V0 只验证人工安装的插件能够注册、调用、停止和回滚，不实现自动生成插件。
## 二、语言与形态

Go。`agentd` 单二进制 + 内嵌 SQLite；Mac 本地跑通，同一代码库分别构建 Mac/Linux 发布产物。外部进程插件作为独立产物分发。

轻量预算先作为观测项：发布体积、冷/暖启动、空闲与稳态 RSS、常驻进程数、插件拉起耗时。指标在基准实现测量后再设门槛。**不为代码行数设硬指标**；只要求职责单一、可读可改。

### 第三方库优先（重点）

**细节不需要自己处理，也不应该自造轮子。** 通用基础设施交给成熟库，Otto 自研的范围只限「架子机制」——Operation 状态机、版本化 SPI、双 Registry、能力投影与选择、plugin host 生命周期、门控/验证链与回放语义。

| 领域 | 处理原则 |
|---|---|
| SQLite 驱动与迁移、FTS5 | `modernc.org/sqlite`（纯 Go 转译、无 CGO、**FTS5 内置编译**）+ 成熟迁移库；`CGO_ENABLED=0` 构建，避开 `mattn/go-sqlite3` 的 CGO |
| JSON-RPC / schema 校验 / YAML 配置 | 现成编解码与校验库，不手写解析器 |
| CLI 框架、HTTP/SSE 辅助、重试/限流/退避、token 估算 | 优先标准库，其次活跃维护的小依赖 |
| OS 隔离（Landlock 等） | 使用成熟绑定，不自己封装系统调用 |
| 测试与契约校验 | `testing` + 现成断言/schema 工具 |

**选型约束**：优先标准库与纯 Go、无 CGO 的库；只接受**进程内、无状态、不需要常驻服务**的依赖 —— 第三方库不等于外部中间件，「零常驻外部中间件」这条不变；每个依赖都要过[agent-v0.md](./agent-v0.md) 的许可证、NOTICE 与商标核查，并进依赖清单；依赖集中在少数边界模块（`core/store`、`core/pluginhost` 等），便于替换，不让库类型泄漏进 `spi/`。

**与轻量的关系**：用库减少自研代码量、减少边界 bug，通常是更轻的；代价是发布体积与依赖数量，这两项本就在[agent-v0.md](./agent-v0.md) 的 E 段性能基线里被记录与评审。禁止的是「为了少引一个库，自己重写一遍通用件」。

**数据库选型**：内嵌 SQLite，三个独立文件各自唯一所有者（见本文件「SQLite 与数据所有权」），统一用 `modernc.org/sqlite`：纯 Go 实现、无需 C 工具链、`FTS5` 已编译进驱动，`CGO_ENABLED=0` 即可同时构建 Mac/Linux 静态产物，与「单二进制」和「不为代码行数设硬指标」都相容。代价是不能加载 C 扩展（如 C 版 `sqlite-vec`），这与[agent-v0.md](./agent-v0.md)「V0 只做 FTS5 词法检索、向量后端后置」一致；将来若要向量检索，优先评估纯 Go/WASM 方案，并在固定问题集上以 Recall@k / MRR / noiseRate 与 WorkBuddy 基线对比、评测门通过后才考虑开启，不为了它重新引入 CGO。schema 迁移用成熟迁移库，各所有者独立完成迁移、备份与保留策略。

**知识库口径**：知识库不是独立的数据库服务或向量库，而是 `knowledge` Capability 的 provider —— 契约在 `spi/`，索引与检索实现全在插件，内核负责发现、投影、授权、调用、验证与记录证据。V0 只有一个产品 provider `plugins/repo`：扫描语料 / `SKILL.md` / 工程约定，遵守两层 ignore，把文件元数据、内容哈希、FTS5 索引与 `index_generation` 存进自己独占的 `data/plugins/repo/index.db`。切分、tokenizer 与 FTS5 封装用成熟第三方库，内容哈希做增量更新、后台构建新 generation 后原子切换。插件通过 SPI 提供 `repo.search` / `repo.read` 等 Capability，`agentd` 不查它的内部表，而是把本次实际用到的结果复制成 Run evidence。V0 不做向量检索、重排、外部向量库服务；是否引入向量后端须通过固定问题集评测门。公共记忆是另一条写入路径，见 [agent-spi.md](./agent-spi.md)。

### SQLite 与数据所有权

禁止 `agentd` 与插件共同打开或迁移同一个 SQLite 文件，也不做跨进程分布式事务：

| 数据 | 唯一所有者 | 存储 |
|---|---|---|
| Session、Message、Run、checkpoint、Registry 元数据、审批与审计 | `agentd` 的 `core/store` | `data/otto.db` |
| 公共记忆条目、版本、scope、审批状态与撤回记录 | `agentd` 的 `modules/memory` | `data/memory.db` |
| 仓库文件元数据、内容哈希、FTS5 索引、索引 generation | `plugins/repo` | `data/plugins/repo/index.db` |
| 其他插件私有状态 | 对应插件 | `data/plugins/<plugin_id>/` |

repo 插件只通过 SPI 返回 `SearchResult`：规范化 source URI、文件路径、行范围、内容哈希、索引 generation、score 与必要摘录。`agentd` 将本次实际使用的结果复制为 Run evidence，保证审计与回放；它不查询 repo 的内部表。

索引更新和对话 Run 不做跨库事务。每次检索绑定一个已提交的 `index_generation`；后台构建新 generation，完成后原子切换，失败则继续使用旧 generation。各所有者独立负责 schema migration、备份与保留策略。
## 三、目录骨架

```
otto/
├── go.mod
├── cmd/
│   ├── agentd/main.go            # daemon 入口
│   └── otto-eval/main.go         # 固定问题集与评测门 CLI
├── spi/                          # ★ 协议单一真源
│   ├── plugin.schema.json
│   ├── capability.schema.json   # Agent 可用能力的单一事实源
│   ├── agent.schema.json        # Agent 配置
│   ├── message.schema.json
│   ├── run.schema.json
│   └── generate.go               # go:generate，生成 Go 类型
├── core/                         # ★ 最小运行时，扁平文件不拆子目录
│   ├── loop.go                   # 组装 → 模型 → 解析调用 → 门控 → Hook → 执行 → 验证 → 收敛
│   ├── session.go                # Session 单写者 + SQLite checkpoint
│   ├── gateway.go                # 本地 HTTP + SSE 接口
│   ├── registry.go               # Capability / Contribution 注册、查询与停用
│   ├── projection.go             # eligible → candidate → disclosed 模型能力面
│   ├── pluginhost.go             # V0：握手、调用、取消、超时强杀、停止
│   ├── inspector.go              # 所有 invocation 执行前的组合式门控
│   ├── verifier.go               # schema / evidence / postcondition 最小验证
│   ├── model.go                  # 统一模型网关（Provider trait）
│   ├── context.go                # 稳定指令 / 任务 / 证据三层上下文
│   └── store.go                  # SQLite 迁移、Session / Run / checkpoint
├── policy/                       # 策略即配置，不硬编码
│   ├── policy.yaml               # capability allow / approval / deny；审批自动模式；超时即拒绝
│   └── sandbox.yaml              # 所需 S0/S1/S2 / 工作区边界 / protected paths
├── plugins/                      # V0 只实现一块外部板
│   ├── repo/                     # 通用仓库契约（独立二进制，stdio）
│   │   ├── plugin.yaml
│   │   ├── main.go
│   │   └── store.go              # 独占 repo index.db 与 FTS5 migration
├── channels/
│   └── cli/                      # V0 内置入口；后续可替换成协议插件
├── modules/
│   ├── memory/                   # V0 最小公共记忆；V1 扩展完整治理
│   ├── assistant/                # 后续：待办、持久调度、主动提醒
│   └── room/                     # V1 runtime；V0 只维护架构契约测试
├── deploy/
│   ├── config.example.yaml       # 平台差异全部在此吸收
│   ├── launchd.plist
│   └── systemd.service
├── data/                         # 运行时创建，不提交
│   ├── otto.db                   # 仅 agentd 打开
│   ├── memory.db                 # 仅 modules/memory 打开
│   └── plugins/repo/index.db     # 仅 repo 插件打开
├── tests/
    ├── spi/                      # 契约测试：插件实现必过
    ├── fixtures/plugin-echo-tool # 异构 fixture，只用于证明 SPI 通用性
    ├── architecture/room_test.go # V0 固化 Room / Session 不变量
    ├── security/                 # S0 宿主策略 + Linux S1/S2 强制隔离
    └── e2e/                      # 加载仓库 → 回答并引用 → 重启恢复
└── eval/
│   ├── cases/                    # 固定问题集
│   ├── baselines/                # WorkBuddy / Otto 已批准基线
│   └── gate.yaml                 # 零容忍、绝对与相对门槛
```

**关键取舍**：`core/` 扁平，不提前拆子目录；插件各自独立二进制，通过 stdio + JSON-RPC 通信，崩溃不拖垮内核，默认不常驻。
## 四、插件分类（搭架子前必须先定）

插件贡献分为 Agent Capability 与 Extension Contribution；下面是首批约定，不是封闭枚举。运行形态是另一个正交维度。

**Agent Capability：模型完成任务时可发现、选择或间接使用**

| 类型 | 提供什么 | 例子 |
|---|---|---|
| `knowledge` | 可检索的事实与证据 | `repo.search`、文档库搜索 |
| `tool` | 可执行能力（MCP / CLI 封装） | 只读 SQL、git 检索 |
| `skill` | 流程与 SOP（`SKILL.md` 渐进式披露） | 排查手册、发布流程 |
| `delegate` | 可委派的专门执行者（V1） | 排查 Agent、reviewer |

**Extension Contribution：由宿主使用，不直接投影给模型**

| 类型 | 提供什么 | 例子 |
|---|---|---|
| `channel` | 消息入站/出站 | V0 内置 CLI、后续企微/Web |
| `input.parser` | 输入标准化 | 图片、文件、PDF/OCR |
| `hook` | 生命周期钩子 | PreToolUse / PostToolUse |
| `model.provider` | 模型接入 | 云 API、本地 Ollama |
| `scheduler.task` | 定时任务与主动触发 | 日报、巡检 |

Agent 角色配置、工程 convention 和 policy 都不是 Capability：Agent 决定默认能力策略；convention 作为 Knowledge 或 Skill 内容进入上下文；policy 始终由宿主执行。

**运行形态（怎么跑）** —— 参考 Goose `ExtensionConfig` 三型

| 形态 | 说明 |
|---|---|
| `builtin` | 随发行版提供、实现同一 Capability 接口；仅用于可信且延迟敏感的极少数能力 |
| `binary / stdio` | **默认**：独立进程 + JSON-RPC，崩溃不拖垮内核 |
| `http` | V1+；用于远程插件，必须先具备认证、TLS、限流与身份映射 |
| `wasm` | 后期选项（hyper-mcp / OpenCrust 路线），更轻且天然沙箱 |

**判据仍是「机制在内核，实例在插件」**：Capability 与 Contribution 契约位于 SPI；索引、检索、企微和具体仓库适配由插件实现。内核负责发现、投影、授权、调用、验证与记录证据。

**Capability id 使用开放命名空间字符串，不做封闭枚举**，例如 `repo.search`、`repo.read`；`kind` 使用 `knowledge` / `skill` / `tool` / `delegate`。Registry 不按业务名称写 `switch`；新增全新 operation contract 仍需升级 SPI，不能用“只改声明”掩盖协议变化。

### 与 VSCode 插件概念的关系（现在仍成立的部分）

| VSCode 概念 | 是否沿用 | 落到哪里 |
|---|---|---|
| **Contribution Points**（静态声明贡献点） | ✅ 成立 | `contributes`；内核不加载插件就能读，前端据此生成配置表单 |
| **Activation Events**（按需激活） | ✅ 成立 | `activation`；禁 `*` 全量激活，插件默认不常驻 |
| `activate()` / `deactivate()` 生命周期 | ✅ 成立 | 仅调用一次、异步清理，对应插件进程启停 |
| **Extension Host 独立进程隔离** | ✅ 成立 | `binary/stdio` 默认形态，插件崩溃不拖垮内核 |
| VS Code API（进程内 JS API） | ❌ 改造 | 我们是 stdio JSON-RPC 协议，不是进程内 API |
| `package.json` manifest / 编辑器 UI 贡献点 | ❌ 不沿用 | 用开放插件规范 + `SKILL.md`，不背编辑器生态 |

补充：Cursor 官方插件规范（`.cursor-plugin/plugin.json` 六类组件 skills / agents / rules / hooks / commands / mcpServers，文件化零构建）与 Agent Skills 开放标准，是同一套思想在 Agent 时代的延伸，可直接对齐命名；VSCode 1.74+ 起 `contributes.commands` 声明的命令会自动激活，不必再写 `onCommand`。
