# Design

設計依據：`docs/dev/chat-bi-design.md`（完整設計文檔）。本文件只記錄「怎麼做」與「為什麼這樣做」；需求以 `specs/` 為準。

## Context

WeKnora 的既有形狀（皆已於程式碼中確認）：

- **工具註冊是硬編碼 switch**：`internal/application/service/agent_service.go:1367` 的 `registerTools` 以 `allowedTools` 決定註冊什麼，最後是一個 `switch`（`agent_service.go:1634` 起）。可勾選工具清單在 `internal/agent/tools/definitions.go:121` 的 `AvailableToolDefinitions()`；由其他開關決定、不由允許清單決定的工具列在 `definitions.go:187` 的 `SwitchManagedTools()`（`web_search`、`search_memory`、`shell_exec` 等先例）。`internal/agent/tools/allowed.go:50` 會把 `SwitchManagedTools()` 內的工具從儲存的允許清單中丟棄，所以它們在代理編輯器裡不是勾選框。
- **既有 SQL 安全機制**：`internal/utils/inject.go:700` 的 `ValidateSQL(sql, opts...)` 以 `pg_query_go` 為基礎，選項包含 `WithSelectOnly`、`WithSingleStatement`、`WithNoSubqueries`、`WithNoCTEs`、`WithNoSystemColumns`、`WithNoDangerousFunctions`、`WithAllowedTables`、`WithAllowedFunctions`、`WithInputValidation`、`WithDefaultSafeFunctions`、`WithNoSchemaAccess`、`WithTenantIsolation`、`WithSecurityDefaults`。三個**不可用選項關掉**的限制：CTE 無條件被拒、複合查詢（UNION）無條件被拒、`WithAllowedTables` 開啟時任何非 `public` 的 schema 限定表名被拒。
- **既有 SQL 工具**：`internal/agent/tools/database_query.go`、`data_analysis.go` 只開放 WeKnora 自己的 metadata 表（`knowledge_bases` / `knowledges` / `chunks`），唯讀，無法承載「查使用者自己的業務庫」。
- **既有檢索與模型層**：`internal/application/service/knowledgebase_search_fusion.go:171` 的 `fuseWithRRF` 為 package-private；`internal/application/repository/retriever/postgres/hnsw_index.go` 的 HNSW 索引管理寫死了 `embeddings` 表名、`embeddings_embedding_idx_%d` 索引名與 advisory lock key；`internal/models/chat` 的 `Chat` 介面、`internal/models/embedding` 的 `Embedder` 介面可直接重用。
- **既有加密**：`internal/utils/crypto.go` 的 `EncryptAESGCM(plaintext string, key []byte) (string, error)` 與 `DecryptStoredSecret(encrypted string)`；金鑰取自 `SYSTEM_AES_KEY`（`GetAESKey()` 要求長度 32，否則回傳 nil，此時 `EncryptAESGCM` 會原樣返回明文）。
- **既有路由與權限**：`internal/router/router.go:236` 建立 `/api/v1` 群組；`internal/router/rbac.go` 提供角色守衛（`Viewer` / `Contributor` / `Admin` / `SystemAdmin`）與 API Key 宣告機制（`apiKeyGroup`，`rbac.go:359`；`assertAPIKeyPoliciesMatchRoutes`，`rbac.go:411`——宣告了不存在的 route 會在啟動時 panic）。
- **既有模型輸出**：`internal/modelcontext/model_output.go:22` 的 `ModelOutput` 依 `Data["display_type"]` 分派；`internal/modelcontext/tool_policy.go` 的 `toolHandlePolicies` 決定哪些工具的輸出需要編碼給模型看。
- **既有前端**：`frontend/src/views/chat/components/ToolResultRenderer.vue` 以 `displayType` 分派元件，模板鏈最後有 `fallback-output` 分支（已確認），未知型別會退回原始輸出文字。`frontend/package.json` 目前**沒有任何圖表庫**。
- **既有遷移**：`migrations/versioned/`（最新 `000137`）、`migrations/sqlite/`、`migrations/paradedb/`、`migrations/mysql/` 四套，`internal/database/migration.go` 用 `migrate.New`（預設版本表 `schema_migrations`）。
- **相依套件**：`github.com/pganalyze/pg_query_go/v6 v6.2.2`、`github.com/jackc/pgx/v5 v5.9.2` 已是直接相依。

硬性約束（見設計文檔 §0.1）：純 Go 實作，不新增 Python 微服務；`pg_query_go` 需要 cgo，故 BI 模組不得進入以 `CGO_ENABLED=0` 交叉編譯的子套件。

## Goals / Non-Goals

**Goals:**

- 語意元素（指標/維度）是 LLM 與物理層之間唯一的橋樑；LLM **永遠不產生** `FROM`、`JOIN`、聚合函數。
- 物理 SQL 必須是「解析 → 結構化計畫 → 依語義層重新渲染」的產物，不做 AST 就地改寫，不會出現半改壞的 SQL。
- 語義層與上游 **零耦合**：獨立遷移序列、獨立索引管理、獨立 RRF 實作，盡量不動共用檔案。
- 每一處對共用檔案的改動都帶標記，且有契約測試把「上游改壞了」變成建置失敗。
- 信心不足時**澄清**，不猜測、不刪條件、不產生沒有資料列的數字。

**Non-Goals:**

- 自由形式的 SQL 問答、任意 JOIN、跨租戶共用語意模型。
- 同比/環比、按聚合分開的 `FILTER (WHERE …)`、指標口徑不一致時的多口徑輸出。
- 在 `internal/utils`、`internal/application/repository/retriever/postgres` 等共用模組中加入 BI 專用分支。
- 語義層管理頁（本期入口只有 REST）。

## Decisions

### D1. 以受限中介表示（S2SQL-Lite）取代自由 SQL

語言模型只輸出 `SELECT <欄位> [WHERE] [GROUP BY] [HAVING] [ORDER BY] [LIMIT]`，欄位只能是候選集合的 `biz_name`，無 `FROM`、無 `JOIN`、無子查詢、無 `WITH`、無聚合、無算術；相對時間只能用封閉的 `@token`（如 `@last_month`）。

**替代方案與取捨：** (a) 直接讓 LLM 產物理 SQL——省掉中間層，但幻覺直接落到資料庫，且無法攔截「聚合口徑錯」這類錯誤；(b) SuperSonic 式 S2SQL（把欄位換成語意元素名的普通 SQL，無自有文法）——解析器要接受幾乎整個 SQL 文法，難以在解析層拒絕 `FROM`/`JOIN`。選 (c) 受限文法代價是 LLM 生成失敗率較高（失敗即澄清），換取「要嘛完全合法、要嘛直接失敗」。

### D2. 解析 → 計畫 → 重新渲染，不做 AST 就地改寫

chatbi 自行呼叫 `pg_query_go` 解析 S2SQL-Lite，走訪 AST 得到 `SemanticPlan`（`selectItems` / `whereConditions` / `groupBy` / `having` / `orderBy` / `limit`），未知節點一律判文法失敗；之後由自寫的受限 renderer 依計畫與語義層產生物理 SQL。

**替代方案：** (a) 在 AST 上做字串替換與刪除（SuperSonic 的 `SchemaCorrector` 做法）——複雜度高，且容易留下半改壞的 SQL；(b) 引入 Calcite/JSqlParser 等價物——增加 JVM 或第二套 AST 引擎，與「純 Go」前提衝突。選 (c) 解析成計畫再重新渲染，因為 renderer 只認得計畫，LLM 原文永遠不會直接變成物理 SQL。

### D3. 中介表示與物理 SQL 走兩道不同的門

S2SQL-Lite **不**送進 `ValidateSQL`：它要求至少一張表（`no valid table found in query`），且該開關無法定關閉，會把所有合法 S2SQL 判為無效；而它**不**拒絕 JOIN，所以文法門必須由 chatbi 自己把關。物理 SQL **才**送進 `ValidateSQL`，作為對共用安全機制的可執行契約。

**替代方案：** 為 `ValidateSQL` 增加「允許無表」選項——動到所有知識庫查詢都依賴的共用程式，違反 §6.7 的升級安全原則。

### D4. 物理 SQL 用未限定表名 + 連線層 `search_path`

`ValidateSQL` 在 `WithAllowedTables` 開啟時會拒絕任何非 `public` 的 schema 限定表名（該判斷不受 `WithNoSchemaAccess` 控制）。因此物理 SQL 一律寫未限定表名，由連線層 `SET search_path TO quote_ident(<dataset.schema_name>)` 決定實際 schema，且該 schema 必須落在數據源的 `allowed_schemas` 內；每次查詢只設一個 schema。

**替代方案：** 修改 `inject.go` 的 `RangeVar` 分支——影響所有 KB 查詢，風險最高的一類改動。

### D5. 指標口徑只在語義層，且「不一致就澄清」

`bi_metric.agg` 是一等欄位（不是執行期反查模型）；`MEASURE` 渲染為 `agg(expr)`；`METRIC` 展開子指標後外層不再套聚合。展開後逐一比對本次用到的每個 `MEASURE` 的 `filter_sql`：全部相同（都視為空也算相同）才以單一條件 `AND` 進外層 `WHERE`；有任何一條不同（含一條有、一條空）即整句澄清。

**替代方案：** 依聚合分組輸出 `FILTER (WHERE …)`——語法正確但本期沒有驗證基礎，且若口徑寫錯會把一條口徑套到另一條指標上（數字靜默錯誤），比拒絕更危險。

### D6. 相對時間用封閉 token，換算在資料庫端

renderer 持有一張 token → 區間對照表（`@today`、`@yesterday`、`@last_7_days`、`@last_30_days`、`@last_week`、`@last_month`、`@last_quarter`、`@last_year`、`@ytd`、`@mtd`），一律以 `current_date` / `date_trunc` 換算，不用應用程式時鐘，也不用 `now() - INTERVAL`。

**替代方案：** 讓 LLM 自己換算成絕對日期——它算錯時會產生「看起來合理但錯誤的數字」，正是要消滅的幻覺類型。使用者明確給出的絕對日期則視為使用者給的事實，直接使用。

### D7. 平台級工具註冊，把共用檔案編輯面壓到最小

`bi_query` 不進 `AvailableToolDefinitions`、不進 `DefaultAllowedTools`，改由 `registerTools` 條件式注入；同時列入 `SwitchManagedTools()`，讓代理編輯器把它當成「由開關決定」的工具而非勾選框。註冊條件：`CHATBI_ENABLED` 為真 **且** 該租戶至少有一個 `status='active'` 的 `bi_dataset`。

**替代方案：** 走可勾選工具路線需要編輯 9 個共用檔案（能力表、前端勾選框、允許清單校驗等），且與「問數是平台能力」的心智模型不符。

### D8. 語義層遷移完全獨立於上游的版本序號

BI 的遷移檔放在 `migrations/bi/`，使用獨立的 `bi_schema_migrations` 版本表；runner 以 `postgres.WithInstance(sqlDB, &postgres.Config{MigrationsTable: "bi_schema_migrations"})` + `migrate.NewWithDatabaseInstance("file://migrations/bi", "postgres", driver)` 執行（實作時需先驗證該 API）。

**替代方案：** 把 BI 的表併進 `migrations/versioned/`——一旦上游新增同編號的遷移，golang-migrate 會拒絕載入整個目錄，**整個 WeKnora 無法部署**。這是本設計中唯一的致命風險，等級遠高於編譯期破壞。

### D9. 自帶檢索寫法，不擴張共用模組

chatbi 內自帶約 30 行的 RRF 融合與約 40 行的 HNSW 索引管理，沿用既有的寫法與參數慣例（`content ||| ?` 的 BM25 運算子、`dimension = $N` 過濾、`pgvector.NewHalfVector`、`types.RetrievalConfig` 的權重）。`bi_element_embedding` 做成獨立表，不混入 `embeddings`。

**替代方案：** 把 `embeddings` 表擴成兩種用途，或改共用 `ensureHNSWIndex`——前者破壞既有 BM25 索引綁定，後者把表名與 lock key 寫死且影響所有 KB 的索引管理。

### D10. 混合召回 + 單一置信門檻 + 澄清

詞典精確命中（正規化後全等）、向量檢索、BM25 關鍵詞檢索三路並行 → 加權 RRF 融合並正規化（權重沿用 `types.RetrievalConfig`）→ 詞典命中不看門檻；否則 top-1 分數 < 0.35 即澄清。

**替代方案：** SuperSonic 的四段式降級（STRICT/MODERATE/LOOSE/ALL）與多解析器並軌——行為難以預測、除錯成本高、成本翻倍。

### D11. 只實作 PostgreSQL 方言，其餘明確報錯

`Dialect` 介面先給 `PostgresDialect`；`mysql` / `clickhouse` 在建構階段回傳 `dialect "mysql" is not implemented in MVP`，不做半吊子降級。

### D12. Lite（SQLite）環境下 BI 優雅停用

啟動時偵測資料庫驅動與語義層資料表是否存在：PostgreSQL → 先跑 BI 遷移再啟用；SQLite → 不註冊問數工具、管理端點回 501，其餘功能完全正常。**不得**因 BI 缺表而讓整個 app 拒絕啟動——WeKnora 有受支援的 Lite 發行版，那會弄壞一個正在發行的發行版。

### D13. 連線字串用 key=value 形式，不用 URL

外部業務庫的連線字串用 `host=... port=... user=... password='...' dbname=...` 的形式，
密碼以單引號包住。

**替代方案：** URL 形式（`postgres://user:pass@host/db`）——密碼裡若帶 `@`、`#` 這類字元，
URL 會把它當成自己的分隔符，密碼被截斷、連到錯誤的主機。這不是理論風險：
WeKnora 自己的資料庫密碼就有 `!@#`，而它的連線字串是特別做 URL encode 的。
key=value 形式加上引號，密碼就原本模樣送出去。

### D14. 時間維度永遠在候選集合裡

召回候選集合除了詞典命中的元素，一定再加上語意模型的時間維度（分區時間欄位對應的維度）。

**理由：** 沒有時間條件時，語意模型會注入預設時間區間；渲染時要用的正是那個時間維度。
若它不在候選集合裡，注入的區間就沒有對應的欄位可渲染，查詢會在渲染階段失敗——而失敗的
理由（時間維度不在候選集合內）對使用者完全沒有解釋力。把時間維度放進候選集合，
提示詞裡也會列出它，模型要表達「上個月」時才有欄位可用。

### D15. 前端以圖表庫 + 既有分派機制呈現，失敗退回純文字

新增 `BiQueryResult.vue`（上半部圖表、下半部表格、可展開 SQL/S2SQL/警告），在 `ToolResultRenderer.vue` 加 `displayType === 'bi_query'` 分支。圖表庫選 `echarts`（前端目前無任何圖表庫）。因為 `ToolResultRenderer.vue` 模板鏈最後有 `fallback-output`，即使我們的分支在升級後失效，結果仍以純文字呈現——因此前端接觸點全部列為可降級項。

### D16. 圖表由前端畫，服務端只送「形狀」

服務端只送圖表的形狀：類型（折線／長條／數值卡／表格）、兩條軸的**欄位名**與顯示名。
畫圖本身由前端的 echarts 元件完成。

**為什麼不讓服務端畫：** 服務端畫圖要產出圖片（PNG/SVG），前端只能把它當附件顯示，
既不能響應式調整、不能互動、也不能用前端既有的主題與字體。形狀 + 資料列一起送，
前端就能畫出跟介面同一套樣式的圖。

**替代方案：** 服務端用 headless 瀏覽器或繪圖庫產出 PNG——多一個相依、一個渲染環境，
而且圖是死的。

### D17. 兩條軸依「欄位名」解析，不依「欄位位置」

圖表建議指名 x 與 y 的欄位名，前端據此在結果的欄位清單裡找出索引。

**為什麼不能用位置：** 查詢欄位的順序是語言模型決定的（`SELECT gmv, created_at` 與
`SELECT created_at, gmv` 語意相同）。實際回傳的結果就是
`columns: ["gmv", "created_at"]`、`rows: [[500, "2026-12-01…"]]`——
若前端假設第一欄是橫軸，畫出來的是「x 軸是數字、y 軸是 0」的垃圾圖。
這是實測中畫圖失敗的原因。

**替代方案：** 服務端保證欄位順序（例如維度永遠在前）——那是把呈現順序塞進查詢語意裡，
模型下次寫出別的順序就又壞了。

### D18. 軸的欄位找不到時退回表格

圖表建議指名的欄位不在結果欄位清單中時，前端只顯示資料表格。

**為什麼不畫空圖：** 一張坐標軸標籤錯置的圖比沒有圖更糟：它看起來像資料，
但數字是錯的。表格至少是真的。

## Risks / Trade-offs

- **`value_map` 需人工維護** → 有字典的維度遇到字典外的值會整句澄清；空字典則字面值原樣下推（不會把結果放大）。自動建議別名列為二期。
- **口徑不同的指標無法同問** → 本期以澄清取代靜默錯誤；使用者需要分兩次問或先統一口徑。按聚合的 `FILTER (WHERE …)` 為二期。
- **一次查詢只碰一個 dataset** → 跨主題問題需使用者先選定語意模型；跨模型 JOIN 為二期，且須用有向邊而非無權 BFS。
- **LLM 生成 S2SQL-Lite 的失敗率** → 失敗即澄清，不帶錯誤重試（重試為二期）；以嚴格文法換取可控的失敗型態。
- **`pg_query_go` 只解析 PostgreSQL** → 中介表示刻意不允許方言特有寫法，未來新增方言只需擴充渲染層。
- **換向量模型必須重建索引** → 索引列記錄 `embedding_model_id` 與 `dimension`，與租戶預設模型不符時拒絕檢索並要求重建；遷移檔不寫死維度。
- **`bi_datasource` 沒有「哪些 dataset 可用此 datasource」的綁定** → 租戶內任一 Admin 可把 dataset 指向任一 datasource。本期接受（同租戶 Admin 互信），寫入文件；不以 `credential_vault_items` 承載（該表 owner 是 user 而非 tenant，語意不同）。
- **上游若重構工具註冊機制** → 契約測試 #1 #2 會偵測；屆時應改用 adapter 層承接，而不是在共用檔案裡打補丁。
- **上游若改變 `ValidateSQL` 的行為** → 契約測試 #6（黃金物理 SQL 逐字比對）會在 CI 擋下。
- **前端圖表隨 BI 一起降級** → 退回純文字，仍可讀，只是沒有圖表。

## Migration Plan

1. **資料庫遷移（BI 自有目錄）**：`migrations/bi/000001_bi_semantic_layer.{up,down}.sql`（`bi_datasource` / `bi_dataset` / `bi_metric` / `bi_dimension` / `bi_relation`）、`migrations/bi/000002_bi_element_embedding.{up,down}.sql`（`bi_element_embedding` + `vector` / `pg_search` 擴充 + BM25 索引）。**不建** HNSW 索引——維度取決於租戶的向量模型，於 reindex 時以實際維度建立。
2. **啟動流程**：容器啟動時執行 BI 自己的 runner（`chatbi/migrate.go`）；偵測到 SQLite 或表不存在時，BI 以停用狀態啟動（工具不註冊、端點回 501），其餘功能不受影響。
3. **功能開關**：預設關閉。確認部署環境為 PostgreSQL 且擴充可用後，設定 `CHATBI_ENABLED=true` 才啟用問數能力。
4. **資料初始化**：由管理員透過 REST 建立數據源 → 語意模型 → 指標與維度 → 呼叫 `POST /api/v1/bi/datasets/:id/reindex` 建立向量與 BM25 索引。此步驟前問數能力不可用（沒有語意模型即不註冊工具）。
5. **回滾**：將 `CHATBI_ENABLED` 設為 false 即時停用；資料庫層以 `migrations/bi/*.down.sql` 回退（版本表 `bi_schema_migrations` 與上游 `schema_migrations` 分離，回退語義層不影響上游資料）。

## Open Questions

- 是否把語義層管理端點開放給 API Key（會牽涉 `apiKeyGroup` 與 `assertAPIKeyPoliciesMatchRoutes` 的宣告對應）——本期不開放。
- `bi_datasource` 的使用權限綁定（限制 datasource 只能被建立者或其授權 dataset 使用）留待二期，需要新的權限模型而非單純加欄位。
- 二期跨 dataset JOIN 的主表定義規則（指標所屬 dataset 為主表）與一對多放大指標的處理，需要基數資訊，屬二期設計。
- 問數工具在 IM 通道的中文顯示名（`internal/im/tool_display.go` 與 `internal/agent/act.go`）為可降級項，待介面文案統一時補上。
