# 测试与调试

kcodex 的测试分四层，按「什么是假的」分。越往下越真，也越慢、越贵。

| 层 | 假的是什么 | 用什么 | 抓得到 | 抓不到 |
|---|---|---|---|---|
| 单元 | 什么都不假 | 标准库 `testing` | 一个函数、一个类型：SSE 解析、配对检查、退避公式 | 拼在一起才有的毛病 |
| 引擎 | 模型，在接口后面 | `model/modeltest`、`kcodextest.Engine` | 引擎、会话、门面：调工具、配对、中断、插话、重试；能配假时钟 | HTTP、SSE、空闲钟 |
| 整机 | API，在本机端口上 | `codexapi/apitest`、`kcodextest.HTTP` | 从 HTTP 客户端到门面，`cmd/kcodex` 还起真的二进制 | 假的本身走样 |
| 真模型 | 什么都不假 | `make live`（`KCODEX_LIVE=1`） | 假的有没有走样：字段、400 的原话、SSE 的样子 | 模型每次走法不一样的地方 |

## 帮手

- `model/modeltest`：假模型。`New`、`NewFunc` 照剧本回信；`Answer`、`Calls`、`Items`、`Fail` 写剧本；`Reply.Hold` 和 `Gate` 让回信停在第几个事件前；`Snapshot`、`MatchSnapshot` 把模型收到的请求渲染成文字、和 `testdata/snapshots/*.snap` 比。
- `codexapi/apitest`：假的 Responses API。回放和 modeltest 同一份剧本，每个请求都查配对，`Prompts()` 和 modeltest 的一样用。
- `oss/osstest`：假的 Ollama、LM Studio 和 `lms`。本机模型那几步（在不在、什么版本、有哪些模型、拉模型的进度流）照 Ollama v0.40.18 的接口和原话回包，`PullScript` 写拉模型怎么回（被拒、出错的那一行、半路断开）；假 LM Studio 列模型、收载入请求；`LMS` 在临时目录写一个假的 `lms` 脚本。`/v1/responses` 交给 apitest；`Closed` 给一个没人听的地址。本机就算开着真的 Ollama、LM Studio，测试也不去连：`cmd/kcodex` 的测试用 `atLocal` 把内置 ollama、lmstudio 的地址换成假服务器的，演示时用 `go build -ldflags "-X main.ollamaBaseURL=…"`。
- `kcodex/kcodextest`：整机测试台。起门面的一个会话，假的放在哪层由测试挑；`Run`、`Start`、`Steer`、`WaitFor`、`Snapshot`；测试失败时日志里自动带上时间线和请求快照。
- `testing/synctest`（Go 1.25）：假时钟。泡泡里三分钟的等待不花时间、而且精确；泡泡结束时还有 goroutine 卡着，测试就失败，顺带查泄漏。只能配引擎层：卡在网络上的 goroutine 不算卡住，时钟不走。

## 每课怎么验

1. 新行为先在引擎层写场景测试。
2. 碰到 HTTP、SSE、超时的，用 `for _, l := range kcodextest.Layers` 两层都跑。
3. 改了模型看得到的东西（提示词、历史、工具），加快照或改快照，评审时看 `.snap` 的 diff。
4. 有等待、超时的，在 synctest 里测默认值，别只测缩成 1 毫秒的。
5. 有并发的，`make flaky RUN=测试名` 连跑 50 遍，再加 `RACE=` 跑一遍。
6. 埋一个 bug，看测试红不红：没见它红过的测试，不知道它管不管用。
7. 改了线上的格式，`make live` 对一遍真接口。

## 调试场景

| 现象 | 先做什么 |
|---|---|
| 测试红了 | 看失败日志：kcodextest 印出时间线和请求快照，快照测试只印改动的几行 |
| 测试挂住 | `go test -timeout 30s -run 测试名 ./包`：超时后 Go 印出每个 goroutine 的栈，找停在 `chan receive`、`select` 的那个；kcodextest 的 `Run`、`WaitFor` 自带 10 秒超时，先印时间线 |
| 偶尔红 | `make flaky RUN=测试名`（`-race -shuffle=on -count=50`），再 `make flaky RUN=测试名 RACE=` 不带竞态检测跑一遍：竞态检测改了 goroutine 的快慢，有的毛病带着它几乎不露面。常见原因：测试等错了东西（闸门只说回信写到哪了，要等这一轮的事件就用 `WaitFor`）；测试断言了代码没许诺的顺序（边收边跑时，工具做完和回信收完谁先谁后不一定）；或者真有竞态 |
| 单独过、一起红 | `-shuffle=on` 打乱顺序，失败时 Go 印出种子，`-shuffle=种子` 复现；多半是测试改了全局变量没改回来 |
| 假的和真的对不上 | `kcodex debug events -raw 文件 …` 录一封真回信，放进 testdata 回放；`make live` |
| 配置不对 | `kcodex debug config`（可以带 `-c`、`-p`）：项目根、信不信任、每一层，每个生效的值来自哪一层，没用上的项目层写着为什么；加 `-strict-config`，不认识的键报错，指到文件的行列；有管理员约束时，还列出每层约束、每条生效的约束来自哪层；`kcodex features list` 看功能开关开没开、是不是被约束钉死；`kcodex config set` 改了不生效，看它的警告：写进去了，但哪一层盖住了它 |
| 模型的窗口、截断、推理档位不对 | `kcodex debug models 模型名`（可以带 `-c`）：找到的是目录里哪一条、来自打包的目录还是 `model_catalog_json`、配置的覆盖键怎么改了它；印出兜底警告的，就是目录里没有这个模型 |
| 想单步看 | `dlv test ./包 -- -test.run 测试名`，断点打在 `modeltest.(*Gate).Pass`：停下时在读回信的 goroutine 上（`model.Feed`）；`goroutines -with userloc turn.go -t 8` 看这一轮的 goroutine 停在哪 |

## 环境变量

| 变量 | 作用 |
|---|---|
| `KCODEX_LIVE=1` | 跑真模型的测试（要 `OPENAI_API_KEY`），`KCODEX_LIVE_MODEL` 换模型 |
| `KCODEX_UPDATE_SNAPSHOTS=1` | 改写快照和 `config/config.schema.json`，不比对；`make snapshots` |
| `KCODEX_HOME` | kcodex 家目录，用户的 `config.toml` 在这里；`cmd/kcodex` 的测试把它指到 `testdata/kcodex-home` |
| `KCODEX_SANDBOX_NETWORK_DISABLED=1` | 在不许开端口的沙箱里跑：要本机端口的测试跳过 |
