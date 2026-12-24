# 出处

这个文件夹里的 6 份 JSON 原样取自 OpenAI Codex 的 rust-v0.172.0：

<https://github.com/openai/codex/tree/rust-v0.172.0/codex-rs/tools/tests/fixtures/json_schema_policy>

| 文件 | Codex 里的路径 |
|---|---|
| `google_calendar.json` | `codex-rs/tools/tests/fixtures/json_schema_policy/google_calendar.json` |
| `google_drive.json` | `codex-rs/tools/tests/fixtures/json_schema_policy/google_drive.json` |
| `microsoft_outlook_email.json` | `codex-rs/tools/tests/fixtures/json_schema_policy/microsoft_outlook_email.json` |
| `notion.json` | `codex-rs/tools/tests/fixtures/json_schema_policy/notion.json` |
| `oversized_notion_create_page_input_schema.json` | `codex-rs/tools/tests/fixtures/json_schema_policy/oversized_notion_create_page_input_schema.json` |
| `slack.json` | `codex-rs/tools/tests/fixtures/json_schema_policy/slack.json` |

kernel-codex 没有改动这些文件的内容，只拿来做测试数据（`tools/jsonschema` 的测试照 Codex 的 `tools/tests/json_schema_policy_fixtures.rs` 查规整和压缩的结果）。

## 许可

OpenAI Codex 以 Apache License 2.0 发布，Copyright 2025 OpenAI：

- Codex 的许可证：<https://github.com/openai/codex/blob/rust-v0.172.0/LICENSE>
- Codex 的 NOTICE：<https://github.com/openai/codex/blob/rust-v0.172.0/NOTICE>
- Apache License 2.0 全文：<https://www.apache.org/licenses/LICENSE-2.0>

这 6 个文件按 Apache License 2.0 使用。kernel-codex 其余的代码不在这个许可之下，见仓库根目录的 README 和 NOTICE。
