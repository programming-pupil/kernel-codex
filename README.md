# kernel-codex：用 Go 从零手写 Codex

对照 OpenAI Codex 的真实源码（rust-v0.172.0），用 Go 一步一步写出一个能读代码、跑命令、改文件的编程 Agent，叫 kcodex。

- **对照真源码**：每一课都给出 Codex 里对应的文件和行号。版本锁定 rust-v0.172.0，写课期间不追新。
- **一课一个分支**：每课都在上一课的分支上往前写，一步一个提交。顺着提交往后看，就能看到代码是怎么一步步长出来的。
- **每一步都能验证**：每课都带测试，CI 在每个课程分支上跑格式检查、静态检查和测试。
- **结构对齐 Codex**：照 Codex 的架构来搭，从中心那条 run_turn 循环写起，一层层往外长。

![Codex 架构全图：框旁标的是在第几部分讲](docs/images/架构全图.png)

## 课程地图

先让最小闭环跑起来，再一层层往外加。同一个专题放在一处讲完。

![课程地图](docs/images/课程地图.png)

## 进度

| 课 | 分支 | 内容 |
|---|---|---|
| 00 | `course/00-intro` | 导论：Codex 由哪几部分组成，搭好 kcodex 的骨架 |
| 01 | `course/01-model-api` | 调用一次模型：Responses API 发了什么、收到什么 |
| 02 | `course/02-function-calling` | 函数调用：调用和结果为什么必须成对，推理内容怎么带回 |
| 03 | `course/03-conversation-items` | 对话条目：历史长什么样，才能原样发回给模型 |
| 04 | `course/04-model-interface` | 模型接口与假模型：不联网、不花钱怎么测 agent |
| 05 | `course/05-streaming` | 流式回信：SSE 一行行到达，怎么变成事件 |
| 06 | `course/06-agent-loop` | 最小 agent loop：请求 → 执行工具 → 回填 → 再请求，什么时候结束 |
| 07 | `course/07-tool-registry` | 工具接口与注册表：加工具不改引擎 |
| 08 | `course/08-exec` | 第一个能用的命令行：exec 模式，看到 agent 每一步 |
| 09 | `course/09-queues` | 提交队列与事件队列：客户端和引擎怎么解耦 |
| 10 | `course/10-tasks` | 任务模型：一轮就是一个任务，怎么准入、怎么收尾 |
| 11 | `course/11-interrupt` | 中断：一轮随时停下、停得干净 |
| 12 | `course/12-steer` | 插队：运行中追加的消息怎么不丢、不乱 |
| 13 | `course/13-tool-pipeline` | 工具流水线与读写闸门：多个工具怎么又快又安全 |
| 14 | `course/14-instant-interrupt` | 即时打断：插队消息怎么立刻生效 |
| 15 | `course/15-retry` | 错误分类与重试：断网、限流、卡住的流分别怎么办 |
| 16 | `course/16-library-api` | 库 API：别人怎么把引擎嵌进自己的程序 |
| 17 | `course/17-testing` | 测试与调试：四层测试、调试场景，后面每课都靠它验 |
| 18 | `course/18-config` | 分层配置与项目信任：用户级、项目级、命令行怎么合并，陌生项目的配置能不能信 |
| 19 | `course/19-profiles-features` | profile、功能开关与配置校验：一键切换整组配置，实验功能怎么开关 |
| 20 | `course/20-admin-constraints` | 管理员约束：公司强制下发的配置，用户改不掉，多层约束叠加听谁的 |
| 21 | `course/21-config-writeback` | 改配置写回与热加载：界面里改的设置怎么存回 config.toml，正在跑的会话怎么用上 |
| 22 | `course/22-model-catalog` | 模型元数据目录：每个模型的窗口、能力、默认值从哪来 |
| 23 | `course/23-session-settings` | 会话设置：运行中改模型、推理强度、审批、工作目录，从哪一刻起生效 |
| 24 | `course/24-request-params` | 按模型定请求参数：推理强度、推理摘要、verbosity |
| 25 | 写作中 | Responses Lite：工具说明书放进 input，按模型换一种请求写法 |

课程持续更新，最后一课的代码就是 main。

## 怎么跟着学

```bash
git clone https://github.com/programming-pupil/kernel-codex.git
cd kernel-codex
git switch course/00-intro     # 切到某一课的分支
git log --reverse -p           # 从第一个提交往后看，每一步改了什么
make lint test build           # 格式检查、静态检查、测试、构建
```

自己动手时，从上一课的分支开一个自己的分支，比如 `git switch -c my-01 course/00-intro`，照本课的目标写一遍，跑通本课的测试。

## 配套课件和视频

代码在这里免费看。每一课的完整课件和视频讲解，放在知识星球「从根上理解 AI」的源码手写篇专栏：

- 用流程图、时序图把每一条调用链画清楚；
- 配 Codex 源码截图，标出关键的几行；
- 配真实的终端截图和 dlv 单步调试截图；
- 学的时候遇到问题，可以直接在星球里提问。

<img src="docs/images/星球二维码.jpg" width="280" alt="微信扫码加入知识星球「从根上理解 AI」">&nbsp;&nbsp;&nbsp;&nbsp;<img src="docs/images/微信二维码.jpg" width="250" alt="微信扫码加我好友">

左边扫码加入知识星球，右边扫码加我微信。

## 本分支：第 24 课 按模型定请求参数

| | |
|---|---|
| 上一课 | `course/23-session-settings` |
| 下一课 | 第 25 课 Responses Lite（写作中） |
| 本课的提交 | `git log --reverse --oneline course/23-session-settings..course/24-request-params` |

请求里的推理强度、推理摘要、verbosity、service tier，用户可以设，也可以不设。这一课让它们听模型的：没设的取这一轮模型目录条目里的默认，别名按模型换算，模型不收的不发。会话中途改推理强度，对读 `configuration_update` 的模型不改请求顶层，改成在用户这句话后面追加一条，前面的缓存不断。

- `codexapi`：请求加 `service_tier`、`text`（verbosity），`reasoning` 加 `summary`；新条目 `configuration_update`；流里认推理摘要的 `part.added`、`text.delta`、`text.done` 和推理原文的 `reasoning_text.delta`。
- `models`：条目加 `multi_agent_reasoning_effort`、`supports_reasoning_effort_updates`、`service_tiers`。`Info.Params` 算出一个请求发什么：推理强度没设取默认，`ultra` 换成多 agent 那档（没有就 `max`，再没有取最高档），`persistent` 发 `disabled`；推理摘要没设取默认（打包的目录全是 `none`，所以默认不要摘要），模型收才发；verbosity 模型收才发；service tier 只发目录列出的和 `flex`，`fast` 就是 `priority`，`default` 不发。`Warnings` 用 Codex 的原话说哪些设了却没发。
- `session`：每一轮开始时按设置里的模型查条目、算参数，换了模型的下一轮跟着新模型走；`Session.Model` 是现在这个模型的条目。设置加推理摘要和 service tier。
- 中途改推理强度：模型读 `configuration_update` 时，同一个模型的第一轮钉住请求顶层的推理强度，记一条作基线；以后变了才在用户输入后面再记一条，顶层照发钉住的。模型不读、推理强度 API 不认识时不钉、不记；发给不读的模型时，请求里去掉这些条目，历史里留着；连着几条只发最后一条。
- 门面和配置：`kcodex.Config` 加 `Summary`、`Verbosity`、`ServiceTier`；读 `model_reasoning_summary`、`model_verbosity`、`service_tier`、`hide_agent_reasoning`。`config/defaults.toml` 去掉写死的 `model_reasoning_effort = "medium"`：没设就按模型取默认。`exec` 开头写真正发出去的推理强度、推理摘要、service tier，推理摘要在推理条目收完时打印。
- 调试命令：`debug queue -catalog` 按目录定参数，显示记下的 `configuration_update`、每次回复的缓存命中和推理 token，认 `/summary`、`/tier`；`debug events -s` 要推理摘要，片段边来边打；`debug models` 多两行。
- 测试工具：假 API 会发推理摘要（`apitest` 编四种推理事件，`modeltest.Summarized`）。
- 旧测试：去掉 medium 默认改了 6 个测试文件里跟默认值有关的几行；`kcodextest` 的三个快照各变一行（测试的模型不在目录里，走兜底条目，兜底的推理摘要默认 `auto`）。没加新的第三方依赖。

```bash
make test
go test -run 'Params|Effort|Updates|SessionModel|SettingsSummary' -v ./models ./session
go test -run 'AgentParams|NewChecksSummary' -v ./kcodex
go run ./cmd/kcodex debug models gpt-6.2-sol
go run ./cmd/kcodex debug queue -catalog -m gpt-6.2-sol "第一问" "/effort high" "第二问" "第三问"
go run ./cmd/kcodex debug events -e high -s auto "1 到 200 的整数里，有多少个既不能被 3 整除、也不能被 5 整除？只答数字。"
```

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
