# Handoff & Open Items

本文档记录截至当前版本尚未实现、或已讨论但待后续确认/落地的事项（工程规范已直接固化至 `AGENTS.md`）。

## 1. `am gallery` 待补充项

- **默认排除文件列表**：`internal/gallery/gallery.go` 中的 `defaultExcludeFiles` 目前为空映射，后续需根据实际使用情况补充默认跳过的文件名列表。

## 2. `am shelf`（`am sh`）待确认与扩展项

- **`_meta.json` 扩展字段**：`internal/shelf/pack.go` 中的 `SiteMeta` 目前写入 9 个字段（`name`、`type`、`title`、`summary`、`entry_html`、`repo_rel_path`、`source_rel_path`、`source_hash`、`updated_at`）。后续可按需确认是否补充 `files`（zip 内文件清单）、`size_bytes`、`tags` 等字段。
- **架上总览索引文件**：目前未在 `~/OneDrive/shelf/` 根目录自动生成汇总 `README.md` / `index.md`，后续如有跨设备纯文本浏览需求可再补充。

## 3. 架构演进注意事项

- **`rel_path` 索引联动**：`am move` 目前已联动 `settings.json`、`gallery.json`、`shelf.json`、`move_history.json` 及 `am git restore`；`archive`（`.archive.json`）与 `session`（外部 Agent 只读转录）保持只读不改写。未来如新增按 `rel_path` 索引的本地状态文件，需同步接入 `am move`。
