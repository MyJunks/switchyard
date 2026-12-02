# wiki skills stash

WikiPedik skills for source ingestion, inbox review, synthesis, lint and status.
Worker skills such as `wiki-context-pack` and `lesson-append` live in `skills/`.

The Linux release packer takes its skill payload via `--skills`. See the
[server release guide](../../services/hq-server/README.md).

## Source attributions

- [Ar9av/obsidian-wiki](https://github.com/Ar9av/obsidian-wiki) — wiki-context-pack, history-ingest pair, wiki-synthesize, wiki-status, wiki-stage-commit (inspiration for inbox-drain)
- [kfchou/wiki-skills](https://github.com/kfchou/wiki-skills) — wiki-ingest, wiki-lint
- [AgriciDaniel/claude-obsidian](https://github.com/AgriciDaniel/claude-obsidian) — autoresearch, hot.md pattern, AGENTS.md bootstrap text
- [Karpathy gist](https://gist.github.com/karpathy/442a6bf555914893e9891c11519de94f) — the original LLM Wiki pattern spec

License: each fetched SKILL.md retains the original repo's license. Check each
repo's LICENSE file before redistribution.
