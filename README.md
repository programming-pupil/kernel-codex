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
| 02 | 写作中 | 函数调用：调用和结果为什么必须成对，推理内容怎么带回 |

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

## 本分支：第 1 课 调用一次模型

| | |
|---|---|
| 上一课 | `course/00-intro` |
| 下一课 | `course/02-function-calling`（写作中） |
| 本课的提交 | `git log --reverse --oneline course/00-intro..course/01-model-api` |

这一课新增 `codexapi` 包，对应 Codex 的 codex-api：

- `ResponsesRequest`：请求体。`input` 是一串条目，每条标明是谁说的（developer、user）；`store` 永远写 false。
- `Response`：回信。`output` 也是一串条目（reasoning、message），`usage` 记着这次用了多少 token。
- `Client.Create`：一次 HTTP POST 到 `/responses`；不是 200 的回信变成 `*APIError`。

命令行加了两个调试命令：`kcodex debug responses` 调一次模型，`kcodex debug capture` 装成模型服务、看别人发来的请求。

跑起来（要一把 OpenAI 的 API key；用兼容 OpenAI 的服务就再设 `OPENAI_BASE_URL`，写到 `/v1` 为止）：

```bash
export OPENAI_API_KEY=你的钥匙
go run ./cmd/kcodex debug responses "Go 里怎么把字符串转成整数？"
```

它会打印发出去的请求体、收回来的整封回信，最后一行是答案和用量。不想联网也能学：`go test ./codexapi -run TestCreate -v` 用一个假服务器和录下来的真实回信跑通整条路。

想看 Codex 自己发了什么，用 `kcodex debug capture` 在本机装成模型服务，把 Codex 指过来（不联网、不要钥匙）：

```bash
go run ./cmd/kcodex debug capture        # 终端一：等着收请求
```

在终端二新建一个目录当 `CODEX_HOME`，里面放一个 `config.toml`：

```toml
model = "gpt-5.5"
model_provider = "capture"

[model_providers.capture]
name = "capture"
base_url = "http://127.0.0.1:18765/v1"
wire_api = "responses"
```

然后 `CODEX_HOME=那个目录 codex exec --skip-git-repo-check "你好"`，终端一会逐个字段列出 Codex 发来的请求。

## 环境

- Go 1.25 或更新版本。
- 可选：[golangci-lint](https://golangci-lint.run/) v2。装了的话，本地可以跑 `golangci-lint run ./...`。

## 声明

kcodex 是用于学习的独立重写，不是 OpenAI 的官方项目，和 OpenAI 也没有关联。它的设计参照 OpenAI Codex（Apache-2.0 许可），详见 [NOTICE](NOTICE)。

本仓库没有附开源许可证，保留所有权利。欢迎阅读，也欢迎 fork 来学习；如果要转载或使用代码，请先通过知识星球联系作者。
