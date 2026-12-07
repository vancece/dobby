# Otto · 安全与审批

> Otto 文档集 · 索引见 [README.md](./README.md)

威胁模型、S0/S1/S2 等级与平台矩阵、工具分级、审批自动模式、客户端设置 mode。

## 一、关于沙箱

**需要，但必须先明确威胁模型与平台能力。** 仓库内容、网页、消息和插件输出均视为不可信数据；主机已经失陷不在 Otto 的保护范围内。V0 只有内置 repo Knowledge，只读显式选择的仓库，不开放 shell 或通用 Tool；V1 才允许运行哈希固定的可信插件；后续命令执行必须进入独立沙箱进程。

安全能力分三级，启动时探测并记录到 Run；不能把策略声明当成 OS 已经执行：

| 等级 | 保证 | 允许的插件 |
|---|---|---|
| **S0 · 宿主策略** | 结构化 Tool、路径规范化与 symlink 校验、不传凭据、不提供 shell；不能阻止恶意进程绕过策略直接访问 OS | 仅哈希固定、用户明确安装的可信插件 |
| **S1 · 文件隔离** | 在 S0 上由 OS 限制可读写路径与进程能力 | 可运行半可信的本地插件 |
| **S2 · 文件 + 网络隔离** | 在 S1 上禁止直接出网；联网只能通过宿主 broker | 才允许处理不可信插件或需要受控联网的工具 |

| 平台 | S0 | S1 | S2 | 分期行为 |
|---|---|---|---|---|
| macOS | 支持 | 实验性 Seatbelt 后端 | 不承诺 | 未达到 S1 时只运行可信、哈希固定插件 |
| Linux | 支持 | Landlock | bubblewrap netns + 宿主 broker | 按探测结果启用；缺能力时对应 invocation fail closed |

- **macOS V0**：内置 repo provider 受宿主路径校验约束；不把 S0 声称为进程级隔离。
- **macOS V1**：只运行可信、哈希固定插件；`sandbox-exec` / Seatbelt 仅作为实验性 S1 后端，探测失败时不得声称已获得隔离。
- **Linux V2**：Landlock 提供 S1；需要 S2 时使用 bubblewrap network namespace 或等价机制禁止直接出网，再连接宿主 broker。bubblewrap 是部署依赖，会产生额外进程。
- **网络**：Landlock 只能按端口限制，bubblewrap 也不能直接按域名授权。域名 allowlist 必须由宿主 HTTP broker / allowlist proxy 执行，并与“插件禁止直接出网”同时成立。
- **凭据**：插件不直接读取凭据目录；宿主 broker 按调用注入短期、最小范围凭据，并对日志脱敏。
- **失败策略**：请求所需安全等级高于当前平台能力时，该请求 fail closed；无需该等级的纯对话和可信只读检索可以继续。

“整行命令链求值”只能作为提示或附加检查，不能作为安全边界；shell 展开、脚本和解释器会绕过字符串级分类。真实边界必须由结构化工具授权、OS 隔离和网络 broker 共同提供。

## 二、能力调用分级与审批

从 V1 起，`policy.yaml` 对所有结构化 **Capability invocation** 做决策，不只覆盖 Tool。执行顺序固定为：资格集检查 → input schema → policy / Inspector → 必要审批 → Hook → Execute → output / evidence 验证 → 审计。V0 只有固定的只读 repo 参数与路径门。

Inspector 结果统一为四态，并写入 Run decision：

| 结果 | 语义 |
|---|---|
| `Allow` | 满足策略，可执行 |
| `AllowAuto` | 原本需要批准，但命中用户显式配置的 `auto_scope`；仍完整审计 |
| `RequireApproval` | 暂停当前 Run，用户批准后从同一状态恢复 |
| `Deny` | 不执行；返回稳定拒绝原因 |

风险分级：

| 档 | 例子 | 默认动作 |
|---|---|---|
| **Observe**（只读） | Knowledge 检索、读取工作区文件、`git status` | 能力集、scope 与路径检查通过后放行 |
| **本地变更** | 编辑项目文件、测试、格式化 | 沙箱内执行且默认询问；后续可按策略收窄 |
| **对外动作** | 装包、删目录、改远程、外发消息、新域名访问 | 一律询问；读凭据文件直接拒绝 |

Skill 的 metadata 与正文加载属于上下文披露，不产生副作用，但其 `allowed_tools` 只能进一步收窄 Tool 资格集；不能授予新权限。Knowledge、memory、Tool 和未来 Delegate 都使用同一个 invocation envelope 与 Inspector 链。Hook 是宿主扩展点，不得绕过主调用的 decision。

规则：默认拒绝、`Deny` 覆盖其他结果、授权绑定 capability + operation + 参数 + scope + identity；高风险写入使用二阶段确认与幂等键，审批超时按拒绝处理并记为一等事件。V0 不提供任意 shell。后续若增加 shell，命令链解析只能作为附加提示，真实边界仍由结构化授权、OS 沙箱和网络 broker 提供。审核提醒属于审批门，**不是安全边界**。
### 审批自动模式开关

V2 的 `policy.yaml` 提供统一开关，把指定的低风险 `RequireApproval` 操作改为自动批准：

```yaml
approval:
  mode: manual            # manual（默认）| auto
  auto_scope: ["memory.propose"]
  never_auto: ["对外动作类 capability"]
```

| 约束 | 说明 |
|---|---|
| 只跳过 approve 一步 | 启用集求交、`deny` 覆盖、`S0/S1/S2` 探测、凭据 broker、默认断网、路径校验与审计全部照常执行 |
| 默认 manual | 符合「默认拒绝」；切到 auto 是一次显式策略变更，`policy_version` 变化并写入 Run replay |
| 作用域受限 | `auto_scope` 只放候选写入类低风险能力；`never_auto` 中的对外动作（装包、删目录、改远程、外发消息、新域名访问）永不自动批准 |
| 可区分可回滚 | 审计记录 `approval: manual | auto` 与来源，自动批准的条目仍可 `supersede` / `revoke`，版本与 `memory_refs` 不省略 |

开关不改变 Operation 清单，只改变 `capability_gate` 对命中 `auto_scope` 的决策结果（`RequireApproval` → `AllowAuto`）。
### 客户端可设置 mode（后置）

预期客户端可以设置 `approval.mode`，但**客户端只是设置入口，服务端是策略权威**：

| 要求 | 说明 |
|---|---|
| 权威在服务端 | 客户端提交设置请求，`agentd` 校验身份、白名单与策略后写入 `policy.yaml`；客户端不持有状态，也不直接改配置文件 |
| 分期路径 | V2 由本地 CLI + 配置文件设置；V3 远程入口具备认证、TLS、来源限制与身份映射后，由 `gateway` 暴露受保护的策略设置接口并供客户端使用 |
| 切换本身是敏感操作 | 改 mode / `auto_scope` / `never_auto` 属于策略变更，需身份授权与审计；`never_auto` 不允许通过自动模式自身放宽 |
| 可观测可回放 | 每次变更记操作者、时间、旧值与新值，产生新 `policy_version` 并写入后续 Run replay；运行中 Run 使用其发起时的版本，不中途切换 |
| Agent 无权自改 | Agent 不能通过 capability 调用提升审批等级；模式变更只能来自用户或部署配置 |

这保证「自动模式」是用户显式授予的便利，而不是插件或提示注入可以自行打开的旁路。
