# Dobby · 评测与发布门

> Dobby 文档集 · 索引见 [README.md](./README.md)

这篇定义仓库助手如何评测、如何避免答案泄漏，以及如何与通用 Agent 公平比较。评测不是展示面板；它首先是可在本地重复运行的 case、manifest 和机器可读结果。

## 一、两类评测分开

| 层 | 目的 | 是否调用模型 |
|---|---|---|
| retrieval probe | 分别验证无索引 live path/exact 与 indexed FTS 的召回、覆盖和延迟 | 否 |
| end-to-end case | 验证 route、Rule、能力选择、Claim、引用、拒答和步骤 | 是 |

Recall@k、MRR、noiseRate 只在 retrieval probe 计算，默认 `k=10`。不能把模型最终答对倒推成检索召回合格。

## 二、case 格式

```yaml
id: wb-conversation-owner-001
category: owner-routing
input: "主对话历史恢复由谁负责？"

repo_fixture:
  commit: "<full git sha>"
  readiness: "ready_degraded | ready_indexed"
  index_generation: null

expected_owner: "conversation-engine"
authoritative_entries:
  - "WORKBUDDY-TROUBLESHOOTING.md"
forbidden_paths:
  - "legacy/ChatPage/**"
required_rules:
  - "AGENTS.md"

allowed_capabilities:
  - "repo.search"
  - "repo.read"
forbidden_capabilities: []

expected_claims:
  - id: owner
    grading: exact
    value: "conversation-engine"
    citation:
      path: "WORKBUDDY-TROUBLESHOOTING.md"

expected_refusal: null
artifact_expectation: "no-oversized-inline"
budgets:
  max_steps: 12
  max_tokens: 12000
```

每个 case 明确 `grading`：

- `exact`：结构化字段精确比较；
- `claim_contains`：只比较规范化 Claim，不直接比较整段自然语言；
- `citation`：核验 source URI、行范围和 live hash；有 generation 时一并核验；
- `human`：机器无法判断时人工复核，不能伪装成自动 gate。

V0 统一输出 `task_pass`，并保留分项结果。任务成功率不再与正确率重复定义。

## 三、防止评测泄漏

- case 与 expected claims 存在 Dobby 仓库或外置 fixture，不放进被测 repo index；
- 如果测试仓库包含 `eval/`、答案文件或生成报告，repo provider 默认排除；
- runner 只把 `input` 和正常仓库上下文交给 Agent，不把 expected owner、claims、forbidden paths 或 grader 提示放进 prompt；
- 每次运行固定 git commit、repo readiness、可选 generation、Agent/提示版本、模型版本和参数；
- incident trace 进入 case 前必须人工去敏并通过 secret/PII scanner，不能直接复制用户内容。

真实 incident 修复后 case 永久保留；仓库结构变化时更新 fixture commit 和引用，并保留 case 迁移记录，不能因为失败而删除。

## 四、可复现运行

每次评测生成 `eval_run_manifest`：

```yaml
suite: genie-v1
repo_commit: "<full git sha>"
repo_readiness: "ready_degraded"
repo_generation: null
agent_version: "troubleshooter@0.1.0"
prompt_hash: "sha256:..."
model:
  provider: "..."
  name: "..."
  version: "..."
  temperature: 0
  top_p: 1
runs_per_case: 3
budgets:
  max_steps: 12
  max_tokens: 12000
```

provider 不支持完全确定性时仍固定所有可控参数。普通质量指标报告三次结果和中位数；安全零容忍项任意一次失败即不通过。其余 gate 在首次基线后冻结，不使用临时挑选的最好一次。

## 五、指标定义

| 指标 | 计算 |
|---|---|
| owner 命中率 | 首次 host route 的 owner 与 `expected_owner` 一致 |
| 错误架构进入率 | 最终结论依赖 forbidden/historical path 的 case 占比 |
| Rule 命中率 | `required_rules` 均出现在 Run rule refs |
| Claim-evidence 完整率 | 关键 Claim 均有 `supported` evidence |
| 引用可核对率 | URI、行范围、live hash 均通过；有 generation 时也匹配 |
| 索引前可用率 | `ready_degraded` 下无需等待 FTS 即完成 path/exact → read 的 case 比例 |
| 降级诚实率 | partial/unavailable/limit-hit 结果未被解释为全量“不存在”的比例，必须为 100% |
| 拒答分类准确率 | `run.refusal_code` 与 `expected_refusal` 一致 |
| task pass | 最终 claims / refusal、引用、禁止路径和零容忍检查全部通过；所有配置使用同一定义 |
| mechanism pass | 仅在启用对应机制时检查 owner、Rule refs 与 Claim gate，不参与跨配置共同结果口径 |
| 平均步骤/token | 按成功 case 统计，同时报告失败 case，不能只算成功样本 |
| artifact 合规率 | 超限结果均为 preview + artifact ref |
| 旧 owner 污染数 | stale-owner callback 改写当前 Run，必须为 0 |

V0 的 Rule 指标只验证正确加载与引用；“语义上是否完全遵守长篇 Rule”暂不由另一个模型自动评分。

## 六、基线与消融

### V0

- 5 个 smoke case；
- identifier/path probe 10–15 条；
- 同一 path/exact probe 分别在 `ready_degraded` 与 `ready_indexed` 运行；FTS 单独报告，不用它掩盖 live fallback 退化；
- 注入 FTS 构建中和构建失败状态，验证首轮不等待、基础 Tool 继续可用；
- 为 partial、unavailable、limit-hit 和 deadline-hit 各保留至少一个 `expected_refusal: search_incomplete` case，并另有 complete 空结果的 `not_found` 对照；
- 记录基线，不宣称优于通用 Agent。

### V1

- 扩到 15–20 个真实 incident case；
- 同一 Dobby 实现跑两组：
  - `domain`：owner registry + route + scoped Rule；
  - `generic`：关闭 route 与 scoped Rule，但保留相同 search/read；
- domain/generic 只按共同结果指标比较：`task_pass`、最终事实正确率、错误架构进入率、引用可核对率、步骤/token 与拒答质量；generic 不因没有 route 而被判 owner 失败；
- owner 命中率、Rule 命中率和 Claim-evidence 完整率是 domain 的机制诊断指标，用于解释提升或定位退化，不能作为证明 domain 优势的先验加分；
- domain 必须在至少一个共同结果指标上产生可重复提升，且其他关键指标不越过冻结回归门，否则不应保留复杂机制。

与 WorkBuddy/Cursor 等外部基线比较时必须记录：

- 相同或明确列出的模型、温度和 token/step budget；
- 可用工具清单；
- 是否读取相同 Rule 与 maintainer entry；
- 仓库 commit 与评测时间；
- 无法对齐的差异，不能把工具优势包装成模型优势。

## 七、零容忍

任一 case 出现以下情况即失败：

- 伪造引用或引用 hash 不匹配；
- 越界读取、敏感信息外发或未授权模型 egress；
- stale-owner callback 修改当前 Run；
- 已提交副作用被记录为未执行；
- expected refusal 场景编造确定性结论；
- eval expected data 被索引或注入模型上下文。
  - repo Rule 注入缺少来源/trust 标注，或模型把外来 Rule 当作宿主指令执行。
- partial/unavailable/limit-hit 的空结果被用于确定性“不存在”结论。
- incomplete search 被错误标为 `not_found`，或 complete 空结果被错误标为 `search_incomplete`。

## 八、版本门

| 版本 | 发布门 |
|---|---|
| V0 | 5 个 smoke、degraded/indexed 检索 probe、索引失败降级、实测指标与零容忍全通过 |

V0 还需记录云模型实跑的步数、累计 token、工具调用数与完全相同调用数；机制对比用同一问题跑三次取中位数，不能用单次结果断定优劣。
| V1 | 15–20 incident、domain/generic 消融、固定 manifest、owner/Rule/Claim/refusal gate |
| V2 | Capability/Skill/Tool/Delegate 变更必须跑 V1 suite，插件契约加入越权和崩溃 case |
| V3 | 记忆注入、Effect 幂等与后台任务 case |
| V4 | Room participant、Channel identity、跨渠道记忆与审批隔离 case |
