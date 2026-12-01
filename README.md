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
| 15 | 写作中 | 错误分类与重试：断网、限流、卡住的流分别怎么办 |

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

## 本分支：第 14 课 即时打断

| | |
|---|---|
| 上一课 | `course/13-tool-pipeline` |
| 下一课 | 第 15 课 错误分类与重试（写作中） |
| 本课的提交 | `git log --reverse --oneline course/13-tool-pipeline..course/14-instant-interrupt` |

插队那课，插进来的话要等正在收的这封回信写完，下一个请求才带上它。模型在写一篇长回答时，用户说「不用写了」，还得等它写完。这一课让插进来的话马上生效：这一轮不再等正在收的回信，下一个请求马上带上它。

- 打断的只是「收回信」：关掉这个请求的流，回信剩下的不要了；这一轮不结束，不发 TurnAborted，接着发下一个请求。和中断不一样：正在跑的工具不停，跑完照样记结果。
- 引擎多一个 `engine.Config.Preempt`（一个 channel），只在收回信时听。读流和工具分开两个 ctx，打断只取消读流的那个。
- 被打断的回信留什么，看 `Config.Process`：收齐再跑一条不留；边收边跑留下已经收到的条目，里面的调用跑完、结果按顺序记。回信收齐以后来的插话不打断，等这一圈收尾（插队那课的做法）。
- 这一轮的 goroutine 先看信号、再取事件：两个都就绪时 `select` 随机挑，可能接着处理用户插话之后的事件，连 `Completed` 都会，调用也就开跑了。
- 信号从每一轮的缓冲来：放进输入时发一个值，取走输入时把值也取走，同一把锁。值要是比输入活得长，带着这条输入的下一个请求一发出去就会被它白白打断。
- 开关 `session.Config.InstantInterrupt`，零值是关，前几课的测试一行不改。Codex 的 `instant_interrupt` 标的是开发中，但默认开。

在时间线上看（问一篇长文章，4 秒后插一句短问题；`-instant=false` 是插队那课的做法，`-mode after-complete` 收齐再跑）：

```bash
export OPENAI_API_KEY=你的钥匙
go build -o bin/kcodex ./cmd/kcodex
./bin/kcodex debug preempt -after 4s "用 800 字介绍 Go 的 goroutine 和 channel，分三节写。" "不用写文章了，只用一句话告诉我 goroutine 是什么。"
./bin/kcodex debug preempt -instant=false -after 4s "用 800 字介绍 Go 的 goroutine 和 channel，分三节写。" "不用写文章了，只用一句话告诉我 goroutine 是什么。"
```

不联网、不要钥匙：`go test ./cmd/kcodex -run TestDebugPreemptTimes -v` 是本课的实验，模型 2 秒写完一篇长回答、0.5 秒时插话，开着和关着各用多久；`go test ./engine -run Preempt -v` 查打断时停什么、留什么、谁先；`go test ./session -run 'InstantInterrupt|PendingInputArrived' -v` 查会话的开关和信号。

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
