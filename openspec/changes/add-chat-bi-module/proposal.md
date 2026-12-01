# Proposal

## Why

WeKnora 目前只能回答「文件裡寫了什麼」：它把知識庫切片後做語意檢索，無法回答「上個月華北區各渠道的 GMV 是多少」這種需要對**業務資料庫**做聚合、並且牽涉口徑定義（哪些單算成交、GMV 怎麼算）的問題。

既有的 `database_query` 工具只對 WeKnora 自己的 metadata 表（`knowledge_bases` / `knowledges` / `chunks`）開放且唯讀，**無法承載「查詢使用者自己的業務庫」**；而若放開讓 LLM 自由生成 SQL，就會引進四類幻覺：表名不存在、欄位不存在、幻覺 JOIN、聚合口徑錯。後兩類最危險——數字算出來了，但算法是錯的，比答不出來更傷信任。

因此需要一個原生模組：以**語義元素（指標 / 維度）作為 LLM 與物理層之間的中介表示**，讓 LLM 只能輸出一套受限文法的 S2SQL-Lite，物理 SQL 由語義層重新渲染，聚合與口徑只有一個真相來源。

## What Changes

- **新增語義層資料模型**：`bi_datasource`（外部業務庫連線憑證）、`bi_dataset`（語義模型）、`bi_metric`（指標口徑）、`bi_dimension`（維度與值域映射）、`bi_relation`（MVP 建表不讀，二期 JOIN 用）、`bi_element_embedding`（語義元素檢索索引）。BI 擁有**獨立的遷移目錄與版本序號**，不進上游的 `migrations/versioned/`。
- **新增問數管線**（S1→S6）：詞典 + 向量 + BM25 混合召回（加權 RRF）→ LLM 產生 S2SQL-Lite → 六項規則校驗（C1~C6）→ 受限 renderer 展開指標與時間 token → 執行 → 規則式圖表推薦。
- **S2SQL-Lite 受限文法**：無 `FROM`、無 `JOIN`、無子查詢、無 `WITH`、無聚合函數；相對時間只能用 `@last_month` 這類 token，不能讓 LLM 自己換算日期。**欄位必須是候選集合內的 `biz_name`**，否則整句澄清（不刪條件、不硬猜）。
- **新增執行期安全邊界**：物理 SQL 重用 WeKnora 既有的 `utils.ValidateSQL`（唯讀 / 單語句 / 無子查詢 / 無 CTE / 表白名單 / 函式白名單），連線層再加上唯讀交易、`statement_timeout`、`search_path` 限定單一 schema、`row_limit`。
- **新增 `bi_query` Agent 工具**：平台級工具（不進 `AvailableToolDefinitions`），僅在 `CHATBI_ENABLED` 且該租戶有語義模型時才註冊；回傳結構化 payload（`s2sql` / `sql` / `columns` / `rows` / `chart` / `warnings`），前端以 `BiQueryResult.vue` 卡片呈現（圖表 + 表格）。
- **新增語義層管理 REST**：`/api/v1/bi/datasources|datasets|metrics|dimensions`，含連線測試與 `POST /datasets/:id/reindex`（重建向量與 BM25 索引）。
- **新增升級安全機制**：BI 整合契約測試（工具註冊、`display_type` 契約、S2SQL→物理 SQL 黃金比對、Guard 黃金比對、遷移獨立性）、`CHATBI_ENABLED` 旗標、Lite（SQLite）模式下 BI 優雅停用（路由回 501，不拖垮整個 app）。

### 非目標（MVP 明確不做）

儀表板 / 看板、排程報表、跨 dataset JOIN、同比環比、下鑽互動、Levenshtein 改欄位名、語義層管理頁、MySQL / ClickHouse 實際查詢（僅保留 `dialect` 欄位）、SQLite 支援。

## Capabilities

### New Capabilities

- `chat-bi/semantic-layer`: 語義層資料模型（數據源、語義模型、指標、維度、關係）與建模期校驗，以及元素索引的建立與重建。
- `chat-bi/query-pipeline`: 問數管線的六個階段——召回、S2SQL-Lite 生成、校驗、渲染、圖表推薦，以及「澄清而非猜測」的失敗語義。
- `chat-bi/execution-guard`: 物理 SQL 的執行期安全邊界（SQL 驗證、唯讀連線、行數上限、schema 限定）與方言邊界、Lite 模式的行為。
- `chat-bi/agent-tool`: `bi_query` 工具的契約、註冊條件、輸出 payload、模型可見性，以及前端結果卡片的呈現與降級。
- `chat-bi/upgrade-safety`: BI 與上游解耦的策略——遷移隔離、整合契約測試、功能旗標與優雅降級——確保上游更新不會靜默劣化問數能力。

### Modified Capabilities

無。本次變更只新增能力，不改動既有 `file-upload/upload-queue` 等能力的行為。

## Impact

- **新增套件**：`internal/application/service/chatbi/`（召回、prompt、解析、校驗、Plan、時間 token、渲染、方言、執行、圖表、建模期校驗、遷移 runner）、`internal/handler/bi/`、`internal/router/routes_bi.go`、`internal/agent/tools/bi_query.go`、`internal/chatbi/contract_test.go`。
- **新增資料庫物件**：`migrations/bi/000001_bi_semantic_layer.*`、`migrations/bi/000002_bi_element_embedding.*`，獨立的 `bi_schema_migrations` 版本表。
- **修改的共享檔案（6 個，升級風險集中在此）**：`internal/agent/tools/definitions.go`、`internal/application/service/agent_service.go`、`internal/router/router.go`、`internal/container/container.go`、`internal/modelcontext/tool_policy.go`、`internal/modelcontext/model_output.go`。每處加帶標記的錨點註解。
- **修改的前端檔案（皆可降級）**：`frontend/src/types/tool-results.ts`、`frontend/src/views/chat/components/ToolResultRenderer.vue`、`frontend/src/i18n/*`；新增 `tool-results/BiQueryResult.vue`。前端新增 `echarts` 依賴。
- **既有程式的重點（不修改但依賴）**：`internal/utils/inject.go` 的 `ValidateSQL` 與其選項集合、`internal/utils/crypto.go` 的 `EncryptAESGCM`、`internal/models/chat` 的 `Chat` 介面、`internal/models/embedding` 的 `Embedder` 介面、`internal/router/rbac.go` 的角色守衛與 API Key 宣告機制。
- **設計依據**：完整設計文檔見 `docs/dev/chat-bi-design.md`（本變更的實作排程與任務拆解另見 `tasks.md`）。
