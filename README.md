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
| 25 | `course/25-responses-lite` | Responses Lite：工具说明书放进 input，按模型换一种请求写法 |
| 26 | `course/26-model-providers` | 多 provider：Azure、Ollama、自建网关怎么接 |
| 27 | `course/27-provider-credentials` | provider 的凭据：环境变量、命令取令牌、网关 OAuth，云厂商（Bedrock、Vertex）怎么接 |
| 28 | `course/28-local-models` | 本机模型：--oss 一键接 Ollama、LM Studio |
| 29 | `course/29-http-layer` | HTTP 层：代理、自定义证书，所有出站请求走同一个客户端 |
| 30 | `course/30-request-metadata` | 每次请求带的元数据：谁在问、哪个会话哪一轮、粘性路由 |
| 31 | 写作中 | 协议适配器：只有 Chat Completions 的服务怎么接，丢掉的能力怎么告诉引擎 |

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

## 本分支：第 30 课 每次请求带的元数据

| | |
|---|---|
| 上一课 | `course/29-http-layer` |
| 下一课 | 第 31 课 协议适配器（写作中） |
| 本课的提交 | `git log --reverse --oneline course/29-http-layer..course/30-request-metadata` |

kcodex 发出的每个请求都说清谁在问。请求头 `originator: kcodex` 和 `User-Agent: kcodex/版本 (系统 版本; 架构) 终端`，格式照 Codex，名字是 kcodex 自己的，不冒充 Codex；终端名来自环境变量，不合规矩的字符换成 `_`，换行进不了请求头。每个请求还带上哪个安装、哪个会话、哪一轮：安装 id 存在 kcodex 家目录的 `installation_id` 里，第一次用时写，加锁，几个进程同时启动也只有一个；会话 id 是 UUIDv7，线程 id 就是它；轮次 id 是提交号。这些放在请求头（`session-id`、`thread-id`、`x-codex-turn-metadata`）和请求体的 `client_metadata` 里，名字照 Codex，服务器认的是这些名字。`x-client-request-id` 每个 HTTP 请求一个新的，照 API 文档（Codex 填的是线程 id）。`config.toml` 的 `[responses_api_metadata]` 是用户自己加的，规矩照 Codex（最多 16 条，键短，不能用 kcodex 自己的键），值的长度按发出去的样子算，整段一定在 8096 字节以内；项目的配置不许设。粘性路由：一轮里服务器回了 `x-codex-turn-state`，这一轮之后的请求都带回去，只认第一个，下一轮重新开始。

- `httpclient`：`Identity`、`UserAgent`、`Factory.WithIdentity`：这个 Factory 建的客户端，每个请求都带上 originator 和 User-Agent，调用方自己设了的不换。
- `ids`（新包）：UUIDv4、UUIDv7，手写，不加依赖。
- `config`：`InstallationID`（加锁读写 `installation_id`）；`Values.ResponsesAPIMetadata`，错了说是哪条、哪一层设的。
- `model`：`Metadata`（轮次元数据的 JSON、`client_metadata`、请求头）、`CheckExtra`；`Prompt.Meta`、`Prompt.TurnState`。
- `codexapi`：请求自己的头盖过 provider 的同名头；`Client.RequestID`；`TurnState`。
- `engine`：每个 `RunTurn` 一个 `TurnState`，重试的、插话后重发的都带它。
- `session`、`kcodex`：`Session.ID`；`Config.InstallationID`、`Config.Metadata`（New 也查）。
- `model/modeltest`、`codexapi/apitest`：元数据和粘性路由的令牌单独记（`Metas`、`TurnStates`），`Prompts` 不带，旧快照不变；`Reply.Header`。
- `cmd/kcodex`：exec 读写安装 id，拿不到就不启动；所有出站请求带 originator 和 User-Agent。
- package main 的测试家目录换成临时目录（单独一个提交：exec 要往家目录里写安装 id）；旧测试没改，没加新的第三方依赖。

```bash
make test
go test -run 'Identity|UserAgent|InstallationID|Metadata|RequestID|CheckExtra|TurnState' -v ./httpclient ./config ./model ./codexapi ./kcodex ./cmd/kcodex
```

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
