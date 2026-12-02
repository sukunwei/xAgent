# Tasks

實作順序遵循資料流依賴：資料庫 → 語義層管理 → 召回 → 解析校驗 → 渲染執行 → 工具接入 → 前端 → 契約測試。每組自帶該組的測試與文件。

## 1. 資料庫遷移與基礎建設

- [x] 1.1 建立 `migrations/bi/000001_bi_semantic_layer.up.sql`（`bi_datasource` / `bi_dataset` / `bi_metric` / `bi_dimension` / `bi_relation` 與其索引）與對應的 `.down.sql` — 驗證：在本地 PostgreSQL 上套用後 `\d bi_metric` 顯示預期欄位與唯一索引，回滾後五張表皆不存在
- [x] 1.2 建立 `migrations/bi/000002_bi_element_embedding.up.sql`（`bi_element_embedding` 表、`vector` 與 `pg_search` 擴充、BM25 索引）與 `.down.sql`，且不建立任何維度寫死的向量索引 — 驗證：套用後查詢索引清單確認只有 BM25 索引、無 HNSW 索引
- [x] 1.3 實作 BI 自己的遷移 runner（`internal/application/service/chatbi/migrate.go`，使用 `bi_schema_migrations` 版本表） — 驗證：單元測試覆蓋「首次套用」「重複執行不重複套用」「回滾」三種情境
- [x] 1.4 實作 BI 模組的啟用偵測：偵測資料庫驅動與語義層表是否存在，PostgreSQL 正常啟用、SQLite 或缺表時以停用狀態啟動且不報錯 — 驗證：單元測試分別以 SQLite 驅動與缺表情境啟動，確認應用啟動成功且 BI 處於停用狀態
- [x] 1.5 實作語義層的資料存取層（repository + 型別 + `tenant_id` 一律帶入） — 驗證：單元測試確認跨租戶讀取同一筆記錄時查不到資料
- [x] 1.6 實作 `CHATBI_ENABLED` 旗標的讀取（於 chatbi 套件內直接讀環境變數，不動共用設定結構） — 驗證：單元測試確認旗標開關切換後 `Available` 回應正確

## 2. 語義層管理 API 與建模期校驗

- [x] 2.1 實作數據源 CRUD 與連線測試 handler（`internal/handler/bi/`），密碼以 `utils.EncryptAESGCM` 加密儲存，缺金鑰時回 400 — 驗證：單元測試確認建立後回應與資料庫皆無明文密碼、缺金鑰時回 400 且不寫入
- [x] 2.2 實作語意模型、指標、維度、關係的 CRUD handler，所有讀寫帶 `tenant_id` 條件 — 驗證：單元測試確認以其他租戶的識別碼請求時回應 404
- [x] 2.3 實作建模期校驗（`chatbi/validate.go`）：`MEASURE` / `METRIC` 表達式不得含聚合、引用指標須存在、口徑條件不得含子查詢/多語句/JOIN 且函式須在允許清單、指標引用圖不得成環 — 驗證：單元測試逐條覆蓋上述五種拒絕情境與一個合法案例
- [x] 2.4 實作 `POST /api/v1/bi/datasets/:id/reindex`：產生每個指標/維度的自然語言描述、呼叫租戶預設的 `Embedder` 取得向量、寫入 `bi_element_embedding`，並以實際維度建立 HNSW 索引 — 驗證：整合測試確認重建後描述與向量齊備、HNSW 索引的實際維度與向量維度一致
- [x] 2.5 註冊 BI 路由（`internal/router/routes_bi.go` 的 `RegisterBIRoutes` + `internal/router/router.go` 呼叫 + `internal/container/container.go` 的 `Provide`），語義層管理限 Admin、讀取限 Viewer、且不宣告 API Key policy — 驗證：路由測試確認各端點的守衛與「API Key 主體預設拒絕」行為
- [x] 2.6 撰寫語義層管理的 API 說明文件（`docs/dev/chatbi-api.md`），含端點、權限與請求範例 — 驗證：文件中的每個請求範例都能依文件描述成功呼叫（以測試或人工走查記錄）

## 3. 語義元素召回

- [x] 3.1 實作詞典精確命中（`biz_name` / `name` / `alias` 正規化後全等，正規化含空白、大小寫、全形半形） — 驗證：單元測試確認別名命中且不受分數門檻影響
- [x] 3.2 實作向量檢索（`bi_element_embedding` 的 halfvec cosine 查詢，沿用既有 `content` 與 `dimension` 過濾慣例） — 驗證：單元測試以 sqlmock 確認查詢帶有維度過濾且不混入其他租戶
- [x] 3.3 實作 BM25 關鍵詞檢索（`content ||| ?` + `chinese_lindera` 分詞） — 驗證：單元測試確認查詢運算子與參數形式與既有知識庫檢索一致
- [x] 3.4 實作 chatbi 自己的加權 RRF 融合與分數正規化（權重沿用 `types.RetrievalConfig`），並實作詞典命中優先與 0.35 置信門檻 — 驗證：單元測試確認融合排序正確、低於門檻時回傳需澄清
- [x] 3.5 實作「候選跨多個語意模型即澄清」的判定 — 驗證：單元測試確認跨 dataset 的同名元素不會被自動挑選

## 4. S2SQL-Lite 解析與校驗

- [x] 4.1 定義 `SemanticPlan` 結構（選取項目、條件、分組、具有、排序、筆數上限）與 S2SQL-Lite 文法門：以 `pg_query_go` 解析並走訪 AST，出現 `FROM`、`JOIN`、子查詢、`WITH`、視窗、`SELECT *`、函數呼叫、算術或未列出的運算子即判文法失敗 — 驗證：單元測試逐條覆蓋每一類被拒絕的寫法與一個合法案例
- [x] 4.2 實作欄位白名單校驗（C1）：名稱須在候選集合內，不符者以正規化後的別名精確比對取代，仍不符則整句澄清且不刪條件、不移除選取項 — 驗證：單元測試確認幻覺欄位被攔下且條件未被刪除
- [x] 4.3 實作值域校驗（C2）：值域非空時必須命中並改寫為物理值、值域為空時原樣下推、未命中則整句澄清、OR 任一分支失敗則整組失敗、時間的絕對日期與 `@token` 不走值域 — 驗證：單元測試覆蓋上述四種情境
- [x] 4.4 實作聚合禁止（C3）、分組完整性補齊（C4）與預設時間區間注入（C5，並在警告清單註明） — 驗證：單元測試確認聚合寫法被判失敗、維度被補入分組、無時間條件時注入預設區間且產生警告
- [x] 4.5 實作指標定義校驗（C6）與 `METRIC` 表達式的子指標抽取（以 `pg_query_go` 解析 `SELECT <expr>` 取欄位名） — 驗證：單元測試確認子指標清單正確、含聚合的定義被拒絕
- [x] 4.6 實作澄清結果的組裝：狀態標記、面向使用者的提問文字與可選項清單，且不含資料列 — 驗證：單元測試確認澄清結果的 payload 形狀與內容

## 5. 渲染、執行與安全邊界

- [x] 5.1 實作時間 token 對照表與換算（`@today` … `@mtd` 一律以 `current_date` / `date_trunc` 換算） — 驗證：單元測試逐一比對每個 token 產生的 SQL 片段與設計文檔 §3.0 的表格一致，且不出现 `now() - INTERVAL`
- [x] 5.2 實作受限 renderer：`MEASURE` 展開為 `agg(expr)`、`METRIC` 展開子指標且外層不套聚合、指標口徑逐字比對後一致才 `AND` 一次、不一致則澄清 — 驗證：單元測試覆蓋含口徑、含派生指標、口徑不一致三種情境的輸出 SQL
- [x] 5.3 實作 `Dialect` 介面與 `PostgresDialect`；未實作的方言在建構階段回傳明確的不支援錯誤 — 驗證：單元測試確認 `mysql` 回傳錯誤訊息且不產生 SQL
- [x] 5.4 實作執行期 Guard：把物理 SQL 送進 `utils.ValidateSQL`（唯讀/單語句/無子查詢/無 CTE/無系統欄位/無危險函式/表白名單/明確函式白名單/輸入長度），並補上缺省的筆數上限、超過上限則拒絕 — 驗證：單元測試確認含子查詢、含 CTE、使用白名單外函式、超過行數上限的 SQL 皆被拒
- [x] 5.5 實作資料庫連線層：以 `pgx/v5` 建立每數據源的連線池（上限 4、進程合計上限 20），設定唯讀交易、`statement_timeout` 與單一 `search_path`（schema 須在 `allowed_schemas` 內） — 驗證：單元測試確認逾時中止、連線數達上限時拒絕查詢、schema 不在白名單時拒絕
- [x] 5.6 實作查詢執行與結果組裝（欄位、資料列、耗時、警告） — 驗證：整合測試以本地 PostgreSQL 跑通一條含指標與維度的查詢並取得預期資料列
- [x] 5.7 實作圖表推薦規則（時間維在分組→折線、單一分類維→長條、單一指標無維度→數值卡、其餘→表格；時間只在條件中不算時間維） — 驗證：單元測試覆蓋四種推薦結果與「時間只在條件中」的情境

## 6. 服務 facade 與 Agent 工具接入

- [x] 6.1 實作 `ChatBIService` facade（召回 → 生成 → 校驗 → 渲染 → 執行 → 圖表的完整流程，工具與 REST 共用） — 驗證：整合測試以固定問題跑完整流程並取得預期的 `s2sql` 與物理 SQL
- [x] 6.2 實作 S2SQL-Lite 的 prompt 組裝（候選 schema 卡片、問題、使用者附加篩選、固定 few-shot 範例；模型優先取本次對話使用的 chat 模型，取不到則退回租戶預設） — 驗證：單元測試確認 prompt 內含候選元素且不含候選集合以外的欄位
- [x] 6.3 實作 `bi_query` 工具（`internal/agent/tools/bi_query.go`）：參數 schema 與設計文檔 §5.2 一致，輸出 payload 含 `display_type` / `status` / `s2sql` / `sql` / `columns` / `rows` / `chart` / `warnings` / `elapsed_ms` — 驗證：單元測試確認成功與澄清兩種結果的 payload 形狀
- [x] 6.4 在 `internal/agent/tools/definitions.go` 新增工具常數並加入 `SwitchManagedTools()` — 驗證：既有 `catalog_test.go` 與允許清單校驗測試仍通過
- [x] 6.5 在 `internal/application/service/agent_service.go` 條件式注入工具（先移除再依條件加回；旗標關閉或無語意模型時不註冊） — 驗證：單元測試確認有語意模型時註冊、沒有時不註冊
- [x] 6.6 在 `internal/modelcontext/tool_policy.go` 設定問數工具的輸出策略、在 `internal/modelcontext/model_output.go` 增加分支讓模型看到欄位與資料列且不含物理 SQL — 驗證：單元測試確認模型內容包含資料列且不含物理 SQL
- [x] 6.7 為上述所有對共用檔案的改動加上帶標記的錨點註解 — 驗證：檢視每處改動皆有標記區塊與設計依據的說明

## 7. 前端結果卡片

- [x] 7.1 在前端加入圖表庫相依並安裝 — 驗證：`pnpm install` 成功且 `pnpm build` 通過
- [x] 7.2 新增 `tool-results/BiQueryResult.vue`：上半部依圖表類型畫折線/長條/數值卡/表格、下半部資料表格、可展開顯示 SQL、中介表示與警告 — 驗證：元件測試分別以四種圖表類型渲染並斷言內容
- [x] 7.3 在 `ToolResultRenderer.vue` 增加問數分支、在 `types/tool-results.ts` 增加型別與資料介面、補齊 i18n 語系 — 驗證：`pnpm check-i18n` 通過且 `pnpm build` 通過
- [x] 7.4 確認未知結果型別時仍退回原始輸出文字 — 驗證：元件測試以未知的 `displayType` 渲染，斷言顯示原始輸出而非空白

## 8. 整合契約測試與升級文件

- [x] 8.1 建立 `internal/chatbi/contract_test.go`：工具在有/無語意模型時的註冊結果、工具參數為合法 JSON Schema、輸出資料帶有預期的結果型別 — 驗證：測試在故意破壞條件時會失敗
- [x] 8.2 建立中介表示到物理 SQL 的黃金測試（4~6 組固定案例逐字比對，時間區間須等於設計文檔 §3.0 的 token 表且不得出現 `now() - INTERVAL`） — 驗證：測試涵蓋單指標、指標加維度、派生指標與時間區間四類案例
- [x] 8.3 建立 Guard 黃金測試：把設計文檔 §3.4 的物理 SQL 送進 `utils.ValidateSQL`，且確認中介表示本身不會被送去驗證 — 驗證：測試涵蓋通過與被拒兩種案例
- [x] 8.4 建立遷移獨立性測試：上游遷移目錄出現與語義層相同編號時，語義層遷移仍成功 — 驗證：測試以重複編號情境執行兩套遷移
- [x] 8.5 撰寫升級手冊（`docs/dev/chatbi-upgrade.md`）：合併流程、檢查清單、衝突處理原則（衝突一律在自有檔案解決，不改上游邏輯） — 驗證：手冊中的步驟可逐條照做執行
- [x] 8.6 跑完整驗證：`go build ./...`、`go test ./...`、前端 `pnpm build` 與測試 — 驗證：全部通過

## Workflow follow-up

- 實作完成後執行 `openspec verify` 核對實作與規格一致，再進行變更封存。

## 9. 圖表修正：兩條軸依欄位名解析

畫圖失敗的原因：圖表建議指名 x 與 y 的欄位名，但前端元件假設第一欄是橫軸、第二欄是縱軸。
實際回傳的欄位順序由語言模型決定（`columns: ["gmv", "created_at"]`），於是畫出來的是
「x 軸是數字、y 軸是 0」的垃圾圖。

- [x] 9.1 `biChart.ts` 的 `chartSeries` 改依圖表建議指名的欄位名解析兩條軸的索引，欄位名找不到時回傳 nil — 驗證：單元測試以欄位順序為「指標、維度」的真實 payload 斷言 x 取維度、y 取指標
- [x] 9.2 `BiQueryResult.vue` 把圖表建議與欄位清單交給 `chartSeries`，並在繪製前確認兩個欄位都存在 — 驗證：元件測試以欄位缺漏的 payload 斷言不繪製圖表
- [x] 9.3 圖表建議指名的欄位不存在時只顯示資料表格，不畫空圖 — 驗證：元件測試斷言畫布不存在且表格存在
- [x] 9.4 後端的圖表建議維持只送形狀（類型、兩條軸的欄位名與顯示名），不產出圖片 — 驗證：合約測試斷言結果的資料內容沒有圖片欄位，且圖表建議含 x 與 y 的欄位名
- [x] 9.5 在瀏覽器實測：以「本月各月的成交總額」與「各地區的成交總額」兩題，確認折線圖的橫軸是時間／地區、縱軸是成交額 — 驗證：畫面截圖與後端回傳的欄位順序不一致時仍正確
