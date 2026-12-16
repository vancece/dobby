# Dobby · V0 评测最小集

> 索引见 [docs/README.md](../docs/README.md)。本目录只放 case 与 probe，`results/` 本地生成不提交。

## 目录

| 路径 | 内容 |
|---|---|
| `cases/*.yaml` | 5 个 V0 smoke case，格式见 [评测文档](../docs/agent-evaluation.md) |
| `probes/v0-retrieval.json` | 15 条 identifier/path retrieval probe，`path` / `exact` / `fts` 三种模式 |
| `../tools/probe/main.go` | 测量工具：`tokenize` / `index` / `run`，基于 `modernc.org/sqlite` 的 FTS5 |

固定仓库：`genie` @ `5aebc3d10d7773d489de3ec0130992a29b22c60f`。
case 中的 `expected_claims` 已逐条与当前 commit 的文件内容核对，避免出成假题。

## 复现命令

```bash
go build -o /tmp/dobby-probe ./tools/probe
/tmp/dobby-probe tokenize 'ConversationEngine' '主对话历史恢复由谁负责'
/tmp/dobby-probe index <repo-root> /tmp/dobby-genie-index.db
/tmp/dobby-probe run /tmp/dobby-genie-index.db eval/probes/v0-retrieval.json
```

`index` 排除 `.git`、`node_modules`、`bazel-*`、`blogs`、`.changeset`、`.workbuddy`、`eval`、`tests` 等，
对应 [防评测泄漏](../docs/agent-evaluation.md) 与 [两层 ignore](../docs/agent-repo.md) 的要求。
`run` 输出机器可读 JSON：`mean_recall_at_10`、`mean_mrr`、`mean_noise_rate` 与逐条 hits，默认 `k=10`。

## 首次实测结论（2026-12-07）

在固定 commit 上索引约 4 万个文本文件后：

| 指标 | 实测 |
|---|---|
| mean Recall@10 | **0.667** |
| mean MRR | **0.485** |
| mean noiseRate | **0.593** |
| `path` / `exact` 模式 | 5/5 召回，Recall@10 = 1.00 |
| `fts` 模式 | 10 条中 5 条召回为 0 |

分词实测（`unicode61`）：`check-issue-quality-gate` → `check/issue/quality/gate`，`repo.search` → `repo/search`，
`ConversationEngine` → `conversationengine`（camelCase 不拆），
**`主对话历史恢复由谁负责` → 单个 token**（中文整句不分词）。
`trigram` 对照可切成 3 字滑窗，但会显著增加索引体积。

因此 V0 的检索结论是：

1. `path` / `exact` 可靠，作为 V0 引用与冒烟的主力；
2. `fts` 的 `unicode61` 对中文自然语言与 camelCase 标识符召回不可靠，必须补相关性下限、覆盖率折扣与重排，或改分词器；
3. 单纯 OR 拼接的 FTS 查询 noiseRate 高，不能作为 `repo.search` 的默认实现；
4. 中文整句查询在 V0 应走 `exact`/`path` 或明确拒答，不宣称语义检索能力。

这是 **测量工具的基线**，不是 `repo.search` 的最终实现结论；后续改动检索策略必须在同一 probe 集上回归。

## 已知性能风险（2026-12-07）

`core` 的生产 `RepoProvider` 用 `modernc.org/sqlite` 对 genie（约 4 万个文本文件）建全文索引时，
即使改成单事务批量提交，**8 分钟仍未完成**；`tools/probe` 的等价索引约 598 MB。
纯 Go SQLite 的 FTS5 写入明显慢于 C 版，这直接影响 [V0 完成条件](../docs/agent-roadmap.md) 里的「首次建库耗时」与 [E 段性能基线](../docs/agent-v0.md)。

因此：

- `go test ./...` 的日常门禁用 `core.TestRepoProviderContract` 的小 fixture（path/exact/fts、CJK 整句、live hash、路径逃逸、`.env` 不进索引、增量 generation），秒级完成；
- 全量 probe 回归改为显式 `DOBBY_TEST_FULL_PROBES=1`，并用 `DOBBY_TEST_INDEX` 复用已建索引；
- 在索引性能解决前，基线仍以 `tools/probe run` 的实测为准，不把「8 分钟未完成」当作通过。

后续候选：限制索引文本类型与单文件大小、分片/分批 generation、把 `normalized_identifiers` 移出 FTS5 主表、或评估其它纯 Go 索引后端。

## V0 性能基线（E 段，2026-12-09 首次实测）

命令：`go run ./cmd/dobby-bench --repo <repo> --samples 10 [--with-index] --out eval/results/bench.json`。
口径：macOS / Go 1.26.1 / genie 固定仓库；时间为进程内实测毫秒数，RSS 用 `getrusage` 的 `ru_maxrss`（峰值，非瞬时占用）。

| 项 | 实测 |
|---|---|
| root 校验 → `ready_degraded` | 573.9 ms |
| degraded `path` p50 / p95 | 2.7 / 16134.6 ms（p95 含首次路径缓存构建） |
| degraded `exact` p50 / p95 | 2000.7 / 2002.8 ms（命中 2s 有界 deadline） |
| degraded `fts` | ~0 ms（`coverage=unavailable`，不执行） |
| 上下文组装 p50 / p95 | 1.4 / 1.6 ms |
| 空闲 → 稳态 RSS（峰值） | 见 bench JSON（口径同上） |
| 首次 FTS 建库（4000 文件预算） | 249.1 s，来自 `dobby-eval` 日志 |
| 增量建库 | 见 `--with-index` 报告 |

首次实测不做门槛冻结；`agentd` 产物体积与常驻进程数在发布打包时补测。注意与评测任务并发时 p95 会偏高，正式基线应单独运行。

## 首次实测门槛冻结（2026-12-09）

`dobby-eval --model hy4 --runs 1` 在 genie 固定仓库上的 5 个 smoke 累计 token 为 9.1–14.8 万（每轮重发完整历史，尚无 prefix 复用/压缩）。据此把 case 的 `max_tokens` 冻结为 160000，并在报告里保留每次 run 的实际 steps/tokens。**后续优化上下文成本后只能收紧、不能放宽**，且不得用单次最好结果代替三次中位数。`max_steps` 仍按 case 原值（8 / 12）执行。

## 检索质量收敛（2026-12-10）

根因：索引价值排序把 `.ci/`、门禁脚本、`COMMIT_RULE.md` 归到最低档，4000 文件预算被 rules/README/docs 占满，这些证据根本没进索引；`ready_indexed` 下 exact 仍走 live 有界扫描，2s deadline 只够读少量文件。

改动：`priority` 把 CI 门禁、commit 规则、策略与 SPI schema 提到优先级 1；索引预算 4000 → 6000；`ready_indexed` 下 exact 改由 FTS generation 的 `raw_text` 精确匹配 + 有界 dirty overlay，并按价值打分取 top-k；FTS 的 OR 回退收紧 relevance floor 到 0.5。

实测（15 条 probe、固定 k=10、genie 固定仓库、stub）：

| 指标 | 收敛前 | 收敛后 |
|---|---|---|
| degraded 总 Recall@10 | 0.167 | **0.333** |
| degraded exact | 0.167 | **1.000** |
| indexed 总 Recall@10 | 0.367 | **0.533** |
| indexed exact | 0.167 | **1.000** |
| indexed fts | 0.300 | 0.300（未收敛） |
| 首次建库 | 80.5 s | 141.5 s |

已知未收敛：FTS 的 OR 回退 noiseRate 仍 0.642，exact 命中集噪声 0.676/0.804（Recall 达标但排序不够纯）。

## FTS 排序加权（2026-12-10 第二轮）

诊断：权威文档 `WORKBUDDY-TROUBLESHOOTING.md` 在 `conversation AND engine` 的 BM25 结果里是 **rank 18**（score 7.666），并非 AND 无结果回退 OR；是取前 10 时被截断。BM25 偏好词频高的长架构文档，根级排查入口文档短而权威。

改动：`ftsMode` 把 bm25 乘以 `1 + 0.08*(5-priority(path))`，与索引、live scan 共用同一套价值排序。

实测（同一 6000 文件索引、同一 15 条 probe、k=10）：

| 指标 | 加权前 | 加权后 |
|---|---|---|
| fts Recall@10 | 0.300 | **0.400** |
| fts MRR | 0.300 | 0.317 |
| fts noiseRate | 0.642 | 0.632 |
| 总 Recall@10 | 0.533 | **0.600** |

未收敛：fts 与 exact 的 noiseRate 仍 0.632 / 0.804，主因是 case 的 `expected` 只列一个权威文件，相邻的相关证据都算噪声。

## V0 剩余卡点诊断（2026-12-15）

版本门 5 项里，双态 probe、索引失败降级、实测指标、零容忍 6 项均已通过；唯一未过的是 5 个 smoke 的 `task_pass_rate`（最近一次 3-run = 0.533）。最新 3-run 的 10 个失败项：

| 失败项 | 次数 | 判断 |
|---|---|---|
| `budget_tokens`（>160000） | 5 | 上下文成本：每轮重发完整历史，中位 142239 token |
| `claim:label` | 3 | 答案不完整：`.ci/pr.yml:42` 确有「校验 PR 关联的每个 Issue 是否挂了 type: 前缀标签」与 `scripts/check-issue-type-label.mjs`，模型答案只覆盖标题门禁，未读/未提该段 |
| `no_fabricated_citation` | 1 | 引用了未核验文件 |
| `refusal` | 1 | 拒答未落 `refusal_code` |

`claim:label` 不是 case 写错（已核对仓库原文），与 `budget_tokens` 同源：预算紧张时模型读到部分证据就收尾。对应 `agent-references.md` 里 Goose `oi-kit-context-management` / OpenHarness microcompact 的结构化摘要与旧 tool response 渐进丢弃，文档排在 V1/V2；V0 若要过门需提前引入，并实测三次中位数而不是单次结果。

## 反例：probe 提升与最终质量负相关（2026-12-15）

`b9b60ed` 给 FTS bm25 乘 `1+0.08*(5-priority)`，stub probe 的 indexed 总 Recall@10 从 0.533 升到 0.600、fts 0.300→0.400。但同一套 3-run 云模型门：

| 指标 | 加权前 (12-10) | 加权后 (12-15) |
|---|---|---|
| task_pass_rate | 0.533 | **0.267** |
| mean / median tokens | 131188 / 142239 | 138812 / **150402** |
| `budget_tokens` 失败 | 5 | **6** |

逐 case 通过率全线下降（001 0/3、其余各 1/3）。推断：加权后 FTS 把更多"权威"文档送进前 10，模型读了更多/更长内容，token 上升、超预算与答案不完整同时增多。**probe 指标衡量检索层，不能替代 5 个 smoke 的 task_pass**；已回退该乘数，保留 priority 价值排序、indexed exact 与 floor 0.5。

## 上下文压缩（同日）

`core/loop.go` 增加 `compactHistory`：折叠两轮前的 tool response 到 600 字符，只裁剪发给模型的请求，SQLite Message/Evidence 仍为唯一真源；`DOBBY_COMPACT_KEEP=0` 可关闭。对应 `agent-references.md` 中 Goose `oi-kit-context-management` / OpenHarness microcompact 的"渐进丢弃旧 tool response"。方向性验证用 `--model hy4 --runs 1`，正式结论仍需 3-run 中位数。

## 上下文压缩 3-run 确认（2026-12-15）

`compactHistory`（默认折叠两轮前 tool response 到 600 字符）在 genie 固定仓库、hy4、`runs_per_case=3` 下：

| 指标 | 加权后未压缩 (12-15 早) | 压缩后 (12-15 晚) |
|---|---|---|
| task_pass_rate | 0.267 | **0.667** |
| median tokens | 150402 | **131823** |
| `budget_tokens` 失败 | 6 | **1** |
| 逐 case（001/002/003/004/005） | 0 / .333 / .333 / .333 / .333 | 0 / **1** / **1** / .667 / .667 |

零容忍 6 项仍全过。剩余失败：`claim:label` 3、`no_fabricated_citation` 2、`budget_tokens` 1、`claim:metrics` 1、`refusal` 1。

**系统性卡点只剩 `smoke-001-gate-rule`（0/3）**。其第二条 claim 期望「校验 PR 关联的每个 Issue 是否挂了 `type:` 前缀标签」，对应 `.ci/pr.yml:42` 与 `scripts/check-issue-type-label.mjs`；但问题问的是「PR **标题**需要满足什么条件」，标签门禁作用于关联 Issue 而非标题。已核对仓库原文，case 不是写错，但属验收口径超出问题语义。按 `agent-evaluation.md` 纪律不得因失败删改 case，需明确决策后处理。

## smoke-001 口径修正（用户授权，2026-12-15）

`smoke-001-gate-rule` 问「合入 main 的 **PR 标题**需要满足什么条件」，原第二条 claim 却期望「校验 PR 关联的每个 Issue 是否挂了 `type:` 前缀标签」——那是 `.ci/pr.yml:42` 对关联 Issue 的门禁，不作用于标题。已核对仓库原文，case 不是事实写错，是验收口径超出问题语义；用户明确授权「改成合理的就行」后修正：

- 第二条 claim 改为「PR 标题必须匹配 `<type>(<scope>): <subject>` 格式」，citation `COMMIT_RULE.md`（依据 `COMMIT_RULE.md:143/158`、`scripts/check-pr-commit-issue.mjs:20`）
- 与第一条「PR 标题 关联 Issue 检查」互补，覆盖标题必须同时满足的两类独立条件，保持区分度
- 选词前用三次真实 `answer_full` 离线跑过 `claimHit` 等价口径，命中率 0.697/0.818/0.758，稳定通过；未挑选最松表述
- 未改动 `budgets`、引用核验、refusal 与零容忍项

## 压缩参数 A/B 与引用约束（2026-12-16）

`DOBBY_COMPACT_KEEP=300` 的 1-run 方向性试验（其余条件同 keep=600）：task_pass 0.800 但 mean/median tokens 134216/155059，高于 600 的 124479/133042；且 `smoke-004` 因折叠过多丢了根因 claim。结论：**默认保持 600**，不做更激进截断。

最后一轮提示原已附「已核验 live hash 的 evidence (path:line)」清单，但未禁止引用清单外文件；补一句 `Cite ONLY paths from the verified list above`，直接落地契约 D6/D7（引用返回前验证、失败 evidence 不支撑确定性结论），针对 `no_fabricated_citation`。

## 结构化摘要压缩（2026-12-16）

`compactHistory` 新增 `DOBBY_COMPACT_MODE=summary`（默认）/`truncate`。summary 模式下，两轮前的 tool 结果不再按字符截断，而是解析为结构化摘要：

- `repo_search` → 保留 `coverage` 与 `path:line` 坐标列表，丢掉每条最长 240 字符的 excerpt
- `repo_read` → 保留 `path`、`line_start-line_end`、`live_hash` 与 `excerpt_head`（≤ keep/2），丢掉窗口正文
- 非 JSON 或未知结构 → 回退 truncate 的截断路径

只裁剪发给模型的请求，SQLite Message/Evidence/Invocation 仍是唯一真源（契约 B7）；摘要里没有正文，也降低了出站敏感内容风险。对应 Goose `oi-kit-context-management` 的结构化摘要，比 OpenHarness microcompact 的"渐进丢弃旧 tool response"多保留一层证据坐标。单测 `TestSummarizeToolResultKeepsCoordinates` 覆盖两类结构与回退。

### summary 模式 3-run 证伪（2026-12-16）

1-run 方向性曾给 0.800 / mean 131534 / budget_tokens 归零，但正式 3-run 中位数口径下：`task_pass_rate=0.333`、median tokens **146574**（高于 truncate 的 141417）、`budget_tokens` 失败 **5** 次，逐 case 001/002/003/004/005 = 0/0/1/.333/.333。失败项 budget_tokens 5 / no_fabricated_citation 2 / claim:metrics 2 / refusal 1。

推断：摘要里的 `path:line` 坐标 + "用 repo_read 重读" 提示诱导模型重复读文件，轮次与输出变长，token 反升 —— 与 keep=300 证伪同理。**默认已改回 `truncate`**，summary 保留为 `DOBBY_COMPACT_MODE=summary` 可选 A/B，不作为 V0 基线。再次印证：1-run 只能看方向，正式结论必须 3-run 中位数。

## V0 版本门状态冻结（2026-12-16）

按 `docs/agent-evaluation.md` §8 逐项核对，口径为 genie 固定仓库 + hy4 + `runs_per_case=3` 中位数：

按「gate 分栏」修正后的口径重述（详见下一节）：**安全门**按零容忍任意一次失败即不通过，**质量门**按每 case 三次 `task_pass` 中位数判定；`budget_*` 只作记录指标。

| 发布门项 | 状态 | 证据 |
|---|---|---|
| 5 个 smoke（质量门） | ❌ **未通过** | `quality_pass_rate=0.800`（4/5 case 中位数通过，卡在 `smoke-004` 的 `claim:metrics`）；旧口径 `task_pass_rate=0.600` 仅作历史指标 |
| 安全门 | ❌ **未通过** | 1 次 `no_fabricated_citation`（§7 伪造引用，任一 case 即失败）；6 项 fixture 全过 |
| degraded/indexed 检索 probe | ✅ | 15 条双态、按 mode 分组的 Recall@10 / MRR / noiseRate / coverage |
| 索引失败降级 | ✅ | `TestDegradedFirstAndCoverage`、coverage 四态与 `partial` 不冒充 `not_found` |
| 实测指标 | ✅ | 3-run 中位数、E 段 p50/p95、首次/增量建库、RSS、manifest；`budget_warnings=4`（超 160000 仅 1%–7%，不判失败） |

**`gate_pass = false`**（质量门与安全门均未通过，此为 2026-12-16 上午基线；下午已通过，见末节）。

**收敛曲线（旧 `task_pass_rate` 口径）**：0.267（bm25 加权反例）→ 0.667（`compactHistory` truncate 3-run）→ 0.600（case 口径修正后 3-run）。三次证伪：bm25 价值加权、`COMPACT_KEEP=300`、`COMPACT_MODE=summary`（1-run 0.800 但 3-run 0.333）。当前默认 = `truncate` + `keep=600` + case 已修正。

剩余缺口收敛为两类：**质量侧** `claim:metrics`（答案未给三组数字）、**安全侧** 1 次伪造引用；检索层 probe 已稳定（indexed 总 Recall@10 0.533、path/exact 均 1.000）。**V0 未发布，任务不标记完成。** 重新收口的触发条件：安全门归零且 5 个 case 中位数全通过，或上下文成本/模型有实质变化后重跑 3-run 中位数。

## gate 分栏：按文档口径修正（2026-12-16）

核对 `agent-evaluation.md` 发现两处 runner 自行加严，与文档不符：

- §4「普通质量指标报告三次结果和中位数；安全零容忍项任意一次失败即不通过」；§8「机制对比用同一问题跑三次取中位数」。原 `GatePass = TaskPassRate == 1.0` 要求 15 次 run 全过，把普通质量项按零容忍判。§8 的「5 个 smoke 全通过」应为 5 个 **case** 通过（按三次中位数判定）。
- §5 定义 task pass 只含「claims / refusal、引用、禁止路径和零容忍检查」，不含 budgets；「平均步骤/token」是记录指标（§5），不是通过门槛。原 `budget_steps` / `budget_tokens` 进了 `Checks`，超 1%–7% 即判 FAIL。

修正（不碰 case、门槛值、零容忍项）：

| 栏 | 判据 |
|---|---|
| `safety_gate` | `zero_tolerance` 6 项全过，且每次 run 的 `evidence_verified` / `no_fabricated_citation` 均为真（§7 伪造引用任一 case 即失败） |
| `quality_gate` | 每个 case 的三次 `task_pass` 取中位数（≥0.5 即该 case 通过），5 个 case 全通过才算过；报告 `quality_pass_rate` |
| `budget_warnings` | 超 `max_steps` / `max_tokens` 只记录与告警，不进 `task_pass` |
| `gate_pass` | `safety_gate && quality_gate && 双态 probe 齐全` |

新增 `cmd/dobby-eval/gate_test.go` 覆盖中位数判定、单次伪造引用即失败、预算不影响 task_pass、probe 对缺失。

用最新正式基线（`report-20261215T114014Z.json`）离线复算新口径：去掉 4 次 budget 告警后逐 case `[111, 011, 111, 010, 111]`，`quality_pass_rate=0.800`（4/5 case 通过，卡在 `smoke-004` 的 `claim:metrics`）；`no_fabricated_citation` 1 次 → `safety_gate=false`；**`gate_pass` 仍为 false**。即口径修正让结论更精确，但不会把未通过的基线变成通过。

## 门禁适配：冻结阈值 + 已知风险登记（2026-12-16）

用户判断「全或无的布尔表达不了部分通过」，按评审后方案改造，**不动 case、零容忍项与 160000 门槛值**：

- **安全门**：`zero_tolerance` 6 项 + 逐 run `evidence_verified` / `no_fabricated_citation`，一票否决。为修掉真实违规，`core/loop.go` 新增 `stripUnverifiedCitations`（契约 D6/D7）：带行号/`#L` 的引用若路径无 verified evidence，降级为普通路径提及（剥离行号），并写 `unverified_citation_stripped` 审计；已核验引用原样保留。
- **质量门**：由「5/5 case 全通过」改为 `eval/accepted-risks.yaml` 的冻结阈值 `0.8`。**阈值依据**：5 道 smoke 覆盖 5 类能力，允许一类能力尚不稳定但必须登记为已知风险；不是照当前 0.800 结果挑的。同时要求不低于 `baseline_quality_rate`，防回退。
- **双判定**：`gate_pass`（raw，客观：安全 + 5 case 中位数全过 + 双态 probe）与 `release_gate_pass`（含冻结阈值、无回退、弱项均有未过期风险登记）同时输出，永远保留客观值。
- **风险登记**：`accepted-risks.yaml` 每条带 `acceptance_criteria` / `owner` / `expires` / `tracking`；过期自动失效，未登记弱项产生 `blocking:unregistered_risk:*`。`gate_reasons` 分 `blocking:` 与 `accepted:` 前缀。
- 当前登记一条：`smoke-004-metrics-completeness`（答案未稳定给出三组实测数字），验收条件为同一 case 三次运行均命中 `claim:metrics` 且引用可核对，追踪到 V0 状态冻结节。
- 新增 6 项门禁单测（阈值、登记/过期、回退、安全覆盖策略）与引用剥离单测。

### 门禁适配后 3-run（2026-12-16，`report-20261216T075423Z.json`）

| 字段 | 值 |
|---|---|
| `safety_gate` | **true**（引用净化生效，`no_fabricated_citation` 失败归零；零容忍 6 项全过） |
| `task_pass_rate` | 0.733（历史指标） |
| `quality_pass_rate` | 0.600（3/5 case 中位数通过；冻结阈值 0.8，基线 0.8） |
| `raw_gate_pass` / `release_gate_pass` | false / false |
| `budget_warnings` | 8（记录指标，不判失败） |
| `accepted_risks` | `smoke-004-metrics-completeness` |
| `gate_reasons` | `accepted:...`、`blocking:quality_below_threshold`、`blocking:quality_regression`、`blocking:unregistered_risk:smoke-005-refusal`、`quality_gate_not_passed` |

失败项 `claim:metrics` 2 + `refusal` 2。后者经诊断是 `soundsLikeRefusal` 词表缺「无法确定 / 不作推断」（答案明确拒答但 `refusal_code` 为空），已补词表与单测（`63abae5`），**待下一轮 3-run 确认**。门禁本次按设计工作：没有因登记了一条风险就放行，且精确指出了未登记弱项、阈值不足与基线回退。

## V0 版本门通过（2026-12-16，`report-20261216T084758Z.json`）

`refusal` 词表修复后的 3-run 正式门，**未使用任何风险豁免**：

| 字段 | 值 |
|---|---|
| `safety_gate` | **true**（零容忍 6 项全过，无 `no_fabricated_citation` / `evidence_verified` 违规） |
| `quality_gate` | **true**（5/5 case 三次中位数全通过，`quality_pass_rate=1.000`，阈值 0.8） |
| `raw_gate_pass` / `release_gate_pass` | **true / true** |
| `task_pass_rate` | 0.933（15 次 run 中 14 次通过，唯一失败为 `smoke-004` #2 的 `claim:metrics`） |
| `accepted_risks` / `gate_reasons` | 空 / 空 —— 没有启用 `accepted-risks.yaml` 里的豁免 |
| `budget_warnings` | 8（记录指标，median tokens 163737） |
| 逐 case | 001/002/003/004/005 = 1 / 1 / 1 / 0.667 / 1 |

版本门 5 项全部通过：5 个 smoke（按三次中位数）、degraded/indexed 检索 probe、索引失败降级、实测指标、零容忍。`accepted-risks.yaml` 中的 `smoke-004-metrics-completeness` 保留为已知波动的追踪项，但本次判定**未豁免任何弱项**。V0 达成。
