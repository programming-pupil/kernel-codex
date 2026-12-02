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
| 18 | 写作中 | 分层配置与项目信任：用户级、项目级、命令行怎么合并，陌生项目的配置能不能信 |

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

## 本分支：第 17 课 测试与调试

| | |
|---|---|
| 上一课 | `course/16-library-api` |
| 下一课 | 第 18 课 分层配置与项目信任（写作中） |
| 本课的提交 | `git log --reverse --oneline course/16-library-api..course/17-testing` |

前面每课都有测试，但各写各的：假模型只在接口后面，HTTP 那层另起一个 `httptest`，门面默认的等待（断网等一分钟、重试 0.2 秒起翻倍）缩成一毫秒才测，模型收到的请求只查一两个字段。这一课把它们理成四层，按「什么是假的」分，再加几样后面每课都要用的帮手。旧的测试文件一个没改。

- 假服务器 `codexapi/apitest`：一个本机端口上的 Responses API，回放和 `modeltest` 同一份剧本。同一个测试在引擎层、整机层各跑一遍，事件和请求要一样；每个请求都查调用和结果配没配对；一封录下来的真回信也放得出来。
- 闸门 `modeltest.Gate`：`Reply.Hold(i, g)` 让回信停在第 i 个事件前，测试在那一刻中断、插话。两层通用。
- 假时钟：Go 1.25 的 `testing/synctest`。门面默认的等待原样跑，三分十五秒不花时间、而且精确；泡泡结束还有 goroutine 卡着就失败，顺带查 `Close` 有没有漏。只配引擎层：卡在网络上的 goroutine 不算卡住。
- 上下文快照：`modeltest.MatchSnapshot` 把模型收到的每个请求渲染成文字，存在 `testdata/snapshots/*.snap`，和下回比。后一个请求只显示新加的条目；调用 id 换成 `<CALL 1>`，加密推理换成 `<ENCRYPTED>`。改了是有意的，`make snapshots` 重写，评审看 `.snap` 的 diff。
- 整机测试台 `kcodex/kcodextest`：起门面的一个会话，假的放在哪层由测试挑；`WaitFor` 等这一轮的某个事件；测试失败时日志里自动带上时间线和请求快照。
- `make test` 加 `-shuffle=on`，`make flaky RUN=测试名` 连跑 50 遍，`make live` 多一个真回信回放对照。调试场景和每课怎么验写在 [docs/testing.md](docs/testing.md)。

```bash
make test
make flaky RUN=TestInterruptSnapshot
make snapshots
```

跑真模型对照（约 9 个请求）：

```bash
export OPENAI_API_KEY=你的钥匙
make live
```

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
