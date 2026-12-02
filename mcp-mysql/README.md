# weknora-mcp-mysql

一個唯讀的 MCP 服務，用 Python 連到 MySQL 的 Northwind 範例資料庫，讓 WeKnora
的 agent 可以用 SQL 查資料。

服務提供三個 tool：

| tool | 用途 |
| --- | --- |
| `list_tables()` | 列出 `northwind` schema 底下所有 table 與 view（含估計列數、備註） |
| `describe_table(table_name)` | 單一 table 的欄位、型別、索引、外鍵 |
| `run_query(sql, max_rows=100)` | 執行一條唯讀 SQL |

---

## 1. 建立唯讀的 MySQL 帳號

服務用一個只有 `SELECT` 權限的帳號連線：

```bash
mysql -h127.0.0.1 -uroot < scripts/create_readonly_user.sql
```

把 `scripts/create_readonly_user.sql` 裡的 `CHANGE_ME` 換成隨機密碼。這支 SQL 做的事：

```sql
CREATE USER 'northwind_ro'@'%' IDENTIFIED BY '<隨機密碼>';
GRANT SELECT, SHOW VIEW ON northwind.* TO 'northwind_ro'@'%';
```

帳號讀得到 `northwind`，但寫不進去，也看不到其他 schema。驗證：

```bash
mysql -h127.0.0.1 -unorthwind_ro -p northwind -e "DELETE FROM customers;"
# ERROR 1142 (42000): DELETE command denied to user 'northwind_ro'@'localhost'
```

## 2. 設定

```bash
cp .env.example .env
```

填入 `.env`：

```ini
MYSQL_HOST=127.0.0.1
MYSQL_PORT=3306
MYSQL_USER=northwind_ro
MYSQL_PASSWORD=<第一步的密碼>
MYSQL_DATABASE=northwind

MCP_HOST=0.0.0.0
MCP_PORT=18086
MCP_AUTH_TOKEN=<一串隨機字串>
MCP_MAX_ROWS=100
MCP_QUERY_TIMEOUT_MS=30000
```

`.env` 已在 `.gitignore` 裡，不會被 commit。

`MCP_HOST` 必須是可路由的位址（不是 `127.0.0.1`），因為 WeKnora 跑在容器裡，要從
容器連進來。

## 3. 執行（Docker，由 compose 管理）

這個服務已經是 `docker-compose.yml` 的一個 service，跟 WeKnora 的其他服務一起被
compose 管理：

```yaml
  mcp-mysql:
    build:
      context: ./mcp-mysql
    image: weknora-mcp-mysql:local
    container_name: WeKnora-mcp-mysql
    ports:
      - "${MCP_MYSQL_PORT:-18086}:18086"
    environment:
      - MYSQL_HOST=host.docker.internal
      - MYSQL_PORT=${MYSQL_HOST_PORT:-3306}
      - MYSQL_USER=${NORTHWIND_MYSQL_USER:-northwind_ro}
      - MYSQL_PASSWORD=${NORTHWIND_MYSQL_PASSWORD:-}
      - MYSQL_DATABASE=${NORTHWIND_MYSQL_DATABASE:-northwind}
      - MCP_HOST=0.0.0.0
      - MCP_PORT=18086
      - MCP_AUTH_TOKEN=${MCP_AUTH_TOKEN:-}
    extra_hosts:
      - "host.docker.internal:host-gateway"
```

啟動：

```bash
docker compose up -d mcp-mysql
```

MySQL 跑在 host 上（brew 安裝的），所以容器用 `host.docker.internal:3306` 連過去。
端點在容器內是 `http://mcp-mysql:18086/mcp`，WeKnora 直接用 compose 服務名呼叫。

不想用 Docker 時也可以在 host 上直接跑：

```bash
uv sync --extra dev
uv run python -m mcp_mysql
```

端點走 MCP 的 Streamable HTTP 傳輸（stateless 模式），每個請求都要帶 bearer token：

```bash
curl -s http://127.0.0.1:18086/mcp \
  -H "Authorization: Bearer $MCP_AUTH_TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'
```

## 4. 在 WeKnora 裡註冊

WeKnora 的出站 MCP 服務走 `POST /api/v1/mcp-services`：

```json
{
  "name": "northwind-mysql",
  "description": "Northwind 範例資料庫（MySQL）的唯讀查詢工具",
  "transport_type": "http-streamable",
  "url": "http://mcp-mysql:18086/mcp",
  "auth_config": {
    "auth_type": "bearer",
    "token": "<MCP_AUTH_TOKEN>"
  },
  "usage_instructions": "先呼叫 list_tables 與 describe_table，再用 run_query 查詢。"
}
```

`url` 用的是 compose 服務名 `mcp-mysql`，WeKnora 與它在同一個網路。它必須列在
WeKnora 的 `SSRF_WHITELIST_EXTRA` 裡，否則會被 SSRF 檢查擋掉：

```
SSRF_WHITELIST_EXTRA=...,host.docker.internal,mcp-mysql
```

註冊完之後測一下連線：

```bash
curl -X POST http://127.0.0.1:18081/api/v1/mcp-services/<id>/test -H "X-API-Key: <key>"
```

### 讓 agent 用得上

MCP 服務註冊了還不夠，agent 本身也要選它。`mcp_selection_mode` 留空等同於
`none`，MCP tool 根本不會註冊給模型。要在 agent 上設成：

```json
{
  "agent_mode": "smart-reasoning",
  "kb_selection_mode": "none",
  "mcp_selection_mode": "selected",
  "mcp_services": ["<mcp service id>"]
}
```

兩個容易踩到的點：

- 只有 `smart-reasoning` 會跑真正的 tool loop；`quick-answer` 只跑 RAG pipeline，
  MCP tool 永遠不會被呼叫。
- `smart-reasoning` 若綁了知識庫但沒有 `rerank_model_id` 就不會啟動；沒有綁知識庫
  則不需要 rerank。

---

## 安全設計

`run_query` 有五層防護：

1. **資料庫層** — 帳號只有 `SELECT` 與 `SHOW VIEW`，寫入與 DDL 一律被 MySQL 拒絕。
2. **動詞檢查** — 只接受 `SELECT` / `SHOW` / `DESCRIBE` / `EXPLAIN`；`WITH` 開頭的
   CTE 會解析出真正的主動詞再判斷。
3. **單一敘述** — 去掉註解與字串常值後若仍有 `;`，視為多敘述而拒絕。
4. **列數上限** — 沒有 `LIMIT` 就補上，超過上限的 `LIMIT` 會被改寫；回傳時再截到
   `max_rows`，並以 `truncated` 欄位誠實告知呼叫端「還有更多列」。
5. **逾時** — 每條查詢前 `SET SESSION MAX_EXECUTION_TIME`，超過 30 秒由伺服器中止。

另外還擋掉 `INTO OUTFILE` / `INTO DUMPFILE`（寫檔到伺服器）與 `FOR UPDATE`
（鎖列），HTTP 端點則要求 bearer token。

## 測試

```bash
uv run pytest          # 需要 .env 裡的資料庫；沒有資料庫時相關測試會自動 skip
uv run ruff check .
```

`tests/test_guard.py` 測的是純函式的護欄邏輯，不需要資料庫；`tests/test_tools.py`
會實際連資料庫，驗證 tool 回傳的內容與唯讀帳號確實寫不進去。
