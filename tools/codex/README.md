# Files from OpenAI Codex

The files here are copied from OpenAI Codex, tag `rust-v0.172.0`. Copyright 2025 OpenAI. Licensed under the [Apache License, Version 2.0](https://www.apache.org/licenses/LICENSE-2.0); see Codex's [LICENSE](https://github.com/openai/codex/blob/rust-v0.172.0/LICENSE) and [NOTICE](https://github.com/openai/codex/blob/rust-v0.172.0/NOTICE).

## apply_patch.lark

The grammar of the patches the model writes for `apply_patch`, unchanged:

https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/core/assets/tools/apply_patch.lark

`tools/apply_patch.go` embeds it and sends it with every request, as the `format` of the custom tool `apply_patch`.

## web_run_description.md

What the model is told of `web.run`, unchanged:

https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/ext/web-search/web_run_description.md

## web_run_schema.json

The arguments of `web.run`. Codex makes this schema out of its Rust types as it runs; a snapshot of its tests has the result:

https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/core/tests/suite/snapshots/all__suite__scenarios__web_search__literature_search_web_run_schema.snap

One change: `literature_search_query` is taken out, as Codex takes it out for a model that does not have it (`ext/web-search/src/schema.rs`).

`tools/web_run.go` embeds both and sends them with every request of a model that has `web.run`.
