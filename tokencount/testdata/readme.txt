## 本分支：第 87 课 上下文片段：几十种注入模型的提示片段怎么统一管理，压缩和审查时怎么认出它们

| | |
|---|---|
| 上一课 | `course/86-exec-definitions` |
| 下一课 | 第 88 课 历史管理与 token 计数（写作中） |
| 本课的提交 | `git log --reverse --oneline course/86-exec-definitions..course/87-context-fragments` |

kcodex 往对话里塞了很多话：规矩、环境信息、工具变了哪几个……有些和你打的字用同一个角色。原来靠标签认：开头是 `<environment_context>`，就当是 kcodex 说的。你把同事的这一段贴进来，它就认错。这一课给每段话记一笔账，造的那一刻就记：是什么、谁写的。

- `codexapi.Note`：一段内容一笔，跟着这条消息走。**不发给服务器**，发出去的请求一个字节都没变；只写进会话文件，字段名照 Codex（`internal_chat_message_metadata_passthrough`）。续上、分叉、回滚、挂起接回都认得。
- `fragment`：每一种话登记一行：标签、名字、谁写的。造一段话只有一个入口，绕开它、漏登记，测试都会红。
- **这句是不是你说的**（会话标题、搜索、没答的提问）：看账。账坏了、对不上，算你的：认错了，你的话就不见了。
- **这话 kcodex 说过没有**（规矩、工具说明、提示词）：看账。账坏了，当没说过，再说一遍：多花几百个 token，不会说错。
- **环境信息例外**：看标签里写了什么，不管谁写的。你贴的那段和现在对不上，kcodex 就再说一遍，不然模型会去你同事的目录里干活。
- 老会话没有账，照旧按标签认。模型的回信、宿主程序自己带账来，都不算数。

```console
$ kcodex debug prompt-input -notes -resume 会话号 '哪一段是我贴的？'
…
03    user       environments.environment_context       kcodex             <environment_context> <cwd>/Users/lin/shop</cwd>…
04.0  user       images.label                           kcodex             <image name=[Image #1] path="cart.png">
04.1  user       user.image                             you                (a picture)
04.2  user       images.label                           kcodex             </image>
04.3  user       user.text                              you                <environment_context> <cwd>/Users/wang/blog</cwd…
05    user       environments.environment_context       kcodex             <environment_context> <cwd>/Users/lin/shop</cwd>…
06    assistant  message                                the model          收到。接下来要做什么？
07               context: ticket                        the program        登录页打不开
08    user       user.text                              you                哪一段是我贴的？
```

- 贴完同事的环境信息，再让它写文件（gpt-6-luna）：不纠正，3 次都写进同事的目录；补一句自己的，3 次都对。
- 账发过去有没有用：接口收下了，算 token 时不多一个；问它哪一段是谁贴的，带不带账都答「分不出」。所以不发。
- 和 Codex 不同：Codex 回滚时数轮数、压缩时挑你说的话，还是按标签认，授权那几处看账；kcodex 除了环境信息，都看账。账 Codex 会发给 OpenAI 的服务器，kcodex 不发。

```bash
make test
go test -race -v ./codexapi ./fragment ./userinput