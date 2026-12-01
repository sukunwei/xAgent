# Spec Delta

## Purpose

定義 Chat BI 執行查詢時的安全邊界：物理 SQL 在送出前必須通過哪些結構與內容檢查、連線層如何限制資料庫可為、支援的方言範圍為何，以及在資料庫不支援必要功能時模組如何行為。

## ADDED Requirements

### Requirement: 物理 SQL 的結構性驗證

系統 SHALL 在執行前對物理 SQL 套用既有的 SQL 驗證機制，要求其為單一 SELECT 陳述句、不含子查詢、不含 CTE、不含系統欄位、不含危險函式、輸入長度在允許範圍內，且其使用的函式 SHALL 全部落在明確列出的允許清單內。

#### Scenario: 物理 SQL 通過驗證

- **WHEN** 渲染出的物理 SQL 為單一 SELECT、不含子查詢與 CTE，且所用函式皆在允許清單中
- **THEN** 系統 SHALL 允許該查詢進入執行階段

#### Scenario: 物理 SQL 含未列入允許清單的函式

- **WHEN** 物理 SQL 使用了不在允許清單中的函式
- **THEN** 系統 SHALL 拒絕執行該查詢並回報被拒絕的原因

#### Scenario: 驗證只施加於物理 SQL

- **WHEN** 語言模型產生的中間表示被送入驗證機制
- **THEN** 該表示 SHALL NOT 因為缺少資料表而被判為無效；中間表示的文法判定由專屬的解析器負責

### Requirement: 查詢目標表白名單與 schema 限定

系統 SHALL 以語意模型綁定的實體表作為查詢的唯一目標表，物理 SQL SHALL 使用未限定表名，並由連線層的搜尋路徑設定決定實際 schema；該 schema SHALL 必須落在數據源的允許清單內，且每次查詢 SHALL 只設定一個 schema。

#### Scenario: 查詢目標表不在白名單

- **WHEN** 物理 SQL 中的目標表不是該語意模型綁定的表
- **THEN** 系統 SHALL 拒絕執行該查詢

#### Scenario: schema 以未限定表名解析

- **WHEN** 查詢執行時，連線的搜尋路徑被設定為語意模型的 schema
- **THEN** 物理 SQL SHALL 以未限定表名解析到該 schema，SHALL NOT 使用 schema 限定名

### Requirement: 唯讀連線與逾時限制

系統 SHALL 以唯讀交易連線執行查詢，並設定陳述句逾時時間；連線的連線數 SHALL 受總量上限限制，超過上限時 SHALL 拒絕該次查詢而非無限擴張。

#### Scenario: 逾時的查詢

- **WHEN** 查詢執行時間超過設定的逾時上限
- **THEN** 系統 SHALL 中止該查詢並回報逾時，SHALL NOT 讓連線持續佔用

#### Scenario: 連線數達上限

- **WHEN** 進程內 BI 連線數已達總量上限
- **THEN** 系統 SHALL 拒絕該次查詢並回報連線資源不足

### Requirement: 結果行數限制

系統 SHALL 對查詢結果施加行數上限：查詢未指定上限時 SHALL 套用語意模型或數據源設定的上限；查詢指定的上限超過設定值時 SHALL 拒絕該查詢，SHALL NOT 靜默截斷。

#### Scenario: 未指定上限

- **WHEN** 渲染出的查詢沒有筆數上限子句
- **THEN** 系統 SHALL 以設定的行數上限補上並執行

#### Scenario: 指定的上限超過設定值

- **WHEN** 查詢要求的筆數上限大於設定的行數上限
- **THEN** 系統 SHALL 拒絕該查詢並說明超出上限，SHALL NOT 截斷後回傳

### Requirement: 方言支援邊界

系統 SHALL 只在已實作的方言上執行查詢；未被實作的方言 SHALL 回傳明確的不支援錯誤，SHALL NOT 以降級或近似的方式執行。

#### Scenario: 使用未實作的方言

- **WHEN** 數據源的方言未被實作（例如 MySQL 或 ClickHouse）
- **THEN** 系統 SHALL 回傳明確的不支援錯誤，SHALL NOT 產生可被誤解為正確結果的資料

#### Scenario: 中介表示不受方言影響

- **WHEN** 數據源的方言改變
- **THEN** 語言模型產生的中介表示之文法 SHALL NOT 改變；方言差異 SHALL 只體現在最終物理 SQL 的渲染

### Requirement: 不支援的資料庫環境下模組優雅停用

當執行環境的資料庫不支援語義層所需的向量與全文檢索擴充功能時，系統 SHALL 停用問數能力（不註冊問數工具、管理端點回應未實作），而 SHALL NOT 讓整個應用無法啟動或讓其他功能失效。

#### Scenario: 輕量版資料庫環境

- **WHEN** 應用在不支援必要擴充功能的資料庫上啟動
- **THEN** 應用 SHALL 正常啟動，問數工具 SHALL NOT 被註冊，且語義層管理端點 SHALL 回應未實作

#### Scenario: 語義層資料表不存在時的啟動

- **WHEN** 啟動時偵測到語義層的資料表不存在
- **THEN** 系統 SHALL 以停用狀態啟動，SHALL NOT 以錯誤中止啟動
