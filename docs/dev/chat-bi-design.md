# WeKnora × Chat BI 模組設計文檔

> 目標：在 [WeKnora](https://github.com/Tencent/WeKnora) 上新增一個原生的 **Chat BI**（智能問數）模組。
> 設計理念抽離自 [SuperSonic](https://github.com/supersonicbi/supersonic) 的 Headless BI 語義層與 Chat BI 問數鏈路，
> 但**不搬運其 Java / React 代碼**，而是以 WeKnora 現有的 Go 後端 + PostgreSQL(pgvector) + Vue3 前端重新實現。
>
> 本文件是**設計文檔**，不是實作計畫。實作排程與任務拆解另見（尚未撰寫）。

---

## 0. 設計前提與取捨摘要

### 0.1 已確認的技術決策

| 決策項 | 選擇 | 理由 |
|---|---|---|
| 執行環境 | **純 Go**（單體，無新增 Python 微服務） | WeKnora 現有只有 `docreader` 一個 Python 服務（gRPC）；BI 模組若另起 Python 服務會增加部署負擔。Go 端已內建 `pg_query_go`（PostgreSQL 官方 parser），能力可對標 `sqlglot`。 |
| SQL 解析/校驗 | **`pg_query_go` v6** 取代 `sqlglot` | 已在 `go.mod`（WeKnora `internal/utils/pg_query_cgo.go` 已用於 `database_query` / `data_analysis` 工具）。**限制一**：只解析 PostgreSQL 方言 → 因此 S2SQL 必須設計成「方言中立且受限的文法」，只有最終物理 SQL 才走 dialect 渲染。**限制二**：需要 cgo（`//go:build cgo`；WeKnora 主線建置 `CGO_ENABLED=1`，但 `localsandbox` 等子包會以 `CGO_ENABLED=0` 交叉編譯 → BI 模組不可進那些包）。 |
| 底層數據源 | **模型支援多數據源，MVP 僅實測 PostgreSQL** | `bi_datasource.dialect` 預留 `postgres/mysql/clickhouse`；Dialect 介面先給 PG 實作，其餘 stub 並明確報錯。 |
| 文檔產出 | 獨立設計文檔，`plan.md` 保留為原始需求 | 本檔案。 |
| 升級相容性 | **BI 用自己的遷移目錄與版本序號 + 平台級工具接入 + 整合契約測試** | WeKnora 是上游開源專案，二次開發者每次 `git pull upstream` 都可能撞到我們改過的檔案。**硬性目標：升級不能影響 Chat BI**。完整策略見 **§6**。 |

### 0.2 從 SuperSonic 抽離的「不變核心」

SuperSonic 的問數鏈路（`ChatWorkflowEngine`）核心是六段：**Mapping → Parsing → S2SQL Correcting → Translating → Validating → Physical SQL Correcting**。
我們保留這個**分段責任**，但每一段的實作方式大幅簡化：

| SuperSonic 機制 | 我們保留什麼 | 我們砍掉什麼 |
|---|---|---|
| 語義元素（metric / dimension）作為 LLM 與物理層之間的**中介表示** | ✅ 完全保留，這是整套設計的心臟 | — |
| 欄位白名單校驗（`SqlQueryParser.allFieldMatched`） | ✅ 升級為 S2SQL-Lite 文法限制 + AST 白名單比對 | — |
| JOIN 由語義層決定而非 LLM 決定 | ✅ LLM 仍不產 JOIN。**MVP 一次查詢只碰一個 dataset**；候選跨 dataset 就澄清。`bi_relation` 表保留，執行期不讀，二期再做有向 JOIN | Calcite `SqlBuilder` + JGraphT。MVP 不做 BFS |
| 指標口徑（agg / expr / 派生指標）由語義層定義 | ✅ 完全保留（`bi_metric`） | JSqlParser AST 改寫 → 自寫受限 renderer |
| 字典/詞典做 schema 映射 | ✅ 保留概念 | HanLP 自訂字典（DoubleArrayTrie + 拼音 + 前綴/後綴搜尋）→ 沿用 WeKnora 既有的 embedding + BM25 + RRF 混合檢索 |
| LLM 自我糾錯 / 自我一致性 / 多輪 rewrite | ❌ | 全砍（SuperSonic 自己這三個預設也都是關閉的：`PARSER_RULE_CORRECTOR_ENABLE=false`、`LLMSqlCorrector`/`LLMPhysicalSqlCorrector` default disabled、`REWRITE_MULTI_TURN` disabled） |
| 主題域樹 / 資料集聚合 / 權限分級 | ❌ | 全砍（改用 WeKnora 既有的 `tenant_id` + 4 級 RBAC） |

### 0.3 落地位置速查（WeKnora 既有檔案）

| 新增 / 修改 | 位置 | 說明 |
|---|---|---|
| 新增 | `internal/application/service/chatbi/` | BI 核心服務（召回 → 生成 → 校驗 → 渲染 → 執行 → 圖表） |
| 新增 | `internal/agent/tools/bi_query.go` | 對外唯一入口：Agent Tool `bi_query` |
| 新增 | `internal/chatbi/contract_test.go` | 整合契約測試（升級安全的核心，見 §6.4） |
| **修改（共享）** | `internal/agent/tools/definitions.go` | 常數 `ToolBIQuery`，並加入 `SwitchManagedTools()` |
| **修改（共享）** | `internal/application/service/agent_service.go` | 條件式注入 + switch 內一個 `case`（帶錨點註解） |
| **修改（共享）** | `internal/router/router.go` | 呼叫 `RegisterBIRoutes`（函式簽名多一個 handler 參數） |
| **修改（共享）** | `internal/container/container.go` | `Provide` BI handler 與 `ChatBIService` |
| **修改（共享）** | `internal/modelcontext/tool_policy.go` | `bi_query`：`sourceOutput: true` |
| **修改（共享）** | `internal/modelcontext/model_output.go` | `display_type == "bi_query"` 時把 `columns` / `rows` 編成模型文本 |
| **修改（可降級）** | `internal/agent/act.go` | `toolDisplayNames` 加「智能問數」。漏了只顯示 `bi_query`。不可用「查詢數據」（已被 `database_query` 占用） |
| **修改（可降級）** | `internal/im/tool_display.go` | `imToolNameLabels` 加同一中文名。漏了 IM 顯示原始工具名 |
| 新增 | `internal/router/routes_bi.go` | 語義層 CRUD 的 REST 路由（`RegisterBIRoutes`） |
| 新增 | `internal/handler/bi/` | HTTP handler |
| 新增 | `migrations/bi/000001_bi_semantic_layer.*.sql` | 語義層 DDL（**獨立目錄與版本序號**，見 §6.2） |
| 新增 | `migrations/bi/000002_bi_element_embedding.*.sql` | 元素向量索引 DDL |
| 新增 | `frontend/src/views/chat/components/tool-results/BiQueryResult.vue` | 結果卡片（表格 + 圖表） |
| 修改（可降級） | `frontend/src/views/chat/components/ToolResultRenderer.vue` | 新增 `displayType === 'bi_query'` 分支；漏了會 fallback 到純文字 |
| 修改（可降級） | `frontend/src/types/tool-results.ts` | `DisplayType` union 加 `'bi_query'`；新增 `BiQueryData` |
| 新增（可選，二期） | `internal/mcpserver/tools_bi.go` | 對外暴露 `bi_query` MCP tool |

> **必要的共享檔案是上面 6 個**（定義、註冊、路由、dig、policy、模型輸出）。
> 只加 `tool_policy.go` 而不改 `model_output.go` 時，`ModelOutput` 的 default 分支只回 `Output` 摘要，行在 `Data` 裡，模型看不到。
> `act.go` 與 `internal/im/tool_display.go` 各一行，可降級。完整取捨見 **§6**。

---

## 1. 核心業務流程圖

### 1.1 端到端主流程

```
┌────────────── 用戶提問（WeKnora chat / agent-chat 既有入口）───────────────┐
│  「上個月華北區各渠道的 GMV」                                                     │
└──────────────────────────────────┬───────────────────────────────────────────┘
                                   │ POST /api/v1/agent-chat/:session_id
                                   ▼
            ┌──────── Agent Engine（既有 ReAct 迴圈，不改動）────────┐
            │  依 tool description 判定「這是問數」→ 呼叫 bi_query     │
            └──────────────────────────────┬──────────────────────────┘
                                           ▼
╔═ ChatBI Service（internal/application/service/chatbi） ═════════════════════╗
║                                                                             ║
║  ┌── S1  Schema Recall（召回語義元素） ──────────────────────────────────┐  ║
║  │query ─┬─► ① 詞典精確命中：metric/dimension 的 alias、biz_name 前綴    │  ║
║  │       ├─► ② 向量檢索：bi_element_embedding (halfvec + HNSW, cosine)   │  ║
║  │       └─► ③ 關鍵詞檢索：BM25 `content ||| ?`（chinese_lindera）       │  ║
║  │           ──► 歸一化 RRF ──► top-K 候選 {metrics, dimensions, 一個 dataset} │  ║
║  │⚠ 詞典未精確命中且 top-1 歸一化分 < 0.35 ─► status=clarify（不硬猜）   │  ║
║  └───────────────────────────────────────────────────────────────────────┘  ║
║                                                                             ║
║  ┌── S2  Semantic Parse（LLM 生成 S2SQL-Lite） ──────────────────────────┐  ║
║  │prompt = 候選 schema 卡片（Metrics/Dimensions）+ 問題 + 使用者附加篩選 │  ║
║  │約束   = 受限文法：無 FROM（renderer 補）、無 JOIN、無子查詢、無多語句 │  ║
║  │output = S2SQL-Lite（只寫 biz_name，不寫 agg / FROM / JOIN）           │  ║
║  └───────────────────────────────────────────────────────────────────────┘  ║
║                                                                             ║
║  ┌── S3  Semantic Correct（規則式校驗，pg_query AST） ───────────────────┐  ║
║  │C1 欄位白名單：ColumnRef ⊆ 候選？否 → 正規化後精確命中 alias 才替換    │  ║
║  │     仍不符 → 整句澄清，不刪 WHERE、不刪 SELECT 維度                   │  ║
║  │C2 值域：value_map 為空則字面值原樣下推；非空且未命中 → 整句澄清       │  ║
║  │     時間維的絕對日期與 @token 不走 value_map。OR 任一枝失敗則整段失敗 │  ║
║  │C3 S2SQL 不得出現聚合函數；agg 只在渲染時讀 bi_metric                  │  ║
║  │C4 GROUP BY 完整性：SELECT 的非指標維度補進 GROUP BY                   │  ║
║  │C5 @token 按 §3.0 表換算；無時間條件 → 注入 default_time_range         │  ║
║  │C6 METRIC 的 expr 原文不得含聚合，且引用的 metric 必須存在             │  ║
║  └───────────────────────────────────────────────────────────────────────┘  ║
║                                                                             ║
║  ┌── S4  Semantic Translate（自寫受限 renderer，取代 Calcite） ──────────┐  ║
║  │S2SQL-Lite → SemanticPlan → 物理 SQL：                                 │  ║
║  │ • dataset  → FROM（候選只屬於一個 dataset；跨 dataset 則澄清）        │  ║
║  │ • metric   → agg(expr)；filter 全相同才 AND 一次，否則整句澄清         │  ║
║  │ • METRIC   → 展開子指標，最外層不再套 agg                              │  ║
║  │ • 時間     → 只按 §3.0 token 表，用 current_date / date_trunc         │  ║
║  └───────────────────────────────────────────────────────────────────────┘  ║
║                                                                             ║
║  ┌── S5  Guard + Execute ────────────────────────────────────────────────┐  ║
║  │Guard：僅允許 SELECT / 單語句 / 無 CTE / 唯讀交易 / timeout /          │  ║
║  │       row_limit / 表名白名單 / search_path 限定 schema                │  ║
║  │Exec ：pgx pool（per datasource）→ columns + rows + elapsed_ms         │  ║
║  └───────────────────────────────────────────────────────────────────────┘  ║
║                                                                             ║
║  ┌── S6  Chart Recommend（規則式，不呼叫 LLM） ──────────────────────────┐  ║
║  │SELECT 含時間維度 + 單指標 → line；單分類維 + 單指標 → bar             │  ║
║  │單指標無維度 → KPI；兩個分類維、多指標或 >2 維 → table                 │  ║
║  │時間只出現在 WHERE 時不當成 line                                       │  ║
║  └───────────────────────────────────────────────────────────────────────┘  ║
║                                                                             ║
╚═════════════════════════════════════════════════════════════════════════════╝
                    │ ToolResult{Output: 摘要文字, Data: {s2sql, sql, columns, rows, chart, warnings}}
                    ▼
       Agent 最終回答（敘述 + 卡片 payload）→ 既有 SSE → 前端 BiQueryResult.vue
```

### 1.2 語義層「建模期」流程（離線，一次性）

```
建立數據源（連線測試）
      ▼
建立語義模型 bi_dataset（只綁實體表 table_query、partition 時間欄位、預設時間區間）
      ▼
定義 bi_dimension / bi_metric（含 agg、expr、口徑 filter_sql、單位、別名、值域映射）
      ▼
POST /api/v1/bi/datasets/:id/reindex
      → 為每個 metric / dimension 產生一句自然語言描述
   （例：「GMV｜成交總額｜別名：成交金額、銷售額｜單位：元｜聚合：SUM」）
      ▼
Embedding（沿用 WeKnora internal/models/embedding）→ 寫入 bi_element_embedding
      ▼
BM25 + HNSW 索引就緒 → 問數鏈路的 S1 召回可服務
```

> **設計取捨**：SuperSonic 的 Knowledge Base 會「定期從語義模型抽取 schema 並重建字典與索引」。
> 我們改成**手動觸發的重建**（模型/指標/維度變更時，或呼叫 reindex）。MVP 沒有管理頁，入口就是這支 REST。
> 理由：作品集規模的語義層只有數十到數百個元素，全量重建成本 < 1 秒，沒有排程的必要；
> 而「變更即重建」能消除 SuperSonic 那條「索引與模型不一致」的常見故障模式。

---

## 2. 輕量化語義層資料模型（PostgreSQL DDL）

### 2.1 從 SuperSonic 的 14 張表到 4 張核心表

SuperSonic 的語義層（`s2_domain` / `s2_model` / `s2_data_set` / `s2_database` / `s2_metric` /
`s2_dimension` / `s2_model_rela` / `s2_term` / `s2_tag` / `s2_tag_object` /
`s2_dictionary_conf` / `s2_dictionary_task` / `s2_query_rule` / `s2_query_stat_info`）精簡為：

| 我們的表 | 合併了 SuperSonic 的 | 保留的核心語義 |
|---|---|---|
| `bi_dataset` | `s2_domain` + `s2_model` + `s2_data_set` + `s2_database`（連線部分移到 `bi_datasource`） | 主題域（扁平欄位）、物理表/SQL 綁定、主鍵、partition 時間欄位、預設時間區間 |
| `bi_metric` | `s2_metric` | 指標口徑：`metric_type`、`define_type`、`agg`、`expr`、`filter_sql`、單位、格式、別名、派生指標引用 |
| `bi_dimension` | `s2_dimension` | 維度：`dim_type`、`expr`、`data_type`、時間粒度、別名、**值域映射**（`s2_dimension.dim_value_maps`） |
| `bi_relation` | `s2_model_rela` | 模型間 JOIN 關係與連接條件 |

**被刻意砍掉的、以及為什麼不影響 MVP**：

- `s2_domain` 的 `parent_id` 樹 → 改成 `bi_dataset.domain` 扁平字串欄位。主題域階層對「作品集規模」沒有價值。
- `s2_data_set`（多模型聚合數據集，含各自的權限與 query_config）→ 我們**一個 dataset = 一個模型**。
  MVP 一次查詢只碰一個 dataset；跨模型直接澄清。`bi_relation` 留表，執行期不讀（見 §3.2）。二期才做有向 JOIN。
- `s2_term`（業務術語 → 多指標的映射）→ **併入別名機制**：一個「術語」若只對應單一指標，它就是該指標的 `alias`；
  若對應多指標，它是**派生指標**（`define_type=METRIC`）。兩種情況都能用既有欄位表達，無需獨立表。
- `s2_database` → 拆成 `bi_datasource`（基礎設施表，非語義層本體），理由見 §2.2。
- `s2_tag` / `s2_tag_object` / `s2_query_rule` / `s2_query_stat_info` / `s2_dictionary_*` → 全砍（見 §4）。
- `s2_dimension.dim_value_maps` 的 `{bizName, techName, alias[]}` 陣列結構 → 簡化成 `value_map JSONB`（見 §2.5）。

### 2.2 表 A：`bi_datasource`（數據源連線，基礎設施）

```sql
-- 數據源：一個業務資料庫連線。多個 bi_dataset 可共用同一個 datasource。
CREATE TABLE IF NOT EXISTS bi_datasource (
    id                VARCHAR(36)  PRIMARY KEY,
    tenant_id         BIGINT       NOT NULL,
    name              VARCHAR(128) NOT NULL,
    dialect           VARCHAR(32)  NOT NULL DEFAULT 'postgres',  -- postgres | mysql | clickhouse
    host              VARCHAR(255) NOT NULL,
    port              INT          NOT NULL DEFAULT 5432,
    db_name           VARCHAR(128) NOT NULL,
    username          VARCHAR(128) NOT NULL,
    password_encrypted TEXT        NOT NULL,  -- utils.EncryptAESGCM(pw, utils.GetAESKey())
    ssl_mode          VARCHAR(16)  NOT NULL DEFAULT 'require',   -- disable | require | verify-full
    allowed_schemas   JSONB        NOT NULL DEFAULT '["public"]'::jsonb,
        -- 允許查詢的 schema 白名單。物理 SQL 一律使用「未限定名稱」，
        -- 由連線層 SET search_path 決定實際 schema。一次查詢只設一個 schema_name（見 §5.4）。
        -- 為什麼需要它：WeKnora 既有的 ValidateSQL 在 WithAllowedTables 開啟時
        -- 會拒絕任何非 public 的 schema-qualified 表名（inject.go 的 RangeVar 分支）。
        -- 我們選擇不修改該共用程式，改用 search_path + 本欄位白名單。
    status            VARCHAR(32)  NOT NULL DEFAULT 'active',     -- active | inactive
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_bi_datasource_tenant ON bi_datasource (tenant_id) WHERE deleted_at IS NULL;
```

**業務含義**：WeKnora 現有的 `data_sources` 表是「文件型外部來源（Feishu / Notion / Confluence）」的同步設定，
與 BI 的「可執行 SQL 的關聯式資料庫」是兩件事，不能共用。
`database_query` 工具雖然會查 WeKnora 自己的 metadata 表，但它只對 `knowledge_bases/knowledges/chunks` 三張表開放、且只讀，
**無法承載「查詢使用者自己的業務庫」**。所以 BI 模組需要獨立的連線登錄檔。

密碼沿用 WeKnora 既有的 `internal/utils/crypto.go`：
寫入 `utils.EncryptAESGCM(plaintext, utils.GetAESKey())`（注意簽名是 `(plaintext string, key []byte)`，
**沒有** `EncryptStoredSecret` 這種單參數版本，只有 `DecryptStoredSecret` 是單參數），
key 取自環境變數 `SYSTEM_AES_KEY`（`GetAESKey()` 要求長度 32，否則回傳 nil，此時 `EncryptAESGCM` 會原樣返回明文）。
**建立數據源時若 key 為 nil，或加密結果沒有 `enc:v1:` 前綴，API 回 400，不寫入這一行。** 不因此讓整個 WeKnora 啟動失敗。

### 2.3 表 B：`bi_dataset`（語義模型）

```sql
-- 語義模型：一個可問數的業務主題。取代 SuperSonic 的 domain/model/data_set 三張表。
CREATE TABLE IF NOT EXISTS bi_dataset (
    id                   VARCHAR(36)  PRIMARY KEY,
    tenant_id            BIGINT       NOT NULL,
    datasource_id        VARCHAR(36)  NOT NULL,

    name                 VARCHAR(128) NOT NULL,          -- 顯示名：「電商營收」
    biz_name             VARCHAR(128) NOT NULL,          -- 技術名，S2SQL 的 FROM 目標
    domain               VARCHAR(128),                   -- 主題域（扁平，取代 s2_domain 樹）
    description          TEXT,

    model_type           VARCHAR(16)  NOT NULL DEFAULT 'table_query', -- MVP 只允許 table_query
    table_name           VARCHAR(255) NOT NULL,          -- 實體表名（**不含 schema**）。邏輯模型用客戶庫的視圖
    schema_name          VARCHAR(64)  NOT NULL DEFAULT 'public',  -- 該表所在的 schema；一次查詢只用這一個

    primary_keys         JSONB         NOT NULL DEFAULT '[]'::jsonb,  -- ["id"]
    partition_time_field VARCHAR(128),                   -- 分區時間欄位，如 "created_at"
    default_time_range   JSONB         NOT NULL DEFAULT '{}'::jsonb,
        -- {"agg":{"start":"-30d","end":"now"},"detail":{"start":"-7d","end":"now"}}
        -- 渲染時用 current_date，不用應用程式時鐘，也不用 now() - interval。
        -- "-30d" → >= current_date - INTERVAL '30 days' AND < current_date + INTERVAL '1 day'

    row_limit            INT           NOT NULL DEFAULT 1000,
    status               VARCHAR(32)  NOT NULL DEFAULT 'active',     -- active | inactive
    created_at           TIMESTAMPTZ   NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ   NOT NULL DEFAULT now(),
    deleted_at           TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_bi_dataset_tenant_biz
    ON bi_dataset (tenant_id, biz_name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_bi_dataset_tenant ON bi_dataset (tenant_id) WHERE deleted_at IS NULL;
```

**對應 SuperSonic**：合併 `s2_domain.name`（→ `domain`）、`s2_model.biz_name`（→ `biz_name`）、
`s2_model.model_detail.tableQuery`（→ `table_name`；MVP 不收 `sqlQuery`）、
`s2_model.model_detail.identifiers`（→ `primary_keys`）、
`QueryConfig.aggregateTypeDefaultConfig`（→ `default_time_range`）。

> **為什麼 `table_name` 不含 schema**：
> WeKnora 既有的 `ValidateSQL` 在 `WithAllowedTables` 開啟時，會對任何 `Schemaname != "" && != "public"`
> 的 `RangeVar` 直接報錯（`inject.go` 的 `RangeVar` 分支：`qualified table access is not allowed`）。
> 這個判斷**不是**由 `WithNoSchemaAccess()` 控制，因此 §5.4 選擇「不用該選項」並不能避開它。
> 我們的解法：**物理 SQL 一律使用未限定表名，schema 由連線層的 `SET search_path` 決定**，
> 而 `search_path` **只設成這一個** `bi_dataset.schema_name`（必須落在 `allowed_schemas` 裡），識別字用 `quote_ident`。
> 這樣既不必修改共用安全程式，也不會讓兩張同名表靠 search_path 順序撞在一起。

### 2.4 表 C：`bi_metric`（指標）

```sql
-- 指標：口徑的唯一真相來源。LLM 只能引用 biz_name，不得自行推導聚合或公式。
CREATE TABLE IF NOT EXISTS bi_metric (
    id                VARCHAR(36)  PRIMARY KEY,
    tenant_id         BIGINT       NOT NULL,
    dataset_id        VARCHAR(36)  NOT NULL,

    name              VARCHAR(128) NOT NULL,   -- 顯示名：「成交總額」
    biz_name          VARCHAR(128) NOT NULL,   -- 技術名：「gmv」
    description       TEXT,

    metric_type       VARCHAR(16)  NOT NULL DEFAULT 'ATOMIC',   -- ATOMIC | DERIVED
    define_type       VARCHAR(16)  NOT NULL DEFAULT 'MEASURE',  -- MEASURE | METRIC（MVP 沒有 FIELD）
    agg               VARCHAR(32)  NOT NULL DEFAULT 'SUM',      -- SUM|AVG|MAX|MIN|COUNT|COUNT_DISTINCT；只用於 MEASURE
    expr              TEXT         NOT NULL,   -- MEASURE："amount"；METRIC："gmv - refund_amount"
    filter_sql        TEXT,                   -- 只用於 MEASURE："status = 'PAID' AND is_test = false"
    unit              VARCHAR(32),            -- 單位：「元」
    data_format       VARCHAR(64),            -- 顯示格式："#,##0.00"

    alias             JSONB        NOT NULL DEFAULT '[]'::jsonb, -- 別名/術語：["成交金額","銷售額"]
    relate_dimensions JSONB        NOT NULL DEFAULT '[]'::jsonb, -- 可下鑽維度 biz_name 列表
    sort_order        INT          NOT NULL DEFAULT 0,

    -- 同比/環比欄位保留，MVP 不讀、不渲染（見 §3.3⑤、§4.3）
    ratio_type        VARCHAR(16),            -- 二期：YOY | MOM | WOW | DOD
    ratio_base_metric VARCHAR(128),
    ratio_granularity VARCHAR(16),

    status            VARCHAR(32)  NOT NULL DEFAULT 'active',
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_bi_metric_dataset_biz
    ON bi_metric (tenant_id, dataset_id, biz_name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_bi_metric_dataset ON bi_metric (dataset_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_bi_metric_tenant  ON bi_metric (tenant_id)  WHERE deleted_at IS NULL;
```

**欄位語意（對應 SuperSonic）**：

| 本表欄位 | SuperSonic 對應 | 業務含義 |
|---|---|---|
| `metric_type` | `s2_metric.type` | `ATOMIC` = 基本指標（直接聚合物理欄位）；`DERIVED` = 由其他指標計算 |
| `define_type` | `s2_metric.define_type` | MVP 只有兩種。`MEASURE`：`expr` **不得**含聚合，聚合由 `agg` 決定。`METRIC`：`expr` 引用其他 metric，**不得**含聚合，渲染時不再套外層 `agg`。沒有 `FIELD` |
| `agg` | `s2_model.model_detail.measures[].agg` | 只作用在 `MEASURE`。`COUNT_DISTINCT` 渲染成 `COUNT(DISTINCT expr)` |
| `expr` | `MetricDefineBy*Params.expr` | `MEASURE` 渲染成 `agg(expr)`；`METRIC` 把子 metric 展開後原樣放入 SELECT |
| `filter_sql` | `MetricDefineBy*Params.filterSql` | 只作用在 `MEASURE`。展開後，這次查詢裡每個 MEASURE 的 `filter_sql` 必須逐字相同（都是空也算相同），才把那一條以 `AND` 放進外層 WHERE **一次**。有任何一條不同（含一條有、一條空）就 `status=clarify`，不執行。按聚合分開的 `FILTER (WHERE …)` 是二期 |
| `alias` | `s2_metric.alias`（逗號分隔字串） | 改為 JSONB 陣列，避免中文別名含逗號時的解析歧義 |
| `relate_dimensions` | `s2_metric.relateDimensions` | 可下鑽維度 |
| `ratio_type` / `ratio_base_metric` | `RatioOverType` + `MetricRatioParser` | 欄位留著。MVP 問到同比/環比就澄清，不渲染（§3.3⑤、§4.3） |

**我們與 SuperSonic 的差異（重要）**：SuperSonic 的 `agg` 藏在 `model_detail.measures[]` 裡，
要靠 `MetricServiceImpl.getDefaultAgg()` 在執行期反查模型；我們把它提升為 metric 的一等欄位，
消除一次反查與一個可能的 NPE 點。

### 2.5 表 D：`bi_dimension`（維度）

```sql
-- 維度：可分組的欄位。value_map 同時承擔「維度值 → 物理值」與「別名 → 維度值」的映射。
CREATE TABLE IF NOT EXISTS bi_dimension (
    id               VARCHAR(36)  PRIMARY KEY,
    tenant_id        BIGINT       NOT NULL,
    dataset_id       VARCHAR(36)  NOT NULL,

    name             VARCHAR(128) NOT NULL,   -- 顯示名：「銷售地區」
    biz_name         VARCHAR(128) NOT NULL,   -- 技術名：「region」
    description      TEXT,

    dim_type         VARCHAR(32)  NOT NULL DEFAULT 'categorical',
        -- categorical | time | partition_time | primary_key
    semantic_type    VARCHAR(32)  NOT NULL DEFAULT 'CATEGORY',  -- CATEGORY | DATE | NUMBER
    expr             TEXT         NOT NULL,   -- 物理表達式："region_code"
    data_type        VARCHAR(32),            -- varchar | date | int | numeric ...
    time_granularity VARCHAR(16),            -- day|week|month|quarter|year（dim_type=time 時）
    is_primary       BOOLEAN      NOT NULL DEFAULT false,

    alias            JSONB        NOT NULL DEFAULT '[]'::jsonb,  -- ["地區","區域"]
    value_map        JSONB        NOT NULL DEFAULT '{}'::jsonb,
        -- {"華北":["north","華北區"],"north":"north","華中":"central"}
        -- 鍵 = 使用者可能說的說法；值 = 陣列時取第一個為物理值，純量時即物理值
    default_values   JSONB        NOT NULL DEFAULT '[]'::jsonb,

    sort_order       INT          NOT NULL DEFAULT 0,
    status           VARCHAR(32)  NOT NULL DEFAULT 'active',
    created_at       TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at       TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_bi_dimension_dataset_biz
    ON bi_dimension (tenant_id, dataset_id, biz_name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_bi_dimension_dataset ON bi_dimension (dataset_id) WHERE deleted_at IS NULL;
```

**對應 SuperSonic**：`dim_type` ≈ `s2_dimension.type`；`semantic_type` ≈ `s2_dimension.semanticType`；
`value_map` ≈ `s2_dimension.dim_value_maps`（`[{bizName,techName,alias[]}]`）**加上** `KnowledgeBaseService.addDimValueAlias` 的記憶體別名表——
我們把兩者合併成一張 JSONB 對照表，一處查詢即可完成「使用者說法 → 物理值」。

### 2.6 表 E：`bi_relation`（模型間 JOIN 關係）

```sql
-- 模型間關係：二期 JOIN 的真相來源。MVP 建表，執行期不讀。LLM 仍然不產 JOIN。
CREATE TABLE IF NOT EXISTS bi_relation (
    id              VARCHAR(36)  PRIMARY KEY,
    tenant_id       BIGINT       NOT NULL,
    from_dataset_id VARCHAR(36)  NOT NULL,
    to_dataset_id   VARCHAR(36)  NOT NULL,
    join_type       VARCHAR(16)  NOT NULL DEFAULT 'inner join',  -- inner join | left join | right join
    join_conditions JSONB        NOT NULL DEFAULT '[]'::jsonb,
        -- [{"leftField":"orders.customer_id","operator":"=","rightField":"customers.id"}]
    description     TEXT,
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at      TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_bi_relation_from ON bi_relation (from_dataset_id);
CREATE INDEX IF NOT EXISTS idx_bi_relation_to   ON bi_relation (to_dataset_id);
```

**對應 SuperSonic**：`s2_model_rela`（`from_model_id` / `to_model_id` / `join_type` / `join_condition` JSONB）。
SuperSonic 用它餵給 JGraphT + Dijkstra。MVP 不走這條路徑（見 §3.2）。二期若做，用有向邊，並在多條路徑時澄清，不做無權 BFS。

### 2.7 附：元素向量索引表（基礎設施，非語義層本體）

```sql
-- 語義元素的檢索索引。刻意做成獨立表：embedding 維度隨模型而變（與 WeKnora 既有 embeddings 表同構），
-- 且 embeddings 表的 BM25 索引綁定 knowledge_* 欄位，不適合混入語義元素。
CREATE TABLE IF NOT EXISTS bi_element_embedding (
    id                BIGSERIAL    PRIMARY KEY,
    tenant_id         BIGINT       NOT NULL,
    source_id         VARCHAR(64)  NOT NULL,   -- "metric:<metric_id>" / "dimension:<dimension_id>"
    source_type       SMALLINT     NOT NULL,   -- 1 = metric, 2 = dimension
    content           TEXT         NOT NULL,   -- 自然語言描述，供 BM25 與向量使用
    embedding_model_id VARCHAR(64) NOT NULL,   -- 產生此向量的模型 id（換模型必須重建，否則不同模型的向量混在一張表）
    dimension         INT          NOT NULL,
    embedding         halfvec,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    CONSTRAINT uq_bi_element_embedding UNIQUE (source_id, source_type)
);
CREATE INDEX IF NOT EXISTS idx_bi_element_embedding_tenant ON bi_element_embedding (tenant_id);
CREATE INDEX IF NOT EXISTS idx_bi_element_embedding_model  ON bi_element_embedding (embedding_model_id);

-- BM25（ParadeDB pg_search）索引，中文分詞沿用既有 embeddings 表的 chinese_lindera
CREATE INDEX IF NOT EXISTS bi_element_embedding_search_idx ON bi_element_embedding
    USING bm25 (id, tenant_id, content)
    WITH (key_field = 'id',
          text_fields = '{"content": {"tokenizer": {"type": "chinese_lindera"}}}');
```

**HNSW 索引不寫進遷移檔的常數裡。** `migrations/bi/000002` 只建表和上面的 BM25。
遷移執行時還沒有租戶的 embedding 模型，不能把維度寫死（倉庫裡已有的寬度是 3584 與 798，不是某個固定的 1024）。

`embedding halfvec` 無型別，HNSW 必須 cast 成定長。語句與 `migrations/versioned/000002_embeddings.up.sql` 同形，`N` 是這次 reindex 讀到的租戶模型維度：

```sql
CREATE INDEX IF NOT EXISTS bi_element_embedding_hnsw_<N> ON bi_element_embedding
    USING hnsw ((embedding::halfvec(<N>)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE (dimension = <N>);
```

reindex 在同一個請求裡同步建立這個索引，不呼叫上游 `ensureHNSWIndex`（它把表名、`embeddings_embedding_idx_%d` 和 advisory lock 寫死）。
問數前若列上的 `embedding_model_id` 或 `dimension` 與租戶目前的預設模型不一致，拒絕檢索並要求重新 reindex，不用混合向量算相似度。

### 2.8 索引與擴充套件

```sql
-- DDL 擴充（migrations/bi/000002 內一併執行）
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pg_search;
```

MVP 不做 Levenshtein，不建 `pg_trgm`。模糊改名是二期。

### 2.9 跨資料庫支援的邊界（誠實聲明）

- **MVP 僅 PostgreSQL**：`dialect` 欄位已預留，但 `Dialect` 介面只有 `PostgresDialect` 實作；
  其他 dialect 在 `Build` 階段回傳明確錯誤（`dialect "mysql" is not implemented in MVP`），**不做半吊子的降級**。
- **S2SQL 不受方言影響**：S2SQL-Lite 是受限文法，由 `pg_query_go` 以 PostgreSQL 語法解析即可；
  方言差異只出現在 §3.4 的**物理 SQL 渲染層**（日期函式、佔位符、quoted identifier）。
- **Lite（SQLite）模式下 BI 模組優雅停用**（不是整個 app 啟動失敗）：
  `halfvec` / `pg_search` 在 SQLite 不存在，且 WeKnora 有一個受支援的 Lite 發行版，
  讓 BI 拖垮整個 app 是不可以接受的。詳細行為見 §5.8。

---

## 3. 抗幻覺關鍵機制

SuperSonic 的三個核心抗幻覺策略，與其 Go 端輕量化實現：

### 3.0 S2SQL-Lite：受限中介表示（整個設計的地基）

SuperSonic 的 S2SQL 沒有自己的文法（倉庫內 `*.g4` 檔案數為 0；`s2sql` 套件只放 LLM DTO），
它其實是「欄位名換成語義元素名的普通 SQL」，靠 JSqlParser / Calcite 解析。

我們更進一步，把 S2SQL 定義成**顯式的受限文法**，由 LLM 以純文字輸出、但**只允許下列結構**：

```ebnf
s2sql        = "SELECT" select_list [ where ] [ group_by ] [ having ] [ order_by ] [ limit ] ;
select_list  = select_item { "," select_item } ;
select_item  = metric_name | dimension_name ;   (* 不寫聚合函數 *)
metric_name  = biz_name ;
dimension_name = biz_name ;
where        = "WHERE" condition { ("AND" | "OR") condition } ;
condition    = dimension_name op literal ;
op           = "=" | "!=" | ">" | ">=" | "<" | "<=" | "IN" ;
literal      = number | "'" string "'" | "(" literal { "," literal } ")" ;
                (* string 以 '@' 開頭時是「時間 token」，見下方對照表 *)
group_by     = "GROUP BY" dimension_name { "," dimension_name } ;
having       = "HAVING" metric_name op literal ;
order_by     = "ORDER BY" ( metric_name | dimension_name ) [ "ASC" | "DESC" ] ;
limit        = "LIMIT" integer ;
```

**三個刻意的設計決定**：

1. **S2SQL 沒有 `FROM`，也沒有 JOIN。**
   `FROM` 由 renderer 補上。候選集合必須只屬於一個 dataset；跨了就澄清，不補 JOIN。
   LLM 寫不出 dataset 名，也就不能指名別的表。

2. **相對時間用 `@period` token，不用絕對日期**。
   在與時間維度的比較中，字面值若是 `'@'` 開頭的 token（如 `'@last_month'`、`'@last_7_days'`、`'@ytd'`），
   由 renderer 換算成實際的時間邊界（`dim = '@last_month'` 會被改寫成 `dim >= <start> AND dim < <end>`）。
   理由：「上個月」這類區間若讓 LLM 自行換算成 `'2025-11-01'`，
   它算錯時會產生一個**看起來合理但錯誤的數字**——正是本設計要消滅的幻覺類型。
   使用者明確說出絕對日期（「2024 年 3 月」）時仍可用絕對字面值，那屬於使用者給的事實，不是推算。
   token 的對應表由 renderer 持有（`time_scope.go`），LLM 只能選名字，不能選日期。

3. **S2SQL 不寫 `agg`。**
   聚合只存在 `bi_metric.agg`。LLM 若寫出 `SUM(gmv)` 這類函數呼叫，文法直接失敗，不覆蓋、不重試。
   `bi_metric.agg = COUNT_DISTINCT` 由 renderer 翻譯成 `COUNT(DISTINCT expr)`。
   `COUNT_DISTINCT(x)` 不是合法 SQL，不會出現在物理 SQL 裡。

**硬性禁止**：JOIN、子查詢、`WITH`、多語句、視窗函數、`SELECT *`、任何未被候選集合涵蓋的識別字。

> **所有 `biz_name` 必須是合法的 PostgreSQL 識別字**（ASCII、下划線開頭）。中文顯示名走 `bi_*.name`
> 與 `alias`，永遠不進 S2SQL。這也讓 S2SQL 可被 `pg_query_go` 直接解析，無需引號轉義處理。

**`@time_token` 對照表**（`time_scope.go` 持有，MVP 的完整集合）：

| Token | 意義 | 渲染成的區間（PostgreSQL） |
|---|---|---|
| `@today` | 今天 | `>= current_date AND < current_date + INTERVAL '1 day'` |
| `@yesterday` | 昨天 | `>= current_date - INTERVAL '1 day' AND < current_date` |
| `@last_7_days` | 近 7 天 | `>= current_date - INTERVAL '7 days' AND < current_date + INTERVAL '1 day'` |
| `@last_30_days` | 近 30 天 | `>= current_date - INTERVAL '30 days' AND < current_date + INTERVAL '1 day'` |
| `@last_week` | 上週（自然週） | `>= date_trunc('week', current_date) - INTERVAL '1 week' AND < date_trunc('week', current_date)` |
| `@last_month` | 上月（自然月） | `>= date_trunc('month', current_date) - INTERVAL '1 month' AND < date_trunc('month', current_date)` |
| `@last_quarter` | 上季 | `>= date_trunc('quarter', current_date) - INTERVAL '3 months' AND < date_trunc('quarter', current_date)` |
| `@last_year` | 去年 | `>= date_trunc('year', current_date) - INTERVAL '1 year' AND < date_trunc('year', current_date)` |
| `@ytd` | 今年至今 | `>= date_trunc('year', current_date) AND < current_date + INTERVAL '1 day'` |
| `@mtd` | 本月至今 | `>= date_trunc('month', current_date) AND < current_date + INTERVAL '1 day'` |

- 時間邊界一律用上表的 `current_date` / `date_trunc`，在資料庫端計算，不用應用程式時鐘，也不用 `now() - INTERVAL`。
  資料庫的時區設定決定結果。
- 使用者明確給出絕對日期（「2024 年 3 月」）時，LLM 直接寫字面值（`'2024-03-01'`）。這是時間維上的事實，不進 `value_map`。
- LLM 若寫了不存在的 token（例如 `@last_fortnight`）→ `status=clarify`，說明不支援這個時間表述。**不猜測，也不刪掉該條件。**

**衍生指標的表達式語法**（`bi_metric.expr` 在 `define_type = METRIC` 時）：

```
expr  ::= <SQL expression referencing other metrics by biz_name>
例：    gmv - refund_amount
       gmv / order_count
```

- **子指標的取得方式**：把 expr 包成 `SELECT <expr>` 交給 `pg_query_go` 解析，
  取 AST 中所有 `ColumnRef` 的欄位名 = 子指標的 `biz_name` 清單。
  這與 SuperSonic 用 JSqlParser 抽欄位的做法同構，但不需要自製文法。
- **循環檢測**：建模時對「metric → 子 metric」圖做 DFS，發現回邊即拒絕（與 SuperSonic 的 `visitedMetric` 同義，
  但在建模特階段就擋掉，不留到執行期）。
- **渲染時的展開順序**（唯一規則，沒有 `FIELD`）：
  - `MEASURE` → `agg(expr)`。`expr` 不得自帶聚合。
  - `METRIC` → 把 expr 裡每個子 metric 的 `biz_name` 換成該子 metric 的展開結果，外層**不再**套 `agg`。
  - 展開結束後，收集這次查詢實際用到的每個 MEASURE 的 `filter_sql`（空白與 NULL 都視為空）：
    - 全部相同且非空：`AND (<filter_sql>)` **一次**。欄位加上該 dataset 的表別名。
    - 全部為空：不加。
    - 有任何兩條不同，包括一條有口徑、一條沒有：`status=clarify`，說明哪些指標的口徑不一樣。不渲染、不執行。
  - 最終 SELECT 項就是這次展開的結果。禁止再寫 `agg(Expand(metric))`。
  - 按聚合分開的 `FILTER (WHERE …)` 是二期。MVP 不輸出這個語法，以免一條口徑套到另一條指標上。

**為什麼這是抗幻覺的關鍵**：
1. 語法受限 → 解析結果**要嘛完全合法、要嘛直接失敗**，不存在「半懂」的 SQL。
2. JOIN 不在文法內 → chatbi 的 walker 看到 `FromClause` 或 `JoinExpr` 就判文法失敗。
   **不是** `ValidateSQL` 在擋：`validateFromItem` 接受 `JoinExpr`。
   被拒絕的 JOIN 不會進入物理 SQL。
3. 欄位必須是候選集合的 `biz_name` → 幻覺欄位在解析後立刻被識別，不會流到物理層。
4. 文法方言中立 → 未來支援 MySQL 時 S2SQL 解析器不用改。

**實作**：S2SQL 與物理 SQL 用不同的門。

1. **S2SQL 文法門在 chatbi 裡，不呼叫 `ValidateSQL`。**
   `validateSelectStmt` 要求至少一張表（`no valid table found in query`），沒有開關。
   無 `FROM` 的合法 S2SQL 會被它全部拒絕。`ValidateSQL` 也不拒絕 JOIN。
   chatbi 自己 `pg_query.Parse`，未知節點一律失敗：`FROM`、`JoinExpr`、子查詢、`WITH`、窗口、`SELECT *`、函數呼叫、算術、未列出的運算子。
   走訪出 `selectItems / whereConditions / groupBy / having / orderBy / limit`，組成 `SemanticPlan`。

2. **`ValidateSQL` 只跑在 renderer 產出的物理 SQL 上**（§5.4）。
   `SQLParseResult` 不暴露 AST，也不夠組成 Plan。`parsePostgreSQL` 是 `internal/utils` 的 package-private。
   chatbi 直接 import `github.com/pganalyze/pg_query_go/v6`（已是 `go.mod` 的直接依賴）。
   **不修改 `internal/utils`。**

   **不做 AST 就地改寫**——流程是「**解析 → Plan → 依語義層重新渲染**」。renderer 只認得 Plan，不輸出 LLM 原文。

### 3.1 機制一：表名 / 欄位映射錯誤

**SuperSonic 怎麼做**：
- `SchemaMapper` 三路並行（`EmbeddingMapper` 向量、`KeywordMapper` 詞典、`TermDescMapper` 術語二階展開）先做召回。
- `SchemaCorrector.correctFieldName` 依 `fieldNameMap`（name+alias → 真實名）把幻覺欄位名改回來。
- `SchemaCorrector.removeUnmappedFilterValue` 丟棄沒有對應 linking value 的 `dim = 'literal'` 條件。
- 最後一道鐵門在 `SqlQueryParser.allFieldMatched`：S2SQL 裡任何欄位若不在 ontology 的 metrics/dimensions 集合內，
  直接 `QueryState.INVALID`（"Querying columns[...] not matched with semantic fields[...]"）。

**我們的實現（Go / pg_query_go）**：

```
① 召回層（S1）
   ├─ 詞典命中：metric/dimension 的 biz_name、name、alias 陣列
   ├─ 向量檢索：bi_element_embedding (halfvec, cosine, HNSW)
   └─ 關鍵詞檢索：BM25 `content ||| ?`
   → 歸一化 RRF（分數除以理論最大值，與 knowledgebase_search_fusion.go 相同；k 預設 60，權重 0.7/0.3）。
     fuseWithRRF 是 package-private，chatbi 自帶一份約 30 行的融合函式。
   → 詞典精確命中（biz_name / name / alias 正規化後全等）不看分數。
   → 否則 top-1 歸一化分 < 0.35 → status=clarify，不生成 SQL。0.35 寫進契約測試。
   → 候選若跨過一個以上 dataset → status=clarify（「你說的 created_at 是訂單還是支付？」）。
   → 候選集合 C = {metrics: M[], dimensions: D[], dataset: 恰好一個 ds}

② 生成層（S2）
   prompt 只給 C 裡的元素。LLM 只呼叫一次。失敗就澄清，不把錯誤訊息送回去重試（重試是二期）。

③ 校驗層（S3）
   C1 欄位白名單：
       Select / Where / GroupBy / Having / OrderBy 的名字必須 ∈ (M.biz_name ∪ D.biz_name)
       不在 → 正規化（空白、大小寫、全半形）後精確命中 alias 才替換
       仍不符 → status=clarify，列出最接近的候選。不刪 WHERE，不從 SELECT 拿掉維度。
       Levenshtein 是二期。

   C2 值域：
       value_map 為 {} → 字面值原樣下推（高基數字段不必建字典）
       value_map 非空 → 值必須命中鍵（含陣列裡的別名），命中後改寫成物理值
       未命中 → 整句 status=clarify，不刪該條件
       OR 的任一枝失敗 → 整段條件失敗，不留下另一枝
       例外：時間維的絕對日期，以及 '@' 開頭的 token，不走 value_map

   C3 / C4 / C5 / C6 見 §3.3
```

**關鍵差異**：SuperSonic 的 `SchemaCorrector` 是在 JSqlParser AST 上做字串替換與刪除；
我們改成「**候選集合 + 結構化 Plan + 重新渲染**」，所有修正發生在 Plan 層，**不存在半改壞的 SQL**。

### 3.2 機制二：多表 JOIN 幻覺

**SuperSonic 怎麼做**：
- `s2_model_rela` 宣告式定義模型關係。
- `SqlBuilder` 把關係建成 JGraphT `DefaultUndirectedGraph`，用 `DijkstraShortestPath` 找涵蓋所有被查詢模型的最短路徑，
  缺 intermediate model 就自動補上，再渲染成 Calcite `TableView` 的 JOIN。
- 也就是說：**JOIN 從來不是 LLM 產生的**。

**MVP 的實現**：

```
① chatbi parser 看到 FromClause 或 JoinExpr → 文法失敗。ValidateSQL 不負責這件事。
② 候選只屬於一個 dataset → FROM 該 dataset 的 table_name，search_path 只設這一個 schema。
③ 候選跨過一個以上 dataset → status=clarify，不讀 bi_relation，不生成 JOIN。
④ 使用者傳入的 dataset_id 只用來縮小召回。
```

`biz_name` 在 `(tenant_id, dataset_id)` 內唯一，同一個 `created_at` 可以出現在兩張模型上。召回撞名就澄清。

**二期才做 JOIN。** 到那時用有向邊，主表是指標所在的 dataset；多條路徑就澄清，不走無權 BFS，也不把多跳一律改成 `left join`（那會在沒有定義主表時翻轉行數）。一對多放大指標的問題也留到二期，和基數一起定。

### 3.3 機制三：口徑計算錯誤（同比 / 環比 / 指標公式）

這是最容易出錯、也最傷信任的一類錯誤（數字算出來了，但算法是錯的）。

**SuperSonic 怎麼做**：
- `MetricType.ATOMIC / DERIVED` + `MetricDefineByMeasureParams / ByFieldParams / ByMetricParams` 三種定義形態。
- `MetricType.isDerived()` 在執行期判斷是否為派生指標。
- `MetricExpressionParser` 在翻譯期**遞迴展開**派生指標的 `expr`（用 `visitedMetric` 防循環）。
- `MetricRatioParser` 為同比/環比生成對時間位移後的 self-join；`RatioOverType` 枚舉 8 種對比粒度。
- `MetricCheckUtils` 在**建模期**就校驗：`FIELD` 型指標必須含聚合函數、`METRIC` 型指標必須不含聚合函數。
- `AggCorrector` 在 LLM 漏寫聚合時補上 `defaultAgg`。

**我們的實現**：

```
① 建模期校驗（寫入時擋，不靠問數 runtime）
   - define_type 只允許 MEASURE | METRIC
   - MEASURE：expr 不得含聚合函數；filter_sql 若有，包成
     SELECT 1 WHERE <filter_sql> 用 pg_query 解析，
     禁止子查詢、多語句、JOIN，函數必須落在 §5.4 白名單
   - METRIC：expr 不得含聚合函數；引用的 biz_name 必須存在且屬同一 dataset
   - metric → 子 metric 做 DFS，有回邊就拒絕
   - 問句含同比/環比時不讀 ratio_* 欄位（MVP 不渲染）

② 生成層（S2）：S2SQL 只寫 biz_name。出現函數呼叫或算術運算子 → 文法失敗。
   LLM 只呼叫一次。

③ 校驗層（S3）
   C3：S2SQL 裡不該有 agg。有就文法失敗，不用語義層覆蓋 LLM 的函數名。
   C4：SELECT 裡的維度若不在 GROUP BY，補進去。
   C5：@token 只按 §3.0 的表換算。沒有時間條件時，用 dataset.default_time_range，
       同樣渲染成 current_date / date_trunc，並在 warnings 寫明注入了預設區間。
   C6：METRIC 的 expr 原文不得含聚合。展開後子 MEASURE 自己的 agg 可以出現，不得再套一層。

④ 渲染層（S4）：見 §3.0 的展開順序。展開後比對每個 MEASURE 的 filter_sql。
   全部相同才把那一條 AND 進 WHERE 一次；否則 status=clarify，不執行。
   一條有口徑、一條沒有，也算不同。按聚合的 FILTER (WHERE …) 不做。
```

**⑤ 同比/環比不在 MVP。** 問到「同比」「環比」「年增」就 `status=clarify`，說明本期只回答本期數字。
`ratio_*` 欄位留在表上，執行期不讀。

二期若要做，不用稠密序列上的 `LAG(n)`（缺月會悄悄對錯月份），也不用 CTE：`ValidateSQL` 在任何選項之前拒絕 `WITH`。要先有連續時間軸，再談算法。物理 SQL 若含 `lag`，白名單要另加，`WithDefaultSafeFunctions()` 不含它。

### 3.4 從 LLM 輸出到物理 SQL 的完整範例

使用者問：**「上個月華北區各渠道的 GMV」**

**S1 召回** → 候選都屬於 dataset `orders`：`gmv`（MEASURE）、`region`、`channel`、`created_at`。

**S2 LLM 輸出 S2SQL-Lite**（沒有 `FROM`，沒有聚合函數，時間用 `@` token）：

```sql
SELECT region, channel, gmv
WHERE region = '華北' AND created_at = '@last_month'
GROUP BY region, channel
ORDER BY gmv DESC
LIMIT 10
```

**S3 校驗**：

| 檢查 | 結果 |
|---|---|
| C1 欄位白名單 | `region` / `channel` / `gmv` / `created_at` 都在候選集合 → 通過 |
| C2 值域 | `region.value_map` 非空，`"華北"` 命中 → 物理值 `north` |
| C3 | S2SQL 沒有聚合函數 → 通過 |
| C4 GROUP BY | `region, channel` 已在 GROUP BY → 通過 |
| C5 時間 | `@last_month` 用 §3.0 的自然月式子 |

**S4 渲染**（`gmv`：`define_type=MEASURE, agg=SUM, expr=amount, filter_sql=status = 'PAID'`；`region.expr=region_code`）：

```sql
SELECT o.region_code AS region,
       o.channel     AS channel,
       SUM(o.amount) AS gmv
FROM orders o
WHERE o.region_code = 'north'
  AND o.created_at >= date_trunc('month', current_date) - INTERVAL '1 month'
  AND o.created_at <  date_trunc('month', current_date)
  AND (o.status = 'PAID')
GROUP BY o.region_code, o.channel
ORDER BY gmv DESC
LIMIT 10
```

> `FROM orders` 由 renderer 補上。日期是 §3.0 表裡 `@last_month` 的那一行，不是 `now() - INTERVAL '1 month'`。
> 這條查詢展開後只有一個 MEASURE，`filter_sql` 只有 `status = 'PAID'`，所以可以 `AND` 一次。
> 若同時選了口徑不同的另一個 MEASURE（或一個有口徑、一個沒有），整句澄清，不會把 `PAID` 套到那個指標上。

**S5 Guard**：單條 SELECT、無 CTE、無 schema 限定名、函數在白名單、表 `orders` 在白名單、`LIMIT 10` ≤ `row_limit`、連線 `read_only` + `statement_timeout`、`search_path` 只有這個 dataset 的 schema。
**S6 圖表**：分組是 region 與 channel 兩個分類維，時間只在 WHERE → `table`。

### 3.5 抗幻覺總覽

| 幻覺類型 | SuperSonic 的防線 | 我們的防線 | 強度 |
|---|---|---|---|
| 表名不存在 | `allFieldMatched` 於翻譯期擋下 | S2SQL-Lite 文法 + S3 C1 | 相若，但我們擋得更早（生成前就限制可見元素） |
| 欄位名不存在 | `SchemaCorrector.correctFieldName` 改寫 | S3 C1：精確 alias，否則澄清 | 相若 |
| 篩選值是幻覺的 | `removeUnmappedFilterValue` 丟棄條件 | S3 C2：空字典原樣下推；有字典未命中則整句澄清 | 我們不刪條件，避免把結果放大 |
| 多表 JOIN 幻覺 | JOIN 由 `s2_model_rela` + Dijkstra 生成 | 文法拒絕 JOIN；MVP 不生成 JOIN，跨 dataset 就澄清 | 問句被拒絕，不會算出另一套 JOIN |
| 聚合方式錯 | `AggCorrector` 補 `defaultAgg` | S2SQL 不寫 agg；渲染只讀 `bi_metric.agg` | 相若 |
| 派生指標公式錯 | `MetricExpressionParser` 遞迴展開 + `MetricCheckUtils` | 同一條展開規則 + 建模期環檢測 | 相若 |
| 同比/環比算法錯 | `MetricRatioParser`（S2SQL 路徑不支援） | MVP 不計算，直接澄清 | 本期沒有這條數字 |
| 自我一致性 / 幻覺式 SQL | `LLMSqlCorrector`（預設關閉） | 不採用 | — |

---

## 4. 必須捨棄的過度設計（避坑清單）

> 原則：**只保留「能直接降低幻覺率或直接影響正確性」的機制**。
> 凡是「在企業多租戶、多資料源、多人協作、多引擎場景下才有意義」的設計，MVP 一律砍掉。

### 4.1 從 SuperSonic 砍掉的

| # | SuperSonic 的重型設計 | 具體類 / 表 | 為什麼砍 | MVP 替代方案 |
|---|---|---|---|---|
| 1 | 主題域樹狀權限 | `s2_domain.parent_id`, `admin`, `admin_org`, `viewer`, `view_org` | 企業多部門組織架構；作品集規模不需要 | `bi_dataset.domain` 扁平字串 + WeKnora 既有的 `tenant_id` + 4 級 RBAC |
| 2 | 資料集聚合層 | `s2_data_set`, `DataSetDetail`, `DataSetModelConfig`, `query_config` | 「多模型 + 每模型子集 + 每資料集權限」三重設定，是設定負擔而非能力 | 一個 dataset = 一個模型；MVP 不跨模型查詢 |
| 3 | 查詢引擎最佳化全家桶 | Calcite 1.38（`SqlBuilder` / `TableView` / `Validator`）、`DbDialectOptimizer` | 為多引擎 SQL 方言最佳化而存在；我們只做 PostgreSQL | 自寫受限 renderer（約 200 行）+ `pg_query_go` 解析 |
| 4 | 10 種資料庫引擎適配 | `MySQL/PostgreSQL/ClickHouse/Doris-StarRocks/Presto/Trino/DuckDB/H2/Hanadb/Kyuubi/Oracle` 的 `DbAdaptor` | 每個引擎一套 `EngineSql` 方言類 | `Dialect` 介面，MVP 只有 `PostgresDialect` |
| 5 | 圖演算法求 JOIN 路徑 | JGraphT `DefaultUndirectedGraph` + `DijkstraShortestPath` + `probeRelatedModels` | MVP 不做跨模型查詢；無權 BFS 也定不了主表和方向 | 跨 dataset 澄清。二期再做有向 JOIN |
| 6 | 雙 SQL AST 引擎 | JSqlParser 4.9（`PlainSelect` / `Function` / `SqlAddHelper` / `SqlRemoveHelper` / `SqlReplaceHelper`…） | SuperSonic 最大的複雜度來源；它對 AST 做大量字串級 surgery | `pg_query_go` 單一 AST 引擎；**解析成 Plan 後重新渲染**，不做 AST 就地改寫 |
| 7 | 中文詞典自建 | HanLP `MultiCustomDictionary` / `DynamicCustomDictionary` / `DoubleArrayTrie` / `SearchService`（前綴+後綴搜尋）/ 拼音字典 | 自建分詞器成本高，且要維護詞典同步排程（`s2_dictionary_conf` / `s2_dictionary_task`） | 沿用 WeKnora 既有檢索：embedding + ParadeDB BM25（`chinese_lindera`）+ 加權 RRF；別名走 SQL 精確比對 |
| 8 | 多模式 schema 映射 | `MapModeEnum.STRICT / MODERATE / LOOSE / ALL` × 6 個 Mapper（`EmbeddingMapper`/`KeywordMapper`/`QueryFilterMapper`/`PartitionTimeMapper`/`TermDescMapper`/`AllFieldMapper`）× 閾值微調（`s2.mapper.*.threshold`） | 四段式降級策略讓行為難以預測、除錯成本高 | 單一路徑混合召回 + 單一門檻；低信心時回問澄清 |
| 9 | 多解析器並軌 | `NL2SQLParser` 同時跑 rule-based（`RuleSqlParser`）與 LLM（`LLMSqlParser`），各產多個候選，再依相似度排序取 top-3 | 候選並行 → 評估困難、成本翻倍 | 單一 LLM 產生 + 規則校驗；失敗才回問澄清 |
| 10 | LLM 自我糾錯 / 自我一致性 | `LLMSqlCorrector`（S2SQL 二輪糾錯）、`LLMPhysicalSqlCorrector`（物理 SQL 效能優化）、`SqlGenType.ONE_PASS_SELF_CONSISTENCY` | 額外 LLM 呼叫、延遲翻倍；且 SuperSonic 自己預設全關 | LLM 只呼叫一次。文法失敗就澄清。帶錯誤重試是二期 |
| 11 | 多輪 query rewrite | `rewriteMultiTurn` / ChatApp key `REWRITE_MULTI_TURN`（預設關閉） | 多輪改寫容易偏離原意 | 直接把對話歷史摘要併入 prompt |
| 12 | Chat Memory / few-shot 召回 | `s2_chat_memory`, `ExemplarServiceImpl.recallExemplars`（向量召回歷史 S2SQL） | 需要持續累積與標註成本 | 固定 2~3 個靜態 few-shot 範例寫在 prompt 裡；若要動態化，二期可把範例建成 WeKnora 既有 knowledge base 走混合檢索 |
| 13 | 敏感資料分級 / 行列權限 | `sensitiveLevel`, `s2_query_rule`（ADD_DATE/ADD_SELECT 規則引擎）, `is_open`, `status` 多處 | 企業合規需求 | 只保留唯讀連線 + 行數上限 + 單語句限制（已足夠擋下大部分事故） |
| 14 | 標籤 / 查詢統計 / Canvas | `s2_tag`, `s2_tag_object`, `s2_query_stat_info`, `s2_canvas` | 營運管理功能，非問數核心 | 不做 |
| 15 | 敏感度與 drill-down 全套 | `drillDownDimensions`, `relateDimensions` 的完整下鑽 | 複雜度遠大於收益 | `relate_dimensions` 保留為欄位，但不下鑽 UI |
| 16 | 多語意層生命週期 | `parsedS2SQL` / `correctedS2SQL` / `querySQL` / `correctedQuerySQL` 四份並存 | SuperSonic 為除錯保留；我們保留 `s2sql` + `sql` 兩份即可 | 兩份 + warnings 陣列 |
| 17 | `ModelSourceType` 三型 | `FULL / PARTITION / ZIPPER`（拉鏈表） | 拉鏈表建模是數倉主題 | 只支援 `FULL` |
| 18 | SPI 外掛體系 | `META-INF/spring.factories` 註冊的 Parser/Mapper/Corrector/Executor | 企業級可插拔；MVP 一個實作就夠 | Go 介面 + slice，程式碼內註冊 |

### 4.2 從 WeKnora 自身要避免的重蹈覆轍

| # | 陷阱 | 說明 | 我們的做法 |
|---|---|---|---|
| 1 | 另建一套向量檢索 | WeKnora 已有 `internal/application/repository/retriever/postgres`（pgvector + ParadeDB BM25 + 加權 RRF + rerank） | **部分重用**：既有 `pgRepository.VectorRetrieve` / `KeywordsRetrieve` 的 SQL 是寫死查 `embeddings` 表並以 `knowledge_base_id` / `knowledge_id` 過濾，**不能直接套用到 `bi_element_embedding`**（欄位與過濾條件不同）。實際做法：沿用其**寫法與參數慣例**（`content \|\|\| ?` 的 BM25 運算子、`dimension = $N` 過濾、`pgvector.NewHalfVector`），在 chatbi 套件內寫一支 ~80 行的專用檢索；RRF 權重沿用 `types.RetrievalConfig`。**不要**為了共用而把 `embeddings` 表的 schema 擴成兩種用途。 |
| 2 | 硬編表名/索引名的共用 helper | `ensureHNSWIndex` 把 `embeddings_embedding_idx_%d`、`'embeddings'::regclass`、advisory lock key 都寫死 | BI 需要自己的索引名與 lock key。**不要**為了共用而改動既有 helper（會影響所有 KB 的索引管理）——在 chatbi 內寫一份 40 行的版本 |
| 3 | 另建一套 LLM 呼叫層 | WeKnora 已有 `internal/models/chat`（31 家供應商、OpenAI 相容協定、stream、retry、prompt cache） | **重用** `chat.Chat` 介面，只寫 prompt 與解析；模型選擇見 §5.7 |
| 4 | 另建一套串流機制 | WeKnora 已有 SSE + `internal/stream`（記憶體/Redis）+ `internal/event` | **重用**；BI 結果以 `ToolResult.Data` 結構化 payload 回傳，不自訂協定 |
| 5 | 另建一套租戶隔離 | `tenant_id` + `internal/application/access` + `internal/middleware/rbac.go` 已就緒 | 所有 `bi_*` 表一律帶 `tenant_id`；查詢走既有 access policy |
| 6 | 繞過 API Key 能力宣告 | `internal/router/rbac.go` 的 `assertAPIKeyPoliciesMatchRoutes` 會在啟動時 **panic**（宣告指向不存在的 route） | BI 路由直接註冊在原始 group 上（對 API Key 預設拒絕），不宣告 policy → 沒有 panic 風險（見 §5.3） |
| 7 | 自造前端圖表庫 | WeKnora 前端目前**沒有任何圖表庫**（`package.json` 無 echarts / d3 / chart.js） | MVP 加 `echarts`，畫 §1.1 的 line / bar / KPI。兩個分類維用表格，不另做分組柱 |
| 8 | 前端重複造元件 | 已有 `tool-results/DatabaseQuery.vue`（表格渲染）、`ToolResultRenderer.vue`（displayType 分派） | 新增 `BiQueryResult.vue` 走既有 `displayType` 分派機制，不改既有元件結構 |
| 9 | 前端 i18n 漏 key | 專案有 `pnpm check-i18n` / `scan-i18n-gaps` | 新元件文案同步補 `src/i18n` 語系檔 |
| 10 | SQL 直通無防護 | `database_query` 工具靠「表名白名單 + 租戶注入」 | **重用** `internal/utils/inject.go` 的 `ValidateSQL`（選項化），BI 只補連線層的唯讀交易 / `statement_timeout` / `row_limit` |
| 11 | 連線憑證明文 | — | `bi_datasource.password_encrypted` 走 `utils.EncryptAESGCM(pw, utils.GetAESKey())`，與 `credential_vault_items` 同一套 |
| 12 | 只在一套遷移目錄加表 | WeKnora 有 `versioned/` / `sqlite/` / `paradedb/` / `mysql/` 四套 | BI **用自己的 `migrations/bi/` 與獨立版本表**；`versioned/` 一個檔案都不碰（見 §6.2）——否則上游新增同編號的遷移會讓**整個 WeKnora 無法部署** |
| 13 | 新增 tool 卻漏接周邊 | `AvailableToolDefinitions` 與能力表、前端勾選框必須同步 | **BI 不進 `AvailableToolDefinitions`**。仍要改 `tool_policy.go` 與 `model_output.go`，否則模型看不到行。清單見 §5.2 |
| 14 | 在共享檔案裡累積太多改動 | 上游每次更新都要 merge，越改越多越容易壞 | 必要共享檔是 §0.3 的 6 個；顯示名兩處可降級。每個改動點加錨點註解（§6.6） |

### 4.3 明確的 Non-Goals（MVP 不做）

- 儀表板 / 看板（Dashboard builder）
- 排程報表 / 訂閱推送
- 跨租戶共用語義模型
- 指標異常檢測 / 預測
- 細粒度列級權限、資料遮蔽
- **SQLite（Lite）模式**：BI 模組在 Lite 下優雅停用（不註冊工具、路由回 501），其餘功能正常（見 §5.8）
- **MySQL / ClickHouse 實際查詢**：僅保留 `bi_datasource.dialect` 欄位
- **同比/環比**：MVP 遇到就澄清。二期再做，且不用缺月會對錯的稠密 `LAG`，也不用 CTE（`ValidateSQL` 無條件拒絕 `WITH`）
- **`sql_query` 模型**：MVP 只有 `table_query`。邏輯表在客戶庫建視圖
- **跨 dataset JOIN / BFS**：表留著，執行期不讀
- **Levenshtein 改欄位名**、從 `DISTINCT` 自動建議 `value_map`：二期
- **語義層管理頁**：「索引」是 `POST /datasets/:id/reindex`，沒有頁面
- **LIMIT 超過 `row_limit` 時截斷**：MVP 直接拒絕；截斷是二期
- **按聚合的 `FILTER (WHERE …)`**：MVP 只在全部 MEASURE 的 `filter_sql` 相同時，把那一條 `AND` 進外層 WHERE；口徑不同就澄清（§3.0）
- **下鑽（drill-down）**：`bi_metric.relate_dimensions` 只存資料，不做下鑽互動

---

## 5. 落地到 WeKnora 的工程細節

### 5.1 套件結構

```
internal/application/service/chatbi/
├── service.go          # ChatBIService：對外 Facade，Tool 與 REST 共用
├── recall.go           # S1 Schema Recall（詞典 + 向量 + BM25 + RRF）
├── prompt.go           # S2 Schema 卡片與 prompt 組裝
├── parse.go            # S2 S2SQL-Lite → SemanticPlan（chatbi 自己的文法門，不呼叫 ValidateSQL）
├── correct.go          # S3 六項校驗 C1~C6
├── plan.go             # SemanticPlan 結構定義
├── time_scope.go       # '@' 時間 token → §3.0 的 current_date / date_trunc 區間
├── render.go           # S4 Plan → 物理 SQL（MEASURE / METRIC 展開；不含同比）
├── dialect.go          # Dialect 介面 + PostgresDialect（其他 stub）
├── execute.go          # S5 Guard + 執行（pgx pool；ValidateSQL 只跑在這裡）
├── chart.go            # S6 圖表推薦規則
├── join.go             # 二期。MVP 不編譯進問數路徑
├── validate.go         # 建模期校驗（expr 與 filter_sql）
└── migrate.go          # BI 自己的遷移 runner（獨立目錄 + 獨立版本表，見 §6.2）

internal/chatbi/contract_test.go   # 整合契約測試（升級安全的核心，見 §6.4）
internal/agent/tools/bi_query.go   # Agent Tool 封裝
internal/router/routes_bi.go       # 語義層 CRUD REST
internal/handler/bi/               # handler
```

### 5.2 Agent Tool 契約

```
name:        bi_query
description: 查詢語義層定義的業務資料（指標/維度），回傳表格與圖表建議。
             當使用者問的是數據（銷售額、GMV、留存、排行、趨勢）時使用此工具。
             同比/環比本期不計算：工具會回 status=clarify，此時必須向使用者說明，不得編造漲幅。
             本工具會自行完成語義召回 → SQL 生成 → 校驗 → 執行，不要自行撰寫 SQL。
parameters:  {
  "type": "object",
  "properties": {
    "question":  { "type": "string", "description": "使用者的完整問題（原文）" },
    "dataset_id": { "type": "string", "description": "可選：使用者已指定的語義模型 id" },
    "filters":   { "type": "object", "description": "可選：使用者明確指定但未寫在問題中的篩選條件" }
  },
  "required": ["question"]
}
```

回傳：

```go
ToolResult{
    Success: true,
    Output:  "GMV 依地區與渠道分組，2025-11 期間，共 12 組，合計 4,231,880 元。",
    Data: map[string]any{
        "display_type": "bi_query",   // 前端 displayType 分派依據（見 §5.5）
        "status":    "ok",              // ok | clarify
        "s2sql":     "SELECT region, channel, gmv WHERE region = '華北' AND created_at = '@last_month' GROUP BY region, channel",
        "sql":       "SELECT o.region_code AS region, ... LIMIT 10",
        "columns":   []string{"region", "channel", "gmv"},
        "rows":      [][]any{{"north", "app", 1820000}, ...},
        "chart":     map[string]any{"type": "table"},
        "warnings":  []string{},
        "elapsed_ms": 412,
    },
}
```

`Output` 是給人讀的摘要。`Data.rows` 給卡片。模型看到的行不靠這段 `Output`：
`tool_policy.go` 設 `sourceOutput: true`，`model_output.go` 為 `display_type == "bi_query"` 增加分支，把 `columns` 與 `rows` 編成模型文本。
`ModelOutput` 的 default 只回 `Output`，所以這兩個檔案都要改。物理 SQL 不放進模型文本。

`status=clarify` 時 `Success` 仍為 true，`Output` 是要問使用者的那句話，`candidates` 列出可選項。
Agent 必須把這句話問出去（客戶端能渲染提問卡時走已有的 `ask_user`），不得在沒有行的情況下寫出數字。

**註冊點（WeKnora 既有機制）**：

BI 採**平台級工具**（`search_memory` / `web_search` 的先例）的註冊方式——
**不進 `AvailableToolDefinitions`**、**不進 `DefaultAllowedTools`**，
而是由執行期條件注入。理由與取捨見 §6.3（這是降低升級風險的關鍵決策）。

| # | 檔案 | 類別 | 需要做的事 | 漏掉的後果 |
|---|---|---|---|---|
| 1 | `internal/agent/tools/definitions.go` | 共享 | 常數 `ToolBIQuery`，並加入 `SwitchManagedTools()` | 編譯失敗，或編輯器無法解釋這條 allowlist |
| 2 | `internal/agent/tools/bi_query.go`（新增） | 我們的 | `NewBIQueryTool(...)`，實作 `types.Tool` | — |
| 3 | `internal/application/service/agent_service.go` | 共享 | `withoutString` + 條件式 `append` + `case` | 工具永遠不被註冊 |
| 4 | `internal/container/container.go` | 共享 | `Provide` handler 與 `ChatBIService` | dig 注入不起來 |
| 5 | `internal/modelcontext/tool_policy.go` | 共享 | `"bi_query": {sourceOutput: true}` | 不會進入 `ModelOutput` |
| 6 | `internal/modelcontext/model_output.go` | 共享 | `case "bi_query":` 輸出 columns/rows | 模型只看到摘要 |

**條件式注入的寫法**（對照 `search_memory` 的既有寫法）：

```go
// BI 問數是平台能力：只要該租戶有語義模型就可用，不需要再讓使用者勾一次。
// 先移除再依條件加回，讓過期的 allowlist 無法讓它活過開關被關掉的狀態。
allowedTools = withoutString(allowedTools, tools.ToolBIQuery)
if s.chatBIService != nil && s.chatBIService.Available(ctx) {
    allowedTools = append(allowedTools, tools.ToolBIQuery)
} else {
    logger.Infof(ctx, "bi_query not registered: no semantic model is available for this tenant")
}
```

`Available(ctx)` 的判斷條件：`CHATBI_ENABLED` 環境變數為真 **且** 該租戶至少有一個 `status='active'` 的 `bi_dataset`。
**沒有語義模型就不註冊**——這比「註冊了但執行時回錯誤」好，
因為後者會讓模型反覆嘗試一個必然失敗的工具，浪費 token。

**刻意不碰的地方（都是升級風險點，見 §6.3）**：

| 不碰 | 為什麼可以 |
|---|---|
| （已改為必改）`tool_policy.go` 與 `model_output.go` | 不進 `AvailableToolDefinitions` 時，那個測試不會因為缺 policy 而失敗，這只是 `go test` 的範圍，不是 `go build`。模型要看到行，這兩處仍然要改 |
| `internal/agent/tools/capabilities.go` + 前端 `tool-capabilities.ts` | 這兩個檔案「必須同步」，最容易漂移；BI 不需要 KB 能力分類 |
| `frontend/src/views/agent/AgentEditorModal.vue` | 平台級工具沒有 agent 勾選框 |
| `frontend/src/views/chat/components/AgentStreamDisplay.vue` 的 `agentStream.tools.*` | 缺 label 會顯示原始 tool 名（可接受的降級） |
| `internal/agent/act.go` 的 `toolDisplayNames` | `formatToolHint` 有 fallback（`displayName = name`），缺了只顯示 `bi_query` 原文，**不會壞** |
| `internal/agent/grounding_prompt.go` | BI 工具的 `description` 本身已說明用途，不必列進「knowledge tools」提示（那個提示是給檢索類工具的） |

### 5.3 REST 路由（語義層管理）

WeKnora 的路由守衛機制：`internal/router/rbac.go` 的 `rbacGuards` 提供兩組東西——
**角色守衛**（`Viewer()` / `Contributor()` / `Admin()` / `SystemAdmin()` / `OwnedXxxOrAdmin()`）與
**API Key 能力宣告**（`apiKeyGroup(grp, policy)` / `apiKeyChat(...)` 等）。
`assertAPIKeyPoliciesMatchRoutes(engine)` 在啟動時比對「已宣告的 policy」與「實際註冊的 route」，
**宣告了但 route 不存在 → 啟動 panic**。

```go
// internal/router/routes_bi.go
//
// 語義層管理是後台設定功能，不開放給 API Key：
// 依 rbac.go 的說明，未用 apiKeyGroup 包裝的 route 對 API Key 主體是 default-deny，
// 因此直接註冊在原始 *gin.RouterGroup 上即可，不需宣告 policy（也就沒有「宣告了但 route 不存在」的 panic 風險）。
//
// 依既有慣例（參照 internal/handler/session + internal/router/routes_chat.go）：
//   - handler 放在子套件 internal/handler/bi，型別為 bi.Handler
//   - 由 internal/container/container.go 以 dig 提供：must(container.Provide(bi.NewHandler))
//   - router.go 從 dig 取得後呼叫 RegisterBIRoutes(v1, handler, rbacGuards)
func RegisterBIRoutes(v1 *gin.RouterGroup, h *bi.Handler, g *rbacGuards) {
    bi := v1.Group("/bi")
    {
        bi.GET ("/datasources", g.Admin(), h.ListDatasources)
        bi.POST("/datasources", g.Admin(), h.CreateDatasource)
        bi.PUT ("/datasources/:id", g.Admin(), h.UpdateDatasource)
        bi.DELETE("/datasources/:id", g.Admin(), h.DeleteDatasource)
        bi.POST("/datasources/:id/test", g.Admin(), h.TestDatasource)

        bi.GET ("/datasets", g.Viewer(), h.ListDatasets)
        bi.POST("/datasets", g.Admin(), h.CreateDataset)
        bi.PUT ("/datasets/:id", g.Admin(), h.UpdateDataset)
        bi.DELETE("/datasets/:id", g.Admin(), h.DeleteDataset)
        bi.POST("/datasets/:id/reindex", g.Admin(), h.ReindexDataset)

        bi.GET ("/datasets/:id/metrics", g.Viewer(), h.ListMetrics)
        bi.POST("/datasets/:id/metrics", g.Admin(), h.CreateMetric)
        bi.PUT ("/metrics/:id", g.Admin(), h.UpdateMetric)
        bi.DELETE("/metrics/:id", g.Admin(), h.DeleteMetric)
        // dimensions / relations 同構
    }
}
```

> **必須注意的三件事**：
> 1. `router.go` 中要呼叫 `RegisterBIRoutes(v1, handler, rbacGuards)`，位置在 `/api/v1` 群組建立之後。
> 2. 若之後要開放 API Key 存取（例如讓外部 BI 整合呼叫查詢端點），必須改用
>    `g.apiKeyGroup(v1.Group("/bi"), apiKeyChat(apiKeyFullAccess()))` 包裝；
>    宣告的 policy 必須對應到**實際存在**的 route，否則 `assertAPIKeyPoliciesMatchRoutes` 會在啟動時 panic。
> 3. `bi_datasource` 存放外部資料庫的連線憑證，管理權限應比一般資源更嚴（`Admin()` 起步）。

### 5.4 執行期 Guard（安全邊界）

**重用 WeKnora 既有的 SQL validator，不要重寫。**
`internal/utils/inject.go` 已經提供以 `pg_query_go` 為基礎的驗證器：

```go
func ValidateSQL(sql string, opts ...SQLValidationOption) (*SQLParseResult, *SQLValidationResult)
```

可用的選項（皆已實作、已有測試）：

| 選項 | 用途 | BI  Guard 用它嗎 |
|---|---|---|
| `WithSelectOnly()` | 只允許 SELECT | ✅ |
| `WithSingleStatement()` | 禁止多語句 | ✅ |
| `WithNoSubqueries()` | 禁止子查詢（AST `SubLink`） | ✅ |
| `WithNoCTEs()` | 禁止 `WITH`（AST `WithClause`） | ✅（但注意：**CTE 已被無條件拒絕**，見下） |
| `WithNoSystemColumns()` | 禁系統欄位 | ✅ |
| `WithNoDangerousFunctions()` | 禁危險函式 | ✅ |
| `WithAllowedTables(...)` | 表白名單 | ✅（物理 SQL 階段用實體表名） |
| `WithAllowedFunctions(...)` | 函式白名單 | ✅ **必須顯式列出**（見下） |
| `WithDefaultSafeFunctions()` | 預設安全函式集 | ❌ MVP 不用。它含一批字串函數，也沒有 `lag`。白名單只放 renderer 會發出的函數。二期同比再加 `lag` / `lead` |
| `WithInputValidation(min,max)` | 長度上限 | ✅ |
| `WithNoSchemaAccess()` | 禁 schema-qualified 存取 | ❌ 不用（BI 走未限定表名 + search_path） |
| `WithTenantIsolation(tenantID, tables...)` | 注入 `tenant_id` 條件 | ❌ 不用——那是 WeKnora 自己的 metadata 庫機制，BI 查的是外部業務庫 |
| `WithSecurityDefaults(tenantID)` | 上面安全選項的組合 | ❌ 不用（含 tenant isolation） |

> **三個「不能靠選項關掉」的限制**（讀 `inject.go` 原始碼確認）：
> 1. **CTE 無條件被拒**：`walkSQLMessages` 的 `SelectStmt` 分支在 `node.WithClause != nil` 時直接回錯誤，
>    **在任何選項之前、不可關閉**。→ 物理 SQL 不得含 CTE。MVP 沒有同比，所以也不用為了繞開 CTE 去寫 `LAG`。
> 2. **schema-qualified 表在 `WithAllowedTables` 開啟時被拒**：
>    `RangeVar` 分支的 `node.Schemaname != "" && node.Schemaname != "public"` 判斷
>    **不是**由 `WithNoSchemaAccess()` 控制。→ 物理 SQL 用未限定表名 + `search_path`。
> 3. **複合查詢（UNION 等）無條件被拒**：`node.Op != SETOP_NONE` 同樣不可關閉。

```go
// MVP 白名單：renderer 與 filter_sql 會用到的函數。不含 lag / lead。
var biSafeFunctions = []string{
    "count", "sum", "avg", "min", "max",
    "coalesce", "nullif", "date_trunc", "extract", "date_part",
    "current_date", "current_timestamp",
}

func (e *Executor) guard(ctx context.Context, sql string, ds *types.BiDatasource, allowedTables, searchPath []string) error {
    // 1. 以既有 ValidateSQL 做結構性檢查（重用，不重寫）
    _, res := utils.ValidateSQL(sql,
        utils.WithSelectOnly(),
        utils.WithSingleStatement(),
        utils.WithNoSubqueries(),
        utils.WithNoCTEs(),
        utils.WithNoSystemColumns(),
        utils.WithNoDangerousFunctions(),
        utils.WithAllowedFunctions(biSafeFunctions...),
        utils.WithAllowedTables(allowedTables...),
        utils.WithInputValidation(6, 100_000),
    )
    if !res.Valid {
        return fmt.Errorf("BI query rejected by guard: %s", res.Errors[0].Message)
    }
    // 2. 連線層（validator 管不到）
    //    SET default_transaction_read_only = on
    //    SET statement_timeout = '30s'
    //    SET search_path TO quote_ident(dataset.schema_name)  // 只有一個 schema
    // 3. 沒有 LIMIT → 補上 ds.row_limit
    //    LIMIT 大於 row_limit → 拒絕。截斷是二期。
}
```

S2SQL **不**走 `ValidateSQL`。無 `FROM` 的 SELECT 會得到 `no valid table found in query`。文法門在 chatbi 的 parser（§3.0）。

連線池用 `pgx/v5`，不經 GORM。每個 datasource `MaxConns = 4`，進程內所有 BI 連線合計不超過 20。超過就拒絕這次查詢。這兩個數是起點，可以再調。

### 5.5 前端

**分派機制（既有）**：`AgentStreamDisplay.vue` 的 `resolveToolDisplayType(event)` 會先看
`event.display_type`（後端由 tool 的 `Data["display_type"]` 帶上），再看 `tool_name`。
因此 `bi_query` tool 只要在 `Data` 裡放 `display_type: "bi_query"` 即會自動走卡片分支。

新增 `frontend/src/views/chat/components/tool-results/BiQueryResult.vue`：
- 上半部：圖表（依 `chart.type` 選 bar / line / kpi / table）
- 下半部：資料表（沿用 `DatabaseQuery.vue` 的表格樣式）
- 可展開：顯示 `sql`、`s2sql`、`warnings`

需要修改的既有檔案（**全部是可降級項**，見右欄）：

| 檔案 | 修改 | 升級後若這段失效會怎樣 |
|---|---|---|
| `frontend/src/types/tool-results.ts` | `DisplayType` union 新增 `'bi_query'`；新增 `BiQueryData` interface | TS 編譯錯誤（可快速修） |
| `frontend/src/views/chat/components/ToolResultRenderer.vue` | 新增 `<BiQueryResult v-else-if="displayType === 'bi_query'" :data="toolData as BiQueryData" />` | **已確認 fallback**：未知 `display_type` 會走「原始輸出」區塊，BI 結果**仍以純文字顯示**，不會空白 |
| `frontend/src/i18n/*` | 補 i18n key（專案有 `pnpm check-i18n` 檢查） | 顯示 key 字串 |

> **前端的降級特性讓前端接觸點變得安全**：
> `ToolResultRenderer.vue` 的模板鏈最後有 `v-else` 的「原始輸出」fallback（已確認），
> 因此就算我們的 `bi_query` 分支在升級後不再匹配，
> **使用者仍然看得到完整的查詢結果文字**——只是沒有圖表。
> 這是「前端共享檔案可以碰，但碰了不碰都還能跑」的關鍵。

圖表庫用 `echarts`（§4.2 第 7 點）。`chart.type=table` 時只畫表，不畫圖。

### 5.6 多租戶與權限

- 所有 `bi_*` 表帶 `tenant_id`，repository 層一律帶 `tenant_id` 條件。
- `bi_datasource` 的管理限 `Admin`；查詢限 `Viewer`。
- 語義模型是租戶級資源，**不做跨租戶共用**（non-goal）。
- 執行查詢時，SQL 目標是 `bi_datasource` 指向的**外部業務庫**，與 WeKnora 自己的 `tenant_id` 隔離機制無關——
  隔離靠「哪個租戶能引用哪個 datasource」+「唯讀 + 行數上限」達成。

> **已知的權限缺口（MVP 接受，但要寫在文件裡）**：
> `bi_datasource` 沒有「哪些 dataset 可以使用這個 datasource」的綁定。
> 意思是：租戶內的任何 Admin 都可以把某個 dataset 指向該租戶的任一 datasource，
> 並藉此讀取該 datasource 的資料。
> 這在「同一租戶的 Admin 之間互相信任」的假設下是可接受的（MVP 假設），
> 但若要更嚴格，需在 `bi_dataset` 加 `datasource_id` 之外的可存取清單，或限制 datasource 只能被建立者使用。
> **不建議**沿用 WeKnora 的 `credential_vault_items`——那張表是給沙箱瀏覽器存「使用者帳密」用的，
> 語意不同（owner 是 user，不是 tenant）。

### 5.7 模型解析（哪個 LLM、哪個 Embedder）

| 用途 | 選擇 | 理由 |
|---|---|---|
| **生成 S2SQL-Lite** | **優先使用本次 agent run 的 chat model**（`registerTools(...)` 已接收 `chatModel` 參數）；取不到時退回租戶的 `DefaultSettings.ChatModelID` | 沿用當前對話的模型，使用者不需要另外設定；也保留 prompt cache 的命中率 |
| **派生指標的建模期校驗**（§3.3① 的 expr 檢查、循環檢測） | **不需要 LLM**——純規則 + `pg_query_go` 解析 expr | 校驗不該由模型做 |
| **語義元素的 embedding** | 租戶的 `DefaultSettings.EmbeddingModelID` | BI 沒有 KB，不存在 `kb.EmbeddingModelID`；BI 用**租戶預設**模型 |
| **embedding 維度** | reindex 時按租戶預設模型的實際維度建 HNSW，不寫進遷移常數 | 見 §2.7。`migrations/bi/000002` 只建表和 BM25 |

**換 embedding 模型的後果**：`bi_element_embedding.embedding_model_id` 記錄每列是誰產生的。
偵測到租戶的預設模型變更時，必須**清空並重建**整張表的向量（否則不同模型的向量混在同一次檢索裡，
相似度完全無意義）。這一點與 WeKnora 既有 `embeddings` 表的行為一致（該表以 `dimension` 區分，
換維度時索引與資料都會失效），但我們額外記錄 `embedding_model_id` 以便偵測「同維度不同模型」的情況。

### 5.8 資料庫支援與遷移策略

**WeKnora 有四套遷移目錄，加上我們自己的一套。** BI 的處置如下：

| 遷移集 | 適用於 | BI 的處置 |
|---|---|---|
| `migrations/versioned/` | PostgreSQL（預設） | **完全不碰**——BI 的遷移檔放在自己的目錄（理由見 §6.2，這是升級安全的關鍵決策） |
| `migrations/sqlite/` | Lite 版 | **不提供**。`bi_element_embedding` 用了 `halfvec` 與 `USING bm25 (...)`，SQLite 無對應。`migration_sqlite_versioned_schema_test.go` 的 `expectedSQLiteMigrationVersion = 53` **不需要更動**（該測試只驗證「清單內的表存在」，不驗證「沒有其他表」） |
| `migrations/paradedb/` | ParadeDB 舊版 bootstrap | **不提供**（該目錄是 legacy） |
| `migrations/mysql/` | 已不支援 | **不提供** |
| **`migrations/bi/`（我們的）** | BI 語義層 | `000001_bi_semantic_layer.*` / `000002_bi_element_embedding.*`（含 `.up.sql` 與 `.down.sql` 配對），獨立的 `bi_schema_migrations` 版本表 |

**Lite（SQLite）版的行為：模組優雅停用，不是整個 app 啟動失敗。**

WeKnora 有一個受支援的 Lite 發行版（`scripts/package-lite.sh`、`.github/workflows/release-lite.yml`），
若 BI 因為缺表而讓整個 app 拒絕啟動，就會**弄壞一個正在發行的發行版**。因此：

- **不要**在啟動時對 SQLite 報錯退出。
- BI 模組在啟動時偵測 driver：
  - PostgreSQL → 正常啟用（先跑 BI 自己的遷移，再啟用功能）。
  - SQLite → **停用**：不註冊 `bi_query` 工具、BI 的 REST 路由回 `501 Not Implemented`。
    MVP 沒有管理頁。**其餘功能完全正常**。
- 偵測方式：查 `bi_dataset` 表是否存在（或讀取 `bi_schema_migrations` 的版本）。

**MVP 的明確 non-goal**：不支援 SQLite、不支援 MySQL / ClickHouse 實際查詢（`dialect` 欄位僅預留）。

---

## 6. 升級相容性策略（WeKnora 升級不影響 Chat BI）

> **本節的硬性目標**：`git pull upstream` 之後，
> **Chat BI 必須仍然可用**；即使上游改動了我們依賴的內部結構，
> 也要做到「**CI 先失敗，而不是線上才壞**」，且壞掉的只會是 BI，不會是整個 WeKnora。

### 6.1 升級威脅模型

WeKnora 是上游開源專案（Tencent/WeKnora），二次開發者每次 `git pull upstream` 都會遇到下列四類風險。
**它們的嚴重程度差異極大，必須分開對策。**

| 類別 | 觸發條件 | 影響範圍 | 嚴重度 |
|---|---|---|---|
| **A. 遷移版本號衝突** | 上游新增 `migrations/versioned/000138_xxx.sql`，而我們也用了 000138 | **整個 WeKnora 無法部署**——golang-migrate 遇到重複版本會**拒絕載入整個目錄**，所有部署都遷移失敗 | ☠️ **致命** |
| **B. 編譯期破壞** | 上游改名／重構了我們編輯過的共享檔案（`toolHandlePolicies`、`ToolCapabilityRequirements`、`AvailableToolDefinitions`、`agent_service.go` 的 switch…） | `go build` / `go test` 失敗 → **CI 紅燈，無法合併** | ⚠️ 高（但**可偵測**） |
| **C. 執行期行為漂移** | 上游改了工具註冊流程、`display_type` 分派、`allowedTools` 過濾邏輯 | BI 工具可能不再被註冊、或卡片不顯示——**靜默劣化**，最難察覺 | ⚠️ 高（**不易偵測**） |
| **D. 資料庫 schema 漂移** | 上游改了 BI 會讀寫的既有表 | 查詢結果異常或執行期錯誤 | ⚠️ 中 |

**關鍵認知**：B 類其實是**安全的**——編譯期失敗會擋住升級。
真正危險的是 **A 類（會讓整個產品掛掉，且不會擋住任何人）** 與 **C 類（會靜默壞掉）**。
因此下面的對策重心放在 A 與 C。

### 6.2 對策一：BI 遷移完全獨立於上游的版本序號（解決 A 類）

**鐵律：BI 的遷移檔絕不放在 `migrations/versioned/`。**

```
migrations/
├── versioned/          # 上游的（000000 ~ 000137+）——我們一個檔案都不加
├── sqlite/             # 上游的
├── paradedb/           # 上游的
├── mysql/              # 上游的
└── bi/                 # ← 我們的，獨立目錄、獨立版本序號（從 000001 開始）
    ├── 000001_bi_semantic_layer.up.sql
    ├── 000001_bi_semantic_layer.down.sql
    ├── 000002_bi_element_embedding.up.sql
    └── 000002_bi_element_embedding.down.sql
```

**獨立版本表**：BI 用自己的 `bi_schema_migrations` 版本表，與上游的 `schema_migrations` 完全分離。
上游跑 `migrate.Up()` 到 000150，與 BI 的 000002 毫無關係。

**實作選項 A（重用 golang-migrate，推薦）**：
`internal/database/migration.go` 用的是 `migrate.New(migrationsPath, dsn)`（預設 `schema_migrations`）。
BI 另寫一支 runner，用 `postgres.WithInstance(sqlDB, &postgres.Config{MigrationsTable: "bi_schema_migrations"})`
搭配 `migrate.NewWithDatabaseInstance("file://migrations/bi", "postgres", driver)`。
（`postgres.Config.MigrationsTable` 是 golang-migrate v4 的既有欄位；實作時需先驗證該 API。）

**實作選項 B（零依賴，後備）**：BI 不使用 golang-migrate，自帶 ~80 行的 runner：
一張 `bi_schema_migrations(version INTEGER PRIMARY KEY, applied_at TIMESTAMPTZ)`，
每個遷移檔在獨立交易中套用並記錄版本號。完全掌控，不受上游任何變更影響。

**驗收條件（必須寫成 CI 測試）**：
`migrations/versioned/` 與 `migrations/bi/` 使用相同編號時，兩邊都要能各自成功。
`versioned/` **內部**出現重複編號時，golang-migrate 會拒絕載入那個目錄——那是上游目錄自己的測試，不是 BI 獨立性的測試。

### 6.3 對策二：BI 以「平台級工具」接入，把共享檔案的編輯面壓到最小（解決 B 類）

WeKnora 對工具的註冊是**硬編碼 switch**（`agent_service.go`），無法完全零改動。
但 WeKnora 已有兩種工具接入方式，編輯面差異極大：

| 方式 | 說明 | 需要編輯的共享檔案 | 升級衝突風險 |
|---|---|---|---|
| **A. 可勾選工具** | 進 `AvailableToolDefinitions`，agent 編輯器有勾選框 | **9 個**（見下表） | 高 |
| **B. 平台級工具** | 不進 `AvailableToolDefinitions`，由執行期條件注入（`search_memory` / `web_search` 的先例） | **6 個**（見下表；比可勾選少，但含 policy 與模型輸出） | 低 |

**採用方式 B。** 理由：

1. WeKnora 已有成熟先例且明確註解了理由——`definitions.go` 對 `ToolSearchMemory` 的說明：
   「Adding it here would let a stale allowlist decide something the memory switches already decide.」
   BI 問數是**平台能力**（該租戶有語義模型就能問），不需要再讓使用者勾一次。
2. 不進 `AvailableToolDefinitions` 時，`TestAvailableToolDefinitionsDeclareModelHandlePolicies` 不會因為缺 policy 失敗。那是 `go test` 的範圍，不是 `go build`。
   `search_memory` 自己仍在 `toolHandlePolicies` 裡有一條空 policy。BI 要讓模型看到行，必須設 `sourceOutput: true`，並在 `model_output.go` 加 `bi_query` 分支。只加 policy 不夠：`ModelOutput` 的 default 只回 `Output`。
3. 不碰 `capabilities.go` 與前端 `tool-capabilities.ts`。
4. 不碰 `AgentEditorModal.vue` / `AgentStreamDisplay.vue` 的勾選與 label。

**方式 B 下必須編輯的共享檔案**：

| 共享檔案 | 最小編輯 | 衝突風險與緩解 |
|---|---|---|
| `internal/agent/tools/definitions.go` | 常數 `ToolBIQuery`，並加入 `SwitchManagedTools()` | 低 |
| `internal/application/service/agent_service.go` | `withoutString` + 條件式 `append` + 一個 `case` | 中。錨點註解見 §6.6 |
| `internal/router/router.go` | `RegisterBIRoutes`，函式多一個 handler 參數 | 低 |
| `internal/container/container.go` | `Provide` handler 與 `ChatBIService` | 低 |
| `internal/modelcontext/tool_policy.go` | `"bi_query": {sourceOutput: true}` | 低 |
| `internal/modelcontext/model_output.go` | `case "bi_query"` 輸出 columns/rows | 低 |

**可降級**：`act.go` 的 `toolDisplayNames` 與 `internal/im/tool_display.go` 加「智能問數」。
`formatToolHint` 找不到名字時回退成 `bi_query`。不要用「查詢數據」，那個名字已經是 `database_query` 的。

**前端 `ToolResultRenderer.vue` 需要加 `bi_query` 分支嗎？**
**可選。** 已確認未知 `display_type` 會 fallback 到「原始輸出」區塊（`fallback-output`），
所以就算我們的卡片元件在升級後失效，**BI 的查詢結果仍會以純文字呈現**，不會變成空白。
建議加，但把它標為「可降級項」。

### 6.4 對策三：整合契約測試（把「上游改壞了」變成 CI 失敗）

**這是整套策略中價值最高的一項**：它把 C 類（靜默劣化）變成 B 類（編譯期失敗）。

在 BI 自己的套件內（`internal/chatbi/contract_test.go` 或 `internal/agent/tools/bi_contract_test.go`）
寫一組「整合契約測試」，**每次 CI 都跑**：

| # | 測試 | 斷言 | 對應威脅 |
|---|---|---|---|
| 1 | 工具已註冊 | 有一個 `bi_dataset` 時，`registerTools` 產生的 registry 含 `bi_query` | C |
| 2 | 工具不會在沒有語義模型時註冊 | 沒有 `bi_dataset` 時 registry **不含** `bi_query` | C |
| 3 | 工具 schema 有效 | `bi_query` 的 `Parameters()` 是合法的 JSON Schema | C |
| 4 | `display_type` 契約 | `ToolResult.Data["display_type"] == "bi_query"` | C |
| 5 | **S2SQL-Lite 黃金測試** | 4~6 組 S2SQL → 物理 SQL 逐字比對。時間區間必須等於 §3.0 的 token 表，不得出現 `now() - INTERVAL` | B/C |
| 6 | **Guard 黃金測試** | 只把 §3.4 的**物理 SQL** 送進 `ValidateSQL`。S2SQL 不送（無 FROM 會被拒）。MVP 沒有同比模板 | **B（最高價值）** |
| 7 | **遷移獨立性** | 上游 `migrations/versioned/` 出現與 BI 相同編號時，BI 遷移仍成功 | **A** |
| 8 | 欄位白名單正確性 | 幻覺欄位會被 C1 攔下；合法欄位不會被誤殺 | C |

**第 6 項特別重要**：它是「我們對 `utils.ValidateSQL` 行為的假設」的 executable 契約。
若上游改了 validator（例如加了新的拒絕規則），這個測試會**立刻**失敗並指出原因，
而不是等到某天使用者問數時才發現查詢被擋掉。

### 6.5 對策四：功能旗標與優雅降級（限制 C 類的爆炸半徑）

| 層級 | 機制 | 降級行為 |
|---|---|---|
| 模組總開關 | 環境變數 `CHATBI_ENABLED`（**在 chatbi 套件內直接讀**，不動 `internal/config/config.go` 的 `Config` struct → 零共享檔案編輯；WeKnora 已有 `FRONTEND_BASE_URL` 這種在啟動時從 env 讀取的先例） | 關閉時：不註冊工具、REST 路由回 501。MVP 沒有管理頁可隱藏 |
| 租戶層級 | 該租戶沒有 `bi_dataset` | 工具不註冊（模型完全看不到它，不會反覆嘗試必然失敗的工具） |
| 工具層級 | 執行期發生未預期的錯誤 | `ToolResult{Success:false, Error:...}`，Agent 仍可正常回答其他問題（**BI 壞掉不等於整個問答壞掉**） |
| 前端 | 卡片元件失效 / `display_type` 未被識別 | fallback 到「原始輸出」文字（WeKnora 既有行為，已確認） |
| 前端 | label map 缺 `bi_query` | 顯示工具原始名 `bi_query`（`formatToolHint` 與前端 label 都有 fallback） |

### 6.6 對策五：升級 Runbook 與「錨點註解」技巧

**錨點註解**：在每一處我們編輯的共享檔案裡，插入一段**帶明顯標記的註解區塊**，
讓日後 merge 時衝突的位置一目了然：

```go
// ===== BEGIN WeKnora-ChatBI (二開) =====
// 這個 case 屬於二次開發的 Chat BI 模組，請勿在上游合併時刪除。
// 對應設計文件：docs/chat-bi-design.md §5.2 / §6.3
// 若上游重構了工具註冊機制，請一併更新 contract_test.go。
case tools.ToolBIQuery:
    toolToRegister = tools.NewBIQueryTool(s.chatBIService, sessionID)
    logger.Infof(ctx, "Registered bi_query tool for session: %s", sessionID)
// ===== END WeKnora-ChatBI =====
```

衝突發生時，git 會把這段標記為 conflict，合併者一眼就知道這不是上游程式碼、不能隨手刪。

**升級檢查清單**（建議寫成 `docs/chatbi/UPGRADE.md`，或直接放進本文件的附錄）：

```
1. git fetch upstream && git rebase upstream/master
2. go build ./... && go test ./...        ← B 類在此被擋下
3. 檢查 migrations/versioned/ 是否新增了與 BI 相同編號的檔案
   （BI 的檔案在 migrations/bi/，理論上不可能，但確認一下上游是否改了 migration runner）
4. go test ./internal/chatbi/... -run Contract   ← C 類在此被擋下
5. 冒煙測試：4 條固定的問題（S2SQL-Lite 黃金測試裡的那 4 組）
6. 前端：pnpm build && pnpm test
7. 若步驟 4 失敗：依錯誤訊息更新 chatbi 套件內的假設，不要修改上游邏輯來遷就
```

**原則：升級衝突一律在我們自己的檔案裡解，不改上游檔案來遷就我們。**
若發現某個上游改動讓 BI 無法在不修改上游的情況下繼續，那是一個訊號：
該依賴需要重新設計（例如改用 adapter 層），而不是在共享檔案裡打補丁。

### 6.7 與「共享檔案編輯面」的取捨

我們刻意**沒有**做的事，都是為了降低升級風險：

| 沒做的事 | 代價 | 為什麼值得 |
|---|---|---|
| 不修改 `internal/utils/inject.go` | MVP 不做同比，也不做 CTE | 改共用安全程式會影響所有 KB 的查詢 |
| 不修改 `hnsw_index.go`（共用 HNSW helper） | BI 要自己寫 40 行的索引管理 | 同上；且 helper 把表名寫死，本來就不能直接用 |
| 不修改 `knowledgebase_search_fusion.go`（共用 RRF） | BI 要自帶 30 行融合函式 | `fuseWithRRF` 是 package-private，本來就要自己寫 |
| BI 不進 `AvailableToolDefinitions` | agent 編輯器沒有 BI 勾選框 | 少掉能力表與勾選框。`tool_policy.go` 仍要改，否則模型看不到行 |
| 不把 BI 遷移放進 `migrations/versioned/` | 多一套遷移 runner | 避免**整個 WeKnora 無法部署**的致命風險 |

### 6.8 殘餘風險（無法完全消除的）

| 殘餘風險 | 說明 | 緩解 |
|---|---|---|
| 上游改了 `registerTools` 的整體流程 | 我們的 `case` 可能編譯過但行為改變 | 契約測試 #1 #2 會偵測到「工具沒被註冊」 |
| 上游改了 `ToolResult` / `display_type` 協定 | 我們的 `Data` payload 可能不再被轉發 | 契約測試 #4；前端 fallback 到純文字 |
| 上游改了 `utils.ValidateSQL` 的選項集合 | 我們的白名單可能不再足夠 | 契約測試 #6（黃金 SQL 逐字比對） |
| 上游改了 tenant / RBAC 模型 | BI 的權限判斷可能需要調整 | BI 的授權走 `internal/application/access` 與既有 middleware，**不自己實作權限**，因此跟著上游走 |
| 上游改了 `pg_query_go` 版本 | AST 結構可能變動 | `pg_query_go` 是我們的直接依賴；契約測試 #5 #6 會偵測 |

---

## 7. 設計自評：這個方案的軟肋

誠實列出已知弱點，避免後續開發踩坑：

| 弱點 | 影響 | 緩解 / 後續 |
|---|---|---|
| `value_map` 仍要人工維護 | 有字典的維度，使用者說了字典裡沒有的值 → 整句澄清，查詢不執行 | 空字典則字面值原樣下推，不會把結果放大。自動建議別名是二期 |
| 口徑不同的指標不能一起問 | 外層 `AND` 會把一條 `filter_sql` 套到另一條上，數字靜默錯誤。一條有口徑、一條沒有也一樣 | 展開後逐字比對。全部相同（都空也算）才 `AND` 一次；否則整句澄清，不執行。按聚合 `FILTER (WHERE …)` 是二期 |
| 一次只能問一個 dataset | 跨主題的問題要使用者先選定模型 | 有意為之。JOIN 是二期，且要用有向邊 |
| LLM 產 S2SQL-Lite 的成功率 | 文法受限 → 生成失敗率比自由 SQL 高 | 失敗就澄清。帶錯誤重試是二期。LLM 只呼叫一次 |
| `pg_query_go` 只解析 PostgreSQL | 非 PG 方言的 S2SQL 若含 PG 特有語法會解析失敗 | S2SQL-Lite 文法本身方言中立，實作時刻意不允許方言特有寫法 |
| **同比/環比本期沒有** | 使用者問漲幅時只得到澄清 | 有意為之。二期不要用缺月會對錯的稠密 `LAG`，也不要 CTE |
| **換 embedding 模型要重建** | 模型或維度變了就拒絕檢索 | reindex 時按實際維度建 HNSW。遷移檔不寫死維度 |
| **`@time_token` 的 token 集合有限** | 「農曆年」「財年 Q3」沒有對應 token | 未命中就澄清，不刪條件，也不猜日期 |
| **一次查詢一個 schema** | 兩個 schema 的表不能出現在同一條 SQL | `search_path` 只設 `quote_ident(schema_name)`，且該名字必須在 `allowed_schemas` |
| **`bi_datasource` 無使用權限綁定** | 租戶內任一 Admin 可把 dataset 指向任一 datasource | MVP 接受（同租戶 Admin 互信）；見 §5.6 |
| **Lite 版停用 BI** | Lite 使用者無法問數 | 有意為之；`dialect` 已預留，日後補 SQLite 適配即可 |
| **上游若重構工具註冊機制** | 我們在 `agent_service.go` 的 `case` 可能編譯過但行為改變 | 契約測試 #1 #2 會偵測（見 §6.4）；屆時應改用 adapter 層，而不是在共享檔案裡打補丁 |
| **BI 沒有 per-agent 開關** | 平台級工具模式下，agent 編輯器無法單獨關閉 BI | 有意為之（見 §6.3）；若要 per-agent 控制，改回可勾選工具模式並接受 9 個共享檔案接觸點 |
| **前端圖表會隨 BI 一起降級** | 上游改動 renderer 分派時，BI 結果退回純文字 | 已確認 WeKnora 的 fallback 行為；純文字仍可讀，只是沒有圖表 |

---

## 附錄 A：SuperSonic 關鍵類索引（設計依據）

| 職責 | SuperSonic 類 | 路徑 |
|---|---|---|
| 問數工作流狀態機 | `ChatWorkflowEngine` | `headless/server/.../utils/ChatWorkflowEngine.java` |
| 語義 schema 管理 | `SemanticSchemaManager` | `headless/server/.../manager/SemanticSchemaManager.java` |
| 記憶體 ontology | `Ontology` / `JoinRelation` | `headless/core/.../pojo/Ontology.java` |
| Schema 映射 | `EmbeddingMapper` / `KeywordMapper` / `TermDescMapper` | `headless/chat/.../mapper/` |
| 指標定義 | `MetricDO` / `MetricType` / `MetricDefineType` | `headless/server/.../dataobject/MetricDO.java` |
| 指標展開 | `MetricExpressionParser` | `headless/core/.../translator/parser/MetricExpressionParser.java` |
| 同比環比 | `MetricRatioParser` / `RatioOverType` | `headless/core/.../translator/parser/MetricRatioParser.java` |
| JOIN 圖 | `SqlBuilder`（JGraphT Dijkstra） | `headless/core/.../translator/parser/calcite/SqlBuilder.java` |
| 欄位白名單鐵門 | `SqlQueryParser.allFieldMatched` | `headless/core/.../translator/parser/SqlQueryParser.java` |
| 校驗器 | `SchemaCorrector` / `TimeCorrector` / `AggCorrector` / `GroupByCorrector` | `headless/chat/.../corrector/` |
| 建模期口徑校驗 | `MetricCheckUtils` | `headless/server/.../utils/MetricCheckUtils.java` |
| 詞典 | `MultiCustomDictionary` / `HanlpHelper` | `headless/chat/.../knowledge/` |
| SPI 註冊 | `META-INF/spring.factories` | `launchers/standalone/src/main/resources/META-INF/spring.factories` |
| 語義層 DDL | `s2_domain` / `s2_model` / `s2_metric` / `s2_dimension` / `s2_model_rela` | `launchers/standalone/src/main/resources/db/schema-h2.sql` |

## 附錄 B：WeKnora 關鍵檔案索引（實作依據）

| 職責 | 檔案 |
|---|---|
| Agent Tool 介面 | `internal/types/agent.go` (`Tool`, `ToolResult`) |
| Tool 註冊 | `internal/agent/tools/definitions.go`, `registry.go`, `catalog.go` |
| 既有 SQL 工具先例 | `internal/agent/tools/database_query.go`, `data_analysis.go` |
| SQL 解析與校驗 | `internal/utils/inject.go`（`ValidateSQL` + 選項 `WithSelectOnly` / `WithSingleStatement` / `WithNoSubqueries` / `WithNoCTEs` / `WithAllowedTables` / `WithAllowedFunctions`）、`internal/utils/pg_query_cgo.go` |
| Chat pipeline | `internal/application/service/chat_pipeline/chat_pipeline.go`, `internal/types/chat_manage.go` |
| LLM 介面 | `internal/models/chat/chat.go` (`Chat.Chat`), `internal/models/api/` |
| Embedding 介面 | `internal/models/embedding/embedder.go` (`Embedder`) |
| 向量檢索 | `internal/application/repository/retriever/postgres/repository.go`, `hnsw_index.go` |
| RRF 融合 | `internal/application/service/knowledgebase_search_fusion.go` |
| 路由與 RBAC | `internal/router/router.go`, `internal/router/rbac.go` |
| 加密 | `internal/utils/crypto.go` (`EncryptAESGCM`, `DecryptStoredSecret`) |
| 遷移（上游） | `migrations/versioned/`（最新 `000137`）、`migrations/sqlite/`、`internal/database/migration.go`（`migrate.New` / `migrate.NewWithDatabaseInstance`） |
| 遷移（BI 自己的） | `migrations/bi/` + `bi_schema_migrations` 版本表；runner 在 `internal/application/service/chatbi/migrate.go` |
| 前端卡片 | `frontend/src/views/chat/components/ToolResultRenderer.vue`, `tool-results/DatabaseQuery.vue` |
