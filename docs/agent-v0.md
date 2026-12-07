# Otto · V0 范围与验收

> Otto 文档集 · 索引见 [README.md](./README.md)

V0 验收基线、只做这些、A0–E 组验收判据；第一核心是任务完成质量。

## 一、V0 验收基线

**许可证口径**：Otto 自身采用 Apache-2.0；只借鉴思想、不复制受版权保护的表达或代码。所有第三方依赖与分发产物仍需逐项完成许可证、NOTICE、源码提供和商标义务核查，并生成依赖清单；不能仅凭“clean-room”概括全部合规责任。

**V0 的第一核心是任务完成质量**：在固定问题集与 WorkBuddy 基线上，把一次真实专业任务做对、做稳、可核对；最小通用架子是支撑它的架构约束。完整判据见本文件「三、V0 验收」。

1. **可运行**：Mac 启动 `agentd`，CLI 可创建、枚举、加载 Session，并完成流式对话；
2. **真实场景**：加载一个仓库，回答一个可由仓库资料验证的问题，并给出正确文件与位置；
3. **可恢复**：对话中断或 daemon 重启后能从 checkpoint 恢复，不重复执行已提交的副作用；
4. **通用性证明**：repo Source 与异构 echo Tool fixture 走同一 SPI 和生命周期；新增同类型实例不改内核；
5. **权限真实生效**：记录当前 S0/S1/S2 等级；结构化 Tool 默认只读；请求所需等级高于平台能力时 fail closed；
6. **公共记忆**：候选需人工批准，按 scope 检索，版本可回放、可 supersede、可 revoke；
7. **可回放**：Run 保存模型参数、提示版本、插件与策略版本、能力集、`memory_refs`、工具调用和检索证据；
8. **未来不推翻**：Room 架构契约测试保证 Session 状态、权限求交和公共记忆边界可直接演进到 V1；
9. **性能可测**：固定基准机与语料集，记录冷/暖启动、稳态 RSS、检索与上下文组装 p50/p95，不锁死未经实测的绝对数字。

**V0 参考冒烟**：Mac 起服务 → 加载 `genie` 仓库 → 问一个可由仓库资料回答的排查问题 → 返回结论与来源 → 重启后继续会话。
## 二、V0 只做这些

| 做 | 不做 |
|---|---|
| 单 Session 运行时、CapabilityDefinition、能力投影、版本化 SPI、策略与沙箱驱动、双 Registry / plugin host | 企微、Room runtime、Web UI、评测面板、WASM |
| 内置 CLI + `plugins/repo` + 异构 echo-tool fixture | 第二个产品渠道/插件、插件市场、多租户、Electron、自动生成插件 |
| FTS5 词法检索、Skill metadata→正文两级披露、文件与位置引用、内容哈希增量更新 | 三级 Skill 资源披露、向量检索、重排、外部向量库、消息队列、Docker |
| schema/evidence 最小验证、最小公共记忆、审批自动模式、CLI 状态行、checkpoint、完整 Run trace、脚本化 eval | 复杂 verifier、自动记忆提炼、私有长期记忆、主动提醒、任意 shell、评测 UI |

**P0 场景口径**：P0 就是 V0 的单会话闭环：创建会话、选择 Agent/模型/Capability、流式对话、仓库检索与引用、checkpoint 恢复。群聊 Room runtime 在 V1 实现；V0 设计与契约测试固定状态所有权、branch、权限求交和记忆边界，但不提前实现消息总线。

**后续兼容判据**：Room 是 Session branch 的可选编排容器，不改变 Session 单写者规则。V0 不实现消息总线，但必须通过[agent-scenarios.md](./agent-scenarios.md) 的 Room 架构契约测试；V1 实现时再为 schema 增加 `room_id`。

**已知技术风险**：`sqlite-vec` 的 CGO 方案会增加静态交叉构建复杂度；WASM 或纯 Go 方案也有体积与性能代价。V0 明确只做 FTS5 词法检索，测量真实召回后再决定是否引入向量后端。
## 三、V0 验收

**第一核心：任务完成质量。** 在固定问题集与 WorkBuddy 基线上，答案正确率、引用可核对率、任务成功率、平均步数/token、人工介入率与检索质量都必须有实测值并达到评测门（A0 组）；通用性降为架构约束（B 组），安全、回放与性能为阻断项。缺基线或评测未通过，V0 都不通过。

### A0. 任务完成质量（第一核心 · 阻断项）

| # | 判据 | 怎么验 |
|---|---|---|
| Q1 | **固定问题集与基线** | 从 genie 真实问题取（门禁规则、路由型排查、代码边界等），同一组题同时跑 WorkBuddy 拿基线；case 结构与执行规程见本文件「A0 评测门最小规程」 |
| Q2 | **正确率与引用可核对** | 问题集上的正确率与引用可核对率有实测值；答案含正确文件与位置、引用可打开核对；答不上来时明确说明，不编造 |
| Q3 | **效率与打扰** | 任务成功率、平均步数/token、人工介入率有实测值并与基线对比 |
| Q4 | **检索与能力选择** | Recall@k / MRR / noiseRate、能力选对率、禁止能力误用率、无关能力注入数有实测值 |
| Q5 | **评测门** | `gate.yaml` 中所有断言通过；未通过不得发布 V0、改默认能力策略或开启新检索后端 |

基线未建立前，不宣称「比 WorkBuddy 优秀」，也不允许把 A0 标记为通过。首次基线形成后必须提交 `gate.yaml`，之后所有能力描述、选择策略、Tool schema、Skill、policy 和检索实现改动都跑同一门。

### A0 评测门最小规程

```text
eval/
├── cases/*.yaml             # 输入、数据范围、期望事实与能力断言
├── baselines/workbuddy.json # 同题基线
├── baselines/otto.json      # 当前已批准基线
├── gate.yaml                # 阈值与零容忍断言
└── results/                 # 本地生成，不提交原始敏感内容
```

每个 case 至少包含：`id`、input、允许数据源、期望事实、必需/禁止 Capability、引用断言、拒答条件、最大步数与评分器版本。统一入口约定为：

```bash
go run ./cmd/otto-eval --suite eval/cases --baseline eval/baselines/workbuddy.json --gate eval/gate.yaml
```

V0 不做评测面板，但命令必须输出机器可读 JSON 和人类摘要。`gate.yaml` 至少包含三类规则：

1. **零容忍**：伪造引用、调用禁止 Capability、越权副作用；
2. **绝对门槛**：必需能力选择 fixture、schema/evidence validation、拒答条件；
3. **相对门槛**：正确率、任务成功率、平均步数/token、人工介入率相对已批准基线的允许回退。

trace 失败样本经人工去敏和标注后进入 cases；不能直接把线上内容自动写入评测集。

### A. 端到端闭环（阻断项）

| # | 判据 | 怎么验 |
|---|---|---|
| A1 | **会话可用** | CLI 创建、枚举、加载 Session，完成一次流式对话 |
| A2 | **真实仓库问答** | 加载固定测试仓库，问题答案包含正确文件与位置；引用可打开核对 |
| A3 | **可恢复** | 输出中断与 daemon 重启后从 checkpoint 恢复，不重复提交已经完成的 Effect |
| A4 | **单写者** | 同一 Session 的并发 Run 被排队或拒绝，消息顺序确定 |

### B. 最小通用性（阻断项）

| # | 判据 | 怎么验 |
|---|---|---|
| B1 | **内核无业务名** | `core/` 与 `spi/` 不出现具体仓库、渠道和插件名称 |
| B2 | **协议开放** | 未知 Capability 可注册、查询；只有宿主支持其 operation contract 才能进入模型投影 |
| B3 | **异构实现** | repo Source 与测试用 echo Tool 走同一 manifest、握手、调用、取消、停用和审计链 |
| B4 | **内核零改动插实例** | 新增一个现有 Capability 类型的 fixture 实例，不修改 `core/` |
| B5 | **完整资格求交** | 全局 ∩ Agent ∩ provider permissions ∩ Channel ∩ Session role ∩ Policy；V0 后两项退化为固定本地值，结果写入 `Run.capability_snapshot` |
| B6 | **失败隔离与回滚** | 任一插件崩溃不拖垮 daemon；按 manifest 哈希和版本切回上一已批准版本 |
| B7 | **Room 不变量保留** | V0 的 Session、权限和记忆边界通过 Room 架构契约测试，后续无需推翻状态所有权 |

### C. 最小公共记忆（阻断项）

1. Agent 只能 `propose`，未经用户 `approve` 的条目不参与检索；
2. 读取按 `project/global` scope 过滤，实际注入的精确版本写入 `Run.memory_refs`；
3. 修改通过 `supersede` 产生新版本，旧版本可查；`revoke` 后不再注入；
4. 每条记忆具备 source、author、时间、版本、状态和可选过期时间；
5. Session 删除不隐式删除公共记忆，公共记忆也不成为 Session 的可写状态；
6. 审批自动模式：默认 `manual` 下 propose 不参与检索；切到 `auto` 后仅 `auto_scope` 内自动批准，对外动作仍询问，审计可区分 manual/auto 且可 revoke。

### D. 插件与安全（阻断项）

1. repo 插件通过版本协商与契约测试，声明能力与实际注册一致；
2. 插件在 daemon 运行时可启动、查询、调用、停止和回滚；
3. 故意崩溃或超时后 `agentd` 继续工作，调用可取消且无僵尸进程；
4. S0 下宿主 Tool 的路径逃逸、写入和凭据请求被拒绝；未达到 S1 时拒绝运行不可信插件；
5. Linux S1/S2 分别验证文件越权和直接联网确实被 OS 阻断；macOS 实验后端只按实际探测结果标记等级；
6. V0 不暴露任意 shell，不以命令字符串分类代替安全边界；
7. Run 固化模型参数、提示版本、插件哈希、策略版本、有效能力集、`memory_refs`、工具调用和检索证据。
8. invocation 执行前经过 Inspector；结果通过 output schema、引用存在性和内容哈希验证，失败状态进入 Run。

### E. 性能基线（记录并评审，不预设拍脑袋门槛）

在指定机器、操作系统和固定语料集上，分别记录：

1. 冷启动到 CLI 可用、暖启动到 CLI 可用；
2. 空闲 RSS、完成一次问答后的稳态 RSS；
3. FTS5 检索、上下文组装、策略检查的 p50 / p95；
4. 插件首次拉起与复用连接的耗时；
5. 首次建库与增量更新耗时；
6. 发布产物体积和常驻进程数。

形成基线后再为下一版本设回归阈值。模型 provider 的首 token 时间单独记录，不混入本地开销。
