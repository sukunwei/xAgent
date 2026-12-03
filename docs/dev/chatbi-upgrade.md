# Chat BI 升級手冊

> 設計依據：`docs/dev/chat-bi-design.md` §6。
> 目標：`git pull upstream` 之後，Chat BI 仍然可用；壞掉的只會是 BI，不會是整個 WeKnora。

## 威脅分級

| 類別 | 觸發條件 | 影響 | 嚴重度 |
|---|---|---|---|
| **A. 遷移版本號衝突** | 上游新增 `migrations/versioned/000138_*.sql`，而 BI 也用了 000138 | **整個 WeKnora 無法部署**——golang-migrate 遇到重複版本會拒絕載入整個目錄 | ☠️ 致命 |
| **B. 編譯期破壞** | 上游改名／重構了我們編輯過的共用檔案 | `go build` / `go test` 失敗 → CI 紅燈 | ⚠️ 高（可偵測） |
| **C. 執行期行為漂移** | 上游改了工具註冊流程、`display_type` 分派、`allowedTools` 過濾 | 問數工具可能不再被註冊，或卡片不顯示——**靜默劣化** | ⚠️ 高（不易偵測） |
| **D. 資料庫 schema 漂移** | 上游改了 BI 會讀寫的既有表 | 查詢結果異常或執行期錯誤 | ⚠️ 中 |

**B 類是安全的**：編譯期失敗會擋住升級。真正危險的是 A 類與 C 類，對策的重心放在這兩類。

## 對策一：遷移完全獨立（對應 A 類）

BI 的遷移檔在 `migrations/bi/`，使用獨立的 `bi_schema_migrations` 版本表，**不進上游的 `migrations/versioned/`**。

```
migrations/
├── versioned/          # 上游的（000000 ~ 000137+）——我們一個檔案都不加
├── sqlite/             # 上游的
├── paradedb/           # 上游的
├── mysql/              # 上游的
└── bi/                 # ← 我們的，獨立目錄、獨立版本序號
    ├── 000001_bi_semantic_layer.up.sql / .down.sql
    └── 000002_bi_element_embedding.up.sql / .down.sql
```

檢查清單：

- [ ] `migrations/versioned/` 沒有新增與 `migrations/bi/` 相同編號的檔案。
- [ ] 上游沒有改動遷移 runner 的行為（`internal/database/migration.go`）。
- [ ] 上游沒有改動 `golang-migrate` 的版本。

驗證：

```bash
go test ./internal/chatbi/... -run Migration
```

（`internal/chatbi/migrate_test.go` 會驗證 BI 遷移可套用、可回滾，且版本表獨立。）

## 對策二：把共用檔案的編輯面壓到最小（對應 B 類）

BI 以**平台級工具**的方式接入（`search_memory` / `web_search` 的先例），
不進 `AvailableToolDefinitions`、不進 `DefaultAllowedTools`，由執行期條件注入。

必須編輯的共用檔案只有 6 個：

| 共用檔案 | 最小編輯 | 風險 |
|---|---|---|
| `internal/agent/tools/definitions.go` | 常數 `ToolBIQuery`，加入 `SwitchManagedTools()` | 低 |
| `internal/application/service/agent_service.go` | `withoutString` + 條件式 `append` + 一個 `case` | 中 |
| `internal/router/router.go` | `RegisterBIRoutes` + 一個 handler 欄位 | 低 |
| `internal/container/container.go` | 三個 `Provide` + 啟動時的 `chatbi.Setup` | 低 |
| `internal/modelcontext/tool_policy.go` | `"bi_query": {sourceOutput: true}` | 低 |
| `internal/modelcontext/model_output.go` | `case "bi_query"` 輸出欄位與資料列 | 低 |

**可降級**（漏了只影響顯示，不影響功能）：

| 檔案 | 漏了的後果 |
|---|---|
| `internal/agent/act.go` 的 `toolDisplayNames` | 顯示原始工具名 `bi_query` |
| `internal/im/tool_display.go` | IM 通道顯示原始工具名 |
| `frontend/src/views/chat/components/ToolResultRenderer.vue` 的分支 | 結果退回純文字（**不會空白**） |
| `frontend/src/types/tool-results.ts` | TypeScript 編譯錯誤（可快速修） |

### 錨點註解

每一處對共用檔案的改動都有標記：

```go
// ===== BEGIN WeKnora-ChatBI (二開) =====
// 這個 case 屬於二次開發的 Chat BI 模組，請勿在上游合併時刪除。
// 對應設計文件：docs/dev/chat-bi-design.md §5.2 / §6.3
// 若上游重構了工具註冊機制，請一併更新 contract_test.go。
case tools.ToolBIQuery:
    toolToRegister = tools.NewBIQueryTool(s.chatBIService, sessionID, chatModel)
// ===== END WeKnora-ChatBI (二開) =====
```

合併衝突時，這段會被標成 conflict，合併者一眼就知道它不是上游程式碼。

## 對策三：整合契約測試（對應 C 類）

這是整套策略中價值最高的一項：它把 C 類（靜默劣化）變成 B 類（編譯期失敗）。

`internal/chatbi/contract_test.go` 每次建置都跑，驗證：

| # | 測試 | 對應威脅 |
|---|---|---|
| 1 | 工具的 schema 與輸出契約 | C |
| 2 | 有語意模型時可問、沒有時不問 | C |
| 3 | 問題 → 中介表示 → 實體 SQL 的黃金比對 | B/C |
| 4 | Guard 黃金測試：實體 SQL 能通過 `utils.ValidateSQL` | B |
| 5 | 中介表示不會被送去 Guard | B |
| 6 | 時間 token 對照表 | B/C |
| 7 | 遷移獨立性 | A |

```bash
go test ./internal/chatbi/...
```

**第 4 項特別重要**：它是「我們對 `utils.ValidateSQL` 行為的假設」的可執行契約。
若上游改了驗證器，這個測試會立刻失敗並指出原因，而不是等到某天有人問數時才發現查詢被擋掉。

## 對策四：功能旗標與優雅降級（限制 C 類的爆炸半徑）

| 層級 | 機制 | 降級行為 |
|---|---|---|
| 模組總開關 | `CHATBI_ENABLED`（在 chatbi 套件內直接讀） | 關閉時不註冊工具、路由回 501 |
| 租戶層級 | 該租戶沒有 `bi_dataset` | 工具不註冊（模型完全看不到它） |
| 工具層級 | 執行期未預期的錯誤 | `ToolResult{Success:false}`，代理仍能回答其他問題 |
| 前端 | 卡片元件失效 | 退回原始輸出文字 |
| 前端 | label map 缺 `bi_query` | 顯示原始工具名 |

## 推送與上游的關係

| remote | 倉庫 | 用途 |
|---|---|---|
| `origin` | `sukunwei/xAgent` | 唯一的推送目標。所有分支都推這裡。 |
| `upstream` | `Tencent/WeKnora` | 只讀取（fetch）。**不推送。** |

本地已把 `upstream` 的推送位址設成 `DISABLED`：

```bash
git remote set-url --push upstream DISABLED
```

因此 `git push upstream ...` 會直接失敗，而 `git fetch upstream` 照常可用——
升級流程（合併上游、跑契約測試）不受影響。

## 升級流程

```bash
# 1. 取回上游
git fetch upstream && git rebase upstream/master

# 2. 編譯期把關（B 類在此被擋下）
go build ./... && go test ./...

# 3. 檢查遷移編號有沒有撞到
ls migrations/versioned | tail -5
ls migrations/bi

# 4. 契約測試把關（C 類在此被擋下）
go test ./internal/chatbi/...

# 5. 前端
cd frontend && pnpm build && pnpm test

# 6. 冒煙測試：用固定問題走一次完整流程
#    「上個月華北區各渠道的 GMV」

# 7. 若步驟 4 失敗：依錯誤訊息更新 chatbi 套件內的假設，
#    不要修改上游邏輯來遷就
```

## 衝突處理的原則

> **升級衝突一律在我們自己的檔案裡解，不改上游檔案來遷就我們。**

若發現某個上游改動讓 BI 無法在不修改上游的情況下繼續，那是一個訊號：
該依賴需要重新設計（例如改用 adapter 層），而不是在共用檔案裡打補丁。

常見情況與處理方式：

| 情況 | 處理方式 |
|---|---|
| 上游改了 `registerTools` 的流程 | 把我們的 `case` 改成新的註冊方式，並更新契約測試 #1 |
| 上游改了 `ToolResult` / `display_type` 協定 | 更新 `model_output.go` 的分支，並更新契約測試 #1 |
| 上游改了 `utils.ValidateSQL` 的選項集合 | 更新 `execute.go` 的 Guard 選項；契約測試 #4 會指出哪一條黃金 SQL 被拒 |
| 上游改了 tenant / RBAC 模型 | BI 的授權走既有的 `internal/application/access` 與 middleware，**不自己實作權限**，因此跟著上游走 |
| 上游改了 `pg_query_go` 版本 | 契約測試 #3 #4 會偵測 AST 或驗證行為的變動 |

## 部署與回滾

**部署**：設定 `CHATBI_ENABLED=true` 即啟用。

若服務的工作目錄不是程式庫根目錄，遷移檔會找不到：設定 `BI_MIGRATIONS_PATH`
指向 `migrations/bi` 的路徑即可（例如 `file:///opt/weknora/migrations/bi`）。

啟動時容器會：

1. 套用 `migrations/bi/` 的遷移（自己的版本表）。
2. 偵測部署是否支援問數（PostgreSQL + 擴充 + 表存在）。
3. 不支援時只記錄一行日誌，其餘功能照常。

**回滾**：

1. 把 `CHATBI_ENABLED` 設為 `false` → 問數能力立即停用（工具不註冊、路由回 501）。
2. 需要移除資料時，執行 `migrations/bi/000002_bi_element_embedding.down.sql` 與
   `migrations/bi/000001_bi_semantic_layer.down.sql`。因為版本表是獨立的，
   回退語意層不影響上游的 `schema_migrations`。
