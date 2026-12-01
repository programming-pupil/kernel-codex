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
| 14 | 写作中 | 即时打断：插队消息怎么立刻生效 |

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

## 本分支：第 13 课 工具流水线与读写闸门

| | |
|---|---|
| 上一课 | `course/12-steer` |
| 下一课 | 第 14 课 即时打断（写作中） |
| 本课的提交 | `git log --reverse --oneline course/12-steer..course/13-tool-pipeline` |

模型一封回信里常常同时要好几个文件。上一课以前，kcodex 等整封回信到齐，再一个接一个跑；这一课让调用一到就开跑，只读的几个一起跑，会改东西的单独跑，结果照样按调用的顺序记进历史。

- 另起一个 goroutine 读流（`model.Feed`），事件进 channel。流式回信那课留下的取舍在这里兑现：读的人在两次 `Recv` 之间忙别的，空闲钟也算进去；现在读流的 goroutine 一直在读，钟量的是服务器。
- 这一轮的 goroutine 用一个 `select` 同时等三样：流里来了事件、哪个调用跑完了、ctx 结束。记历史、发事件、决定谁开跑，都只有它做。
- 两种时机（`engine.Config.Process`，对应 Codex 的 `[responses] process_mode`）：`AfterComplete` 回信到齐再记、再跑，零值，06–12 的测试一行不改；`Streaming` 条目一到就记，调用一到就开跑。`exec` 用 `Streaming`。
- 结果等回信到齐、按调用的顺序记，一封回信的调用都排在结果前面。`Streaming` 下回信中途断了，收到的条目留着，已开跑的调用跑完记上结果再报错，模型下次看得到它跑过。
- 读写闸门（`engine.Config.Parallel`，对应 Codex 的 `supports_parallel_tool_calls`）：能并行的调用连着一起跑，其余的单独跑：等前面的都跑完，它跑的时候后面的都等。放行按调用的顺序，由这一轮的 goroutine 自己数，不用锁：Go 的 `sync.RWMutex` 不保证先来先得，goroutine 谁先跑到 `Lock` 也不一定。
- `read_file`、`list_dir` 只读，标成能并行（`tools.Parallel`，`Registry.Parallel` 按名字回答）。
- 被中断时照中断那课：在跑的记 `aborted by user after N s`，还没轮到的记 `aborted before dispatch`。

在时间线上看一轮（`-mode` 选时机，`-serial` 让每个调用都单独跑，`-delay` 让每个调用都慢一点）：

```bash
export OPENAI_API_KEY=你的钥匙
go build -o bin/kcodex ./cmd/kcodex
./bin/kcodex debug pipeline -delay 1s "同时读 go.mod、Makefile、.golangci.yml，告诉我要哪个 Go 版本。"
./bin/kcodex debug pipeline -delay 1s -mode after-complete -serial "同时读 go.mod、Makefile、.golangci.yml，告诉我要哪个 Go 版本。"
```

不联网、不要钥匙：`go test ./cmd/kcodex -run TestDebugPipelineTimes -v` 是本课的实验，三个调用每 100ms 到一个、回信 400ms 到齐、每个调用 300ms，四种跑法各用多久；`go test ./engine -run 'Streaming|Parallel|Alone' -v` 查边收边跑、结果的顺序、断流、中断、闸门；`go test ./model -run Feed -v` 对照两种读流的空闲钟。

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
