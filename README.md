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
| 13 | 写作中 | 工具流水线与读写闸门：多个工具怎么又快又安全 |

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

## 本分支：第 12 课 插队

| | |
|---|---|
| 上一课 | `course/11-interrupt` |
| 下一课 | 第 13 课 工具流水线与读写闸门（写作中） |
| 本课的提交 | `git log --reverse --oneline course/11-interrupt..course/12-steer` |

这一课让一轮在跑的时候还能补一句：模型干到一半，你说「只看测试文件」，它下一步就照着做，这一轮不停。上一课只能停，这一课能补。

- 三个入口：`StartTurn` 只在空闲时开一轮（不变，忙时回 `not idle`）；`StartOrSteer` 空闲就开、忙就插进正在跑的那一轮（像聊天框里按回车）；`Steer` 只插，还要说插哪一轮，那一轮已经换了就回 `expected turn mismatch`，带上实际在跑的是哪一轮，客户端自己决定。
- 插进来的话先放进这一轮自己的缓冲（带锁，一轮一个），循环只往里放、马上回执，不写历史。这一轮在每个请求发出之前自己取出来记进历史，排在本圈工具结果后面，一句一条 user 消息，按到达顺序。正在飞的那个请求带不上，下一个请求一定带上。
- 要不要再请求的第三个理由：缓冲里有话。模型已经给了最终回答也再问一次。
- 回执 `steered` 只说收下了；模型看到的那一刻是 `InputRecorded` 事件，紧跟着带上它的那个请求。
- 收尾那一刻不丢：这一轮在还名额、报到之前，拿着缓冲的锁看最后一眼。有话就在同一个 goroutine 里接着跑，名额一直拿着；没话就在同一把锁里把门关上。门关了以后来的话，循环先等这一轮报到、收完尾，再当空闲时来的处理。
- 没送到模型的话：这一轮出错收尾、或者是用户命令那一轮，收尾时记进历史，下一轮模型看得到；被中断时丢掉（用户自己停的）。

看一句话插进正在跑的一轮（`-x steer`：第一个参数开一轮，它的第一个请求一发出，就把后面的参数插进去）：

```bash
export OPENAI_API_KEY=你的钥匙
go build -o bin/kcodex ./cmd/kcodex
./bin/kcodex debug queue -x steer "列出 session 目录里的文件。" "只要测试文件，按「测试文件 N 个：…」回答。"
```

不联网、不要钥匙：`go test ./session ./engine -run 'Steer|Pending|NoUserMessage|TurnBusy' -v` 查缓冲、三个入口、几种拒绝、收尾赛跑、没送到的话去哪；`go test ./session -run 'TestSteerWhenSeen|TestSteerFates' -v` 是两个实验：一轮三圈，在四个时刻插一句，各由哪个请求带上；正常、出错、中断、用户命令四种收尾，插进来的话各去了哪。

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
