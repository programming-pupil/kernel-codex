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
| 04 | 写作中 | 模型接口与假模型：不联网、不花钱怎么测 agent |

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

## 本分支：第 3 课 对话条目

| | |
|---|---|
| 上一课 | `course/02-function-calling` |
| 下一课 | `course/04-model-interface`（写作中） |
| 本课的提交 | `git log --reverse --oneline course/02-function-calling..course/03-conversation-items` |

这一课让 kcodex 能多聊几轮：

- `history.History`：整段对话。`Record` 只往后加，`ForPrompt` 把全部条目交给下一个请求（给的是副本）。没有改条目、删条目的方法：改了前面的条目，缓存就用不上了，GPT-6.2 起后面的推理也会被服务器丢掉。
- 条目原样带回：消息的 `phase`，`output_text` 的 `annotations` 和 `logprobs`（空数组也留着）。
- `Item.IsFinalAnswer` 按 `phase` 认答案：`commentary` 是调工具前的说明，`final_answer` 才是答案；没有 `phase` 的老模型，有文字就算答案。
- 请求的 `reasoning.context`（`current_turn` 只用本轮的推理，`all_turns` 连前几轮的也用）；回信的 `reasoning`（模型实际用的是哪种）和 `input_transformations`（服务器丢了哪些条目、为什么）。

`kcodex debug chat` 一个参数一轮。每个请求列出全部条目，`+` 标的是服务器没见过的新条目：

```bash
export OPENAI_API_KEY=你的钥匙
go run ./cmd/kcodex debug chat "项目里有 go.mod、Makefile 和 .github/workflows/ci.yml。如果我把 go.mod 里的 Go 版本降到 1.21，CI 会不会出问题？" "那只降到 1.24 呢？"
go run ./cmd/kcodex debug chat -c current_turn "…" "…"   # 只用本轮的推理
```

故意改历史看看会怎样：对话跑完后，拿最后一个请求改一处再发一次，比输入 token、缓存和服务器丢掉的条目。

```bash
go run ./cmd/kcodex debug chat -x again,current-turn,edit-output,swap-phase "…" "…"
go run ./cmd/kcodex debug chat -x drop-phase,qa-only,no-history "…" "…"
```

一次对话加几个实验就是十来个请求，免费额度每分钟的请求数不多，分开跑更稳。

不联网也能学：`go test ./cmd/kcodex -run TestDebugChat -v` 用录下来的两轮真回信跑通整段对话。测试里的假服务器照真接口的规矩配对调用和结果，`current_turn` 时丢掉上一轮的推理。

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
