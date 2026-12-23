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
| 31 | `course/31-chat-adapter` | 协议适配器：只有 Chat Completions 的服务怎么接，丢掉的能力怎么告诉引擎 |
| 32 | `course/32-websocket` | WebSocket 传输：一条长连接连续发请求，只发新增的部分 |
| 33 | `course/33-prewarm` | 预热：启动和空闲时先把模型会话连好，第一句话更快 |
| 34 | `course/34-models-refresh` | 模型列表刷新：从服务端拉模型、缓存与过期 |
| 35 | `course/35-switch-model` | 中途换模型：历史读不懂或装不下怎么办 |
| 36 | `course/36-reroute` | 改道与备用模型：服务器换了模型、回答被安全检查拦住怎么办 |
| 37 | `course/37-daybreak` | 安全访问档（Daybreak）：告诉服务器这一轮按哪档安全规则跑 |
| 38 | `course/38-rollout` | 先写盘再投递：rollout 记录器，进程崩了会话不丢 |
| 39 | `course/39-resume` | 恢复与续跑：接着上次跑，没跑完的那一轮怎么办 |
| 40 | `course/40-suspend` | 挂起与接回：进程要退出时把没跑完的一轮存下来，下次接着跑 |
| 41 | `course/41-thread-manager` | 线程管理器：一个进程管多个线程，同一线程不能恢复两次 |
| 42 | `course/42-state-index` | 状态库：用 SQLite 建索引，索引和 rollout 不一致听谁的 |
| 43 | 写作中 | thread-store：会话存储接口，本地、内存、远程可以换，长历史分页读 |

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

## 本分支：第 42 课 状态库

| | |
|---|---|
| 上一课 | `course/41-thread-manager` |
| 下一课 | 第 43 课 thread-store（写作中） |
| 本课的提交 | `git log --reverse --oneline course/41-thread-manager..course/42-state-index` |

会话一多，`exec resume -last` 要找「在这个目录最后跑的那个会话」，没有索引就只能把 sessions 下的文件按修改时间一个个读出来比；以后列会话，更得每个文件都读一遍。Codex 为此在 SQLite 里建了一张 threads 表。这一课给 kcodex 加一个索引：新的 `state` 包，kcodex home 里一个 `state_1.json`，每个会话一行（id、文件、最后在哪个目录跑、第一句话、模型、用了多少 token 等），每一行都从 rollout 文件读出来，记着读到第几个字节，只读写完的整行，半行留到下次。

索引不能跑在文件前面：会话把东西写进文件以后才更新它（开轮落盘、一轮收尾、会话关掉时，`rollout.Options.Written`），读的是文件，不是内存里还没写下去的东西。写索引失败只是索引落后，会话照常跑。写索引时先写新文件再改名，跨进程用一把 flock。

两边对不上时，内容听文件的。按 id 找：先看索引的行，核对文件在不在、第一行是不是这个会话，不对就搜文件夹，把索引修好。`-last`：按索引的先后试，文件的大小和修改时间跟行里记的一样，这一行就是文件现在的样子（git 的索引也这么判断文件改没改），变了就从记下的位置接着读；第一个对得上的就是，再核对一下它的第一行。一个都对不上，才扫文件夹（Codex 的「A usable SQLite candidate is authoritative」），没变的文件照样不读。5000 个会话时，`-last` 要找的排在第 2500 个，从 299 ms 降到 13 ms；列全部会话从 590 ms 降到 7 ms。索引删了，就从文件重建；读不了，就挪进 `db-backups`、重建、提醒一句。

- `state`（新）：`Open`（没有就建，读不了就挪走重建）、`Index.Sync`、`Index.Find`、`Index.Latest`、`Index.Rows`、`Row`、`Path`。
- `rollout`：`Options.Written`，写进文件之后回调。
- `session`：一轮收尾的事件写进文件、flush 之后才投递出去。
- `kcodex` 库：`Config.Index`；`ResumeID` 有索引就按索引找。
- `cmd/kcodex`：exec 打开索引（`-ephemeral` 不开），resume 按它找，坏了提醒；帮助里加一段。
- 改了 1 个旧测试 `TestExecResume`，单独一个提交：它用改文件时间假装「后写」，现在改完还得告诉索引。没加新的第三方依赖：标准库没有 SQLite，索引用 JSON 文件。

```bash
make test
go test -run 'Open|Sync|Find|Latest|Lookup' -v ./state
go test -run 'Index' -v ./kcodex ./cmd/kcodex
```

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
