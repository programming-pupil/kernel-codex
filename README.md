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
| 16 | 写作中 | 库 API：别人怎么把引擎嵌进自己的程序 |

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

## 本分支：第 15 课 错误分类与重试

| | |
|---|---|
| 上一课 | `course/14-instant-interrupt` |
| 下一课 | 第 16 课 库 API（写作中） |
| 本课的提交 | `git log --reverse --oneline course/14-instant-interrupt..course/15-retry` |

到上一课为止，请求一出错，这一轮就结束：连接断一下、服务器 500 一次，用户都得再问一遍。这一课让出了错的请求自己再发：先分清该不该再发，再定等多久，再发的请求从历史重新拼。

- 错分三类（`model.Classify`）：再发也没用的不再发（4xx、额度用完、上下文超长、`response.incomplete`、用户停的）；可能好的等一会儿再发（断流、流卡住、5xx、连接中途断、没见过的错）；连都没连上的等网络。限流和过载要服务器说了等多久才再发，没说就不发。
- 等多久：服务器说的优先（`Retry-After` 头、流里错误带的 headers、限流原话里的 try again in），从收到那一刻算；没说就退避，0.2 秒起翻倍，上下浮动一成；连不上 5 秒起翻倍、1 分钟封顶，不算次数。
- 等的时候也听：用户停了马上结束；开着即时打断时用户插话，就不等了，带上它马上发，这个请求的次数从 0 算。
- 再发的请求不原样重发，回到循环开头从历史重新拼：边收边跑时断流前跑过的工具和结果都带上，不会再跑一遍。
- 配置 `engine.Config.Retry`，零值不重试，引擎和会话的旧测试一行不改。exec 默认重试（最多 5 次，连不上一直等），所以 exec 的「stream cut short」场景改了：断流后再发一次，拿到回答。
- 和 Codex 一样分类、一样退避；Codex 还有一层 HTTP 重试，kcodex 只做了这一层。

在 HTTP 那层造故障，看真模型上的重试（`-fault` 一个请求一个，`eof`、`500`、`offline` 在本机造，不发到服务器；`cut`、`stall` 截住真回信）：

```bash
export OPENAI_API_KEY=你的钥匙
go build -o bin/kcodex ./cmd/kcodex
./bin/kcodex debug retry -fault eof,500,offline "用一句话说说 goroutine 是什么。"
./bin/kcodex debug retry -fault cut:call "go.mod 里写的 Go 版本是多少？先看文件，一句话回答。"
./bin/kcodex debug retry -fault 429:30s -after 2s "用一句话说说 goroutine 是什么。" "再用一句话说说 channel。"
```

不联网、不要钥匙：`go test ./model -run Classify -v` 查分类；`go test ./engine -run 'Retry|Backoff' -v` 查等多久、等的时候听什么、重发的请求带什么；`go test ./cmd/kcodex -run 'DebugRetry|ExecRetry' -v` 用本机的假服务器跑各种故障。

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
