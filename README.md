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
| 17 | 写作中 | 测试与调试：四层测试、调试场景，后面每课都靠它验 |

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

## 本分支：第 16 课 库 API

| | |
|---|---|
| 上一课 | `course/15-retry` |
| 下一课 | 第 17 课 测试与调试（写作中） |
| 本课的提交 | `git log --reverse --oneline course/15-retry..course/16-library-api` |

到上一课为止，想用 kcodex 的引擎得自己拼：模型客户端、工具注册表、引擎配置、会话配置，五个包，十几个字段，还得知道哪个开关该开。这一课加一个门面包 `kcodex`，别的 Go 程序只 import 它一个，就能开会话、跑一轮、看事件。

- 一个 import：`kcodex.New(Config)` 得到 `Agent`，`Agent.Start` 开 `Session`，`Session.Run` 跑一轮。要用的类型用别名从下面的包转出来（`kcodex.Event` 就是 `engine.Event`），函数包一层（Go 不能给函数起别名）。下面的包照样能 import，前面的课和 kcodex 自己的调试命令都用它们。
- 零值两种意思：门面的零值是 Codex 的默认（边收边跑、最多重试 5 次连不上一直等、即时打断）；下面的包零值还是前几课的做法，它们的测试一行不改。想关重试给负数。
- 库不读环境变量、不印、不退出：钥匙从 `Config.APIKey` 给，事件交给回调，错误返回。`.golangci.yml` 加了 forbidigo，`cmd/`、`examples/` 和测试以外不许用 `fmt.Print*`、`os.Getenv`、`os.Exit` 这些。
- `Run` 读完这一轮的事件才返回，结果是最后一句回答和发了几个请求；ctx 结束就提交中断，等这一轮停下再返回 `ErrInterrupted`。一个会话同时只有一个读者，第二个 `Run` 排队。`Steer` 往正在跑的这一轮插话。
- 一个 `Agent` 开多个会话：模型连接和工具共用，历史、队列、轮次 id 各是各的。共用的工具可能被两个会话同时调用，有状态的工具自己加锁。`Config.MaxTurns` 限制同时跑几轮，超了的等，等的时候能中断。
- exec 改用门面，旧测试一行不改照样过。`examples/embed` 是一个只用门面的程序，`kcodex` 包里的测试查它不 import 别的包。

真模型跑一遍嵌入程序（三个会话同时问三个问题，同时最多跑两轮，模型用程序自己的 note 工具记笔记）：

```bash
export OPENAI_API_KEY=你的钥匙
go run ./examples/embed
go run ./examples/embed -max 1
```

不联网、不要钥匙：`go test ./kcodex -v` 查门面的默认值、`Run` 的三种结局、排队、插话、同时跑几轮、共用工具；`go test ./examples/embed -v` 用假模型跑嵌入程序。

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
