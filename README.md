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
| 06 | 写作中 | 最小 agent loop：请求 → 执行工具 → 回填 → 再请求，什么时候结束 |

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

## 本分支：第 5 课 流式回信

| | |
|---|---|
| 上一课 | `course/04-model-interface` |
| 下一课 | 第 6 课 最小 agent loop（写作中） |
| 本课的提交 | `git log --reverse --oneline course/04-model-interface..course/05-streaming` |

这一课让回信边到边交：请求带上 `stream: true`，服务器把回信写成一串 server-sent events（SSE），kcodex 读到一个事件就交给引擎一个。

- `codexapi.SSEReader`：一行行读 SSE，空行收尾一个事件，冒号开头的注释跳过，最后半个事件丢掉。一行不设长度上限，`response.completed` 一行就是整封回信。
- `codexapi.Event` 多了三种：`OutputItemAdded`（条目开始，还不完整）、`OutputTextDelta` 和 `FunctionCallArgumentsDelta`（文字和参数的下一段，只拿来显示）。进历史的仍然只有 `OutputItemDone`。`Completed` 多带一个 `EndTurn`。
- `codexapi.Client.Stream`：只有 `response.completed` 算一封回信，见了就停，不等连接关。流断了、两个事件之间等太久（默认 300 秒，同 Codex）、`response.failed`、`response.incomplete`、`error` 事件，都是错误：这时 HTTP 早就 200 了，错只能从流里认（`*codexapi.StreamError`、`codexapi.ErrIdleTimeout`）。
- `model.Streaming`：读流式回信的真模型，和整封回信的 `model.Responses` 并排。引擎只改了 `connect` 一行，上一课的测试一行没改。

看事件一个个到，文字一段段印出来；`-raw` 把原样的流存下来：

```bash
export OPENAI_API_KEY=你的钥匙
go run ./cmd/kcodex debug events -raw reply.sse "项目里有 go.mod、Makefile 和 .github/workflows/ci.yml。如果我把 go.mod 里的 Go 版本降到 1.21，CI 会不会出问题？"
```

不联网、不要钥匙：`go test ./cmd/kcodex -run TestDebugCallStreamScenarios -v` 用本地服务器演七种流：整条流、发完 completed 不关连接、断流、卡住、failed、error 事件、incomplete。`go test ./model -run TestRecordedStream -v` 拿录下来的一封真回信检查读法。

偶尔拿真接口对一对（发 5 个请求，要钥匙）：

```bash
make live
```

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
