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
| 03 | 写作中 | 对话条目：历史长什么样，才能原样发回给模型 |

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

## 本分支：第 2 课 函数调用

| | |
|---|---|
| 上一课 | `course/01-model-api` |
| 下一课 | `course/03-conversation-items`（写作中） |
| 本课的提交 | `git log --reverse --oneline course/01-model-api..course/02-function-calling` |

这一课让模型能请程序替它干活：

- `Tool`：请求里的 `tools`，一个函数的说明书（名字、用途、参数的 JSON Schema）。模型只看说明书，执行的是程序。
- 三种新条目：模型回的 `function_call`（要调哪个函数、参数、`call_id`），程序交回的 `function_call_output`（同一个 `call_id` 加结果），还有模型的 `reasoning`（加密的推理内容）。
- `Item.MarshalJSON` 按条目类型补上必填字段：推理条目的 `summary` 哪怕是空数组也得发，不然 400。

`kcodex debug call` 把一次函数调用走一遍，工具只有一个 `read_file`，只能读工作目录里的文件：

```bash
export OPENAI_API_KEY=你的钥匙
go run ./cmd/kcodex debug call "项目里有 go.mod、Makefile 和 .github/workflows/ci.yml。如果我把 go.mod 里的 Go 版本降到 1.21，CI 会不会出问题？"
```

请求 2 = 请求 1 的 input + 回信 1 的全部条目（按原顺序）+ 每个调用一条结果（同一个 `call_id`）。模型每次走法不一定一样：有时一次要齐文件，有时先看一个再要下一个；要一直转到模型不再调工具，是后面 agent loop 的事。

故意配错看看会怎样：

```bash
go run ./cmd/kcodex debug call -x drop-output "…"      # 少回一个结果：400
go run ./cmd/kcodex debug call -x orphan-output "…"    # 多一个对不上号的结果：400
go run ./cmd/kcodex debug call -x drop-reasoning "…"   # 不带推理再发一次，比 input tokens
```

不联网也能学：`go test ./cmd/kcodex -run TestDebugCall -v` 用录下来的真回信和一个按真接口规矩检查配对的假服务器跑通整条路。

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
