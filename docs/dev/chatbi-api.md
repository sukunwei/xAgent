# Chat BI 語意層管理 API

> 設計依據：`docs/dev/chat-bi-design.md`。
> 這份文件描述「怎麼建立語意模型」；問數本身的說明在設計文檔 §3。

語意層是一個工作區（tenant）層級的設定：數據源、語意模型、指標、維度都屬於該工作區。
所有端點都在 `/api/v1/bi` 之下，需要登入後的 Bearer token。

## 權限

| 端點 | 角色 | 說明 |
|---|---|---|
| `/bi/datasources/**` | Admin | 數據源存放外部業務庫的連線憑證，管理權限比一般資源嚴 |
| `/bi/datasets`（讀取）、`/bi/datasets/:id/metrics`（讀取）等 | Viewer | 讀取語意模型不需要管理權限 |
| `/bi/datasets`（寫入）、`/bi/metrics`（寫入）等 | Admin | 改動口徑會改變數字的意義，因此限管理員 |

這些路由**沒有**宣告 API Key policy，因此 API Key 主體對它們是預設拒絕。
若之後要開放給 API Key，必須改用 `apiKeyGroup` 包裝，且宣告的 policy 要對應到實際存在的 route，
否則 `assertAPIKeyPoliciesMatchRoutes` 會在啟動時 panic。

## 功能開關

`CHATBI_ENABLED=true` 才會啟用問數能力。

- 旗標關閉時：問數工具不會註冊，下面所有端點回 `501 Not Implemented`。
- Lite（SQLite）版本：一律停用（語意層需要 pgvector 的 `halfvec` 與 ParadeDB 的 `bm25`）。

停用時的回應格式：

```json
{ "success": false, "message": "Chat BI is not available in this deployment" }
```

## 回應格式

成功：

```json
{ "success": true, "data": { } }
```

失敗時走 WeKnora 既有的錯誤中介層：

```json
{ "code": 1000, "message": "..." }
```

## 數據源

數據源是外部業務資料庫的一組連線資訊。密碼是**只寫**的：送出時是明文，儲存時以
AES-GCM（`SYSTEM_AES_KEY`）加密，之後不會再出現在任何回應裡。

若伺服器沒有可用的加密金鑰，建立或修改數據源會回 `400`，且**不會寫入**這一筆資料——
寧可拒絕，也不能把密碼以明文存進資料庫。

### 建立數據源

```bash
curl -X POST http://localhost:8080/api/v1/bi/datasources \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "電商倉儲",
    "dialect": "postgres",
    "host": "db.internal",
    "port": 5432,
    "db_name": "shop",
    "username": "bi_reader",
    "password": "s3cret",
    "ssl_mode": "require",
    "allowed_schemas": ["public"]
  }'
```

| 欄位 | 必填 | 說明 |
|---|---|---|
| `name` | 是 | 顯示名稱 |
| `dialect` | 否 | `postgres`（預設，唯一實作者）、`mysql`、`clickhouse`（預留，會明確回報未實作） |
| `host` / `port` / `db_name` / `username` | 是 | 連線資訊 |
| `password` | 否 | 明文密碼，只寫 |
| `ssl_mode` | 否 | `disable` / `require`（預設）/ `verify-full` |
| `allowed_schemas` | 否 | 查詢可以觸及的 schema 白名單，預設 `["public"]` |

回應 `201`：

```json
{
  "success": true,
  "data": {
    "id": "0f4c...",
    "tenant_id": 1,
    "name": "電商倉儲",
    "dialect": "postgres",
    "host": "db.internal",
    "port": 5432,
    "db_name": "shop",
    "username": "bi_reader",
    "ssl_mode": "require",
    "allowed_schemas": ["public"],
    "status": "active"
  }
}
```

### 其他數據源端點

| 方法 | 路徑 | 說明 |
|---|---|---|
| `GET` | `/bi/datasources` | 列出數據源 |
| `PUT` | `/bi/datasources/:id` | 更新；`password` 留空代表沿用原密碼 |
| `DELETE` | `/bi/datasources/:id` | 刪除 |
| `POST` | `/bi/datasources/:id/test` | 測試連線，不會修改任何資料 |

測試連線的回應：

```json
{ "success": true, "message": "connection succeeded" }
```

連不上時仍回 `200`，但 `success` 為 `false`，`message` 說明原因。

## 語意模型

語意模型描述一個可以問數的主題：它綁定一張實體表，以及該表上的指標與維度。

### 建立語意模型

```bash
curl -X POST http://localhost:8080/api/v1/bi/datasets \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "datasource_id": "0f4c...",
    "name": "電商營收",
    "biz_name": "orders",
    "domain": "電商",
    "description": "訂單與營收",
    "table_name": "orders",
    "schema_name": "public",
    "primary_keys": ["id"],
    "partition_time_field": "created_at",
    "default_time_range": { "agg": { "start": "-30d", "end": "now" } },
    "row_limit": 1000
  }'
```

| 欄位 | 必填 | 說明 |
|---|---|---|
| `datasource_id` | 是 | 數據源 |
| `name` / `biz_name` | 是 | 顯示名與技術名；技術名在同一租戶內唯一，且必須是 ASCII 識別字 |
| `table_name` | 是 | **實體表名，不含 schema**；schema 由連線的 `search_path` 決定 |
| `schema_name` | 否 | 該表所在的 schema，預設 `public`，必須在數據源的 `allowed_schemas` 內 |
| `partition_time_field` | 否 | 分區時間欄位；問題沒有時間條件時，會注入預設時間區間 |
| `default_time_range` | 否 | 預設時間區間，如 `{"agg":{"start":"-30d","end":"now"}}` |
| `row_limit` | 否 | 一次查詢最多取幾列，預設 1000 |

> `table_name` 若帶了 schema 前綴（例如 `public.orders`）會被拒絕：共用的 SQL 驗證器
> 在開啟表白名單時會拒絕任何 schema 限定的表名，所以模組一律用未限定表名，
> 由連線層設定 `search_path` 決定實際 schema。

### 其他語意模型端點

| 方法 | 路徑 | 說明 |
|---|---|---|
| `GET` | `/bi/datasets` | 列出語意模型 |
| `PUT` | `/bi/datasets/:id` | 更新 |
| `DELETE` | `/bi/datasets/:id` | 刪除 |
| `POST` | `/bi/datasets/:id/reindex` | 重建語義元素索引（描述、向量、BM25 與向量索引） |

`reindex` 的回應：

```json
{
  "success": true,
  "data": {
    "dataset_id": "9ab2...",
    "elements": 12,
    "dimension": 1024,
    "model_id": "bge-m3",
    "index_name": "bi_element_embedding_hnsw_1024"
  }
}
```

索引是手動觸發的：語意模型改了指標或維度之後呼叫一次即可。
向量索引以實際的向量維度建立，遷移檔裡不寫死維度。

## 指標

指標是口徑的唯一真相來源。聚合方式與口徑只存在於指標定義裡，語言模型不會自己決定怎麼加總。

### 建立指標

```bash
curl -X POST http://localhost:8080/api/v1/bi/datasets/9ab2.../metrics \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "成交總額",
    "biz_name": "gmv",
    "description": "已付款訂單的金額總和",
    "metric_type": "ATOMIC",
    "define_type": "MEASURE",
    "agg": "SUM",
    "expr": "amount",
    "filter_sql": "status = '\''PAID'\'' AND is_test = false",
    "unit": "元",
    "data_format": "#,##0.00",
    "alias": ["成交金額", "銷售額"]
  }'
```

| 欄位 | 必填 | 說明 |
|---|---|---|
| `biz_name` / `name` | 是 | 技術名與顯示名；技術名必須是 ASCII 識別字 |
| `metric_type` | 否 | `ATOMIC`（預設）或 `DERIVED` |
| `define_type` | 否 | `MEASURE`（預設）或 `METRIC` |
| `agg` | 否 | `SUM`（預設）/`AVG`/`MAX`/`MIN`/`COUNT`/`COUNT_DISTINCT` |
| `expr` | 是 | `MEASURE` 是物理表達式；`METRIC` 是引用其他指標的算術式 |
| `filter_sql` | 否 | 指標口徑；必須是單一條件式，不得含子查詢、JOIN 或白名單外的函式 |
| `alias` | 否 | 別名陣列；使用者這樣說時就會被認出 |

寫入時會擋下幾種定義（回 `400`）：

- `MEASURE` 的 `expr` 含有聚合函式（聚合由 `agg` 決定）。
- `METRIC` 的 `expr` 含有聚合函式，或引用了不存在的指標。
- `filter_sql` 含子查詢、多語句、JOIN，或使用了允許清單外的函式。
- 指標之間的引用形成循環。

### 其他指標端點

| 方法 | 路徑 | 說明 |
|---|---|---|
| `GET` | `/bi/datasets/:id/metrics` | 列出語意模型的指標 |
| `PUT` | `/bi/metrics/:id` | 更新 |
| `DELETE` | `/bi/metrics/:id` | 刪除 |

## 維度

維度是可分組的欄位。`value_map` 同時負責「使用者說法 → 物理值」的對應。

```bash
curl -X POST http://localhost:8080/api/v1/bi/datasets/9ab2.../dimensions \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "銷售地區",
    "biz_name": "region",
    "dim_type": "categorical",
    "semantic_type": "CATEGORY",
    "expr": "region_code",
    "data_type": "varchar",
    "alias": ["地區", "區域"],
    "value_map": { "華北": ["north", "華北區"], "north": "north", "華中": "central" }
  }'
```

| 欄位 | 必填 | 說明 |
|---|---|---|
| `biz_name` / `name` | 是 | 技術名與顯示名 |
| `expr` | 是 | 物理表達式，例如 `region_code` |
| `dim_type` | 否 | `categorical`（預設）/`time`/`partition_time`/`primary_key` |
| `semantic_type` | 否 | `CATEGORY`（預設）/`DATE`/`NUMBER` |
| `time_granularity` | 否 | 時間維度的粒度：`day`/`week`/`month`/`quarter`/`year` |
| `value_map` | 否 | 說法到物理值的對應；值是陣列時取第一個為物理值 |

`value_map` 為空時，使用者給的字面值會原樣下推，不會被拒絕（高基數欄位不必建字典）。
`value_map` 非空卻沒命中時，整句查詢會轉成澄清，**不會**刪掉條件後繼續算。

### 其他維度端點

| 方法 | 路徑 | 說明 |
|---|---|---|
| `GET` | `/bi/datasets/:id/dimensions` | 列出語意模型的維度 |
| `PUT` | `/bi/dimensions/:id` | 更新 |
| `DELETE` | `/bi/dimensions/:id` | 刪除 |

## 模型關係

模型之間的關係用於描述未來的跨模型查詢。**本期執行期不會讀取它**，也不會產生 JOIN；
問到跨模型的需求時，模組會請使用者先選定語意模型。

```bash
curl -X POST http://localhost:8080/api/v1/bi/relations \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "from_dataset_id": "9ab2...",
    "to_dataset_id": "3cf1...",
    "join_type": "inner join",
    "join_conditions": [
      { "leftField": "orders.customer_id", "operator": "=", "rightField": "customers.id" }
    ]
  }'
```

| 方法 | 路徑 | 說明 |
|---|---|---|
| `GET` | `/bi/datasets/:id/relations` | 列出與某個語意模型有關的關係 |
| `PUT` | `/bi/relations/:id` | 更新 |
| `DELETE` | `/bi/relations/:id` | 刪除 |

## 圖表建議多了什麼

問數工具回傳的 `chart` 是**圖表的形狀**，不是圖片：前端拿它自己畫。

```json
{
  "type": "bar",
  "x": "region",
  "x_label": "銷售地區",
  "x_role": "category",
  "y": "gmv",
  "y_label": "成交總額",
  "y_role": "metric",
  "value_format": "#,##0.00",
  "value_unit": "元",
  "filters": [
    { "kind": "dimension", "dimension": "region", "label": "銷售地區", "value": "north" },
    { "kind": "scope", "label": "口徑", "value": "status = 'PAID'" }
  ]
}
```

| 欄位 | 意義 |
|---|---|
| `type` | 後端依語意規則推薦的類型：`line` / `bar` / `kpi` / `table`（`pie` 是前端依形狀修正出來的） |
| `x` / `y` | 兩條軸**各是結果裡的哪一欄**（欄位名，不是位置） |
| `x_role` / `y_role` | 欄位的角色：`time` / `category` / `metric` |
| `value_format` | 指標的數字格式（`bi_metric.data_format`），前端依它格式化圖上的數字 |
| `value_unit` | 指標的單位（`bi_metric.unit`） |
| `filters` | 這次查詢實際用的條件：維度條件與指標口徑 |

**前端會依資料的形狀修正推薦**（SuperSonic 的做法）：推薦長條圖時，若資料點不多且值皆非負會改畫**餅圖**，資料點太多則改畫表格；推薦折線圖時不會變成餅圖。修正只在推薦的類型家族內進行。

**圖例列的是系列**：圖例可點擊切換，所以圖例的項目是**系列本身**——折線與長條是指標名（`y_label`），餅圖是各塊的名稱（橫軸的值）。前端不畫伺服器給的圖片，只畫形狀。

> 服務端**不產圖片**：整個結果裡沒有任何圖片欄位，畫圖是前端的事。

## 從零建立一個可問數的模型

1. `POST /bi/datasources` —— 建立數據源（需要 `SYSTEM_AES_KEY`）。
2. `POST /bi/datasources/:id/test` —— 確認連得上。
3. `POST /bi/datasets` —— 建立語意模型，綁定資料表與時間欄位。
4. `POST /bi/datasets/:id/metrics` —— 建立指標（口徑）。
5. `POST /bi/datasets/:id/dimensions` —— 建立維度（必要的話填 `value_map`）。
6. `POST /bi/datasets/:id/reindex` —— 建立描述、向量與檢索索引。
7. 在對話裡問：「上個月華北區的成交總額」。

第 6 步之後問數能力才會被啟用：沒有索引時召回會找不到語義元素。
