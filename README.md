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
| 12 | 写作中 | 插队：运行中追加的消息怎么不丢、不乱 |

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

## 本分支：第 11 课 中断

| | |
|---|---|
| 上一课 | `course/10-tasks` |
| 下一课 | 第 12 课 插队（写作中） |
| 本课的提交 | `git log --reverse --oneline course/10-tasks..course/11-interrupt` |

这一课让一轮随时停得下来，而且只停这一轮：模型走偏了，停住它，纠正一句接着聊，会话还在。

- 中断是一个提交：`Interrupt` 和别的提交一起排队。会话循环处理到它时停下这一轮，等它停完、发出 `TurnAborted` 才取下一个提交，所以紧跟着的 `StartTurn` 一定开得了。空闲时 `Interrupt` 什么都不做。
- 两种结局：一轮自己跑完（包括出错）是 `TurnComplete`，被停是 `TurnAborted`（带原因 `interrupted`），只发一种，客户端不用从错误里猜。关会话停下的那一轮也是 `TurnAborted`。
- 两层都不死等。工具那层：每个调用在自己的 goroutine 里跑，被停就不等它，结果记 `aborted by user after N.Ns`，还没跑的调用记 `aborted before dispatch`。任务那层：等 100ms，等不到就丢下这一轮。Go 杀不掉 goroutine，丢下之前先收回它的通行证（permit）：写历史、读历史、发事件都要拿着通行证，收回以后它做什么都是空操作；它迟到的报到按 turn id 认出来丢掉。
- 停得干净：停下以后什么都不删。落单的调用补一条 `aborted`，最后记一条 `<turn_aborted>` 标记（Codex 的原话），下一轮模型知道上一轮是被用户打断的、工具可能只跑了一半。
- `kcodex exec` 的 Ctrl+C 只停这一轮（交一个 `Interrupt`），印 `turn interrupted`、退出码 1；第二下 Ctrl+C 照常杀掉 kcodex。

看一条命令被打断、下一轮模型怎么知道（`-x interrupt`：第一个问题或命令一开始就交 `Interrupt`）：

```bash
export OPENAI_API_KEY=你的钥匙
go build -o bin/kcodex ./cmd/kcodex
./bin/kcodex debug queue -x interrupt "!sleep 30" "上一条命令跑完了吗？只答「跑完了」或「被打断了」，再给出退出码。"
```

不联网、不要钥匙：`go test ./session ./engine -run Interrupt -v` 查中断的事件、两层不等、通行证、迟到的报到、补调用和标记；`go test ./session -run 'TestInterruptTimes|TestInterruptLeavesHistory' -v` 是两个实验：四种「卡住」（等模型、跑 `sleep 30`、不守 ctx 的工具、不守 ctx 的模型）各停多快、谁兜住的；停在第二个调用上以后，下一个请求里的每一条。

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
