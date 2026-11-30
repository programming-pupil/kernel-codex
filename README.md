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
| 10 | 写作中 | 任务模型：一轮就是一个任务，怎么准入、怎么收尾 |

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

## 本分支：第 9 课 提交队列与事件队列

| | |
|---|---|
| 上一课 | `course/08-exec` |
| 下一课 | 第 10 课 任务模型（写作中） |
| 本课的提交 | `git log --reverse --oneline course/08-exec..course/09-queues` |

这一课把引擎放到两个队列后面。exec 不再直接调 `engine.RunTurn`：它起一个会话（`session` 包），把提示词交进提交队列，再从事件队列里一个个读事件；引擎在会话自己的 goroutine 里跑。印出来的和上一课一样，上一课的测试一行没改。

- 提交队列：客户端往里放提交，每个提交一个 id。用户输入用 `StartTurn` 交，马上拿到回执：开了哪一轮（turn id 就是这次提交的 id），或者为什么没开（`not idle`，一轮正在跑）。控制类操作用 `Submit` 交，本课只有 `Shutdown`。队列最多放 512 个，满了提交的一方等。
- 事件队列：会话往里放事件，每个事件带着它回应的那个提交的 id。第一个事件是 `SessionConfigured`，不对应任何提交，id 为空；一轮的事件以 `TurnStarted` 开头、`TurnComplete` 结尾；`ShutdownComplete` 是最后一个。事件队列不设上限，引擎发事件从不等。
- 会话循环：一个 goroutine 按顺序取提交、分派；一轮另起一个 goroutine 跑，循环随时能接下一个提交。
- 关会话：`Shutdown` 停下正在跑的一轮、等它收尾，发 `ShutdownComplete`；会话的 ctx 结束也一样。之后提交、读事件都报 `ErrClosed`。提交队列从不 close：Go 往关了的通道发会 panic。

看一个会话里过了哪些提交和事件（`-x busy` 在一轮跑着时再交一次同样的问题）：

```bash
export OPENAI_API_KEY=你的钥匙
go build -o bin/kcodex ./cmd/kcodex
./bin/kcodex debug queue -x busy "tools 目录里有哪些文件？" "其中几个是测试文件？"
```

不联网、不要钥匙：`go test ./session -v` 查事件的顺序和 id、忙时不收、关会话；`go test ./session -run 'TestSlowClient|TestShutdownWithoutReading' -v` 是两个实验：客户端每个事件花 50ms，被回调时三个请求要等它，隔着队列 0ms 就发完；客户端一个事件不读，会话照样关得掉。

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
