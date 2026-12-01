# Spec Delta

## Purpose

定義 Chat BI 對外的唯一入口——問數工具的契約與生命週期：工具何時被註冊、輸入與輸出長什麼樣、模型能看到什麼，以及結果如何在用戶介面上呈現並在元件失效時降級。

## ADDED Requirements

### Requirement: 問數工具的輸入契約

問數工具 SHALL 接受使用者問題原文為必填輸入，並接受使用者已指定的語意模型識別碼與使用者明確但未寫在問題中的篩選條件為選填輸入；工具的參數描述 SHALL 宣告其自行完成語義召回、查詢生成、校驗與執行，並在遇到澄清時不得自行撰寫 SQL。

#### Scenario: 呼叫時只提供問題

- **WHEN** 代理以僅包含問題原文的參數呼叫問數工具
- **THEN** 工具 SHALL 執行完整的問數流程並回傳結果

#### Scenario: 帶入額外的篩選條件

- **WHEN** 代理以額外篩選條件呼叫問數工具
- **THEN** 系統 SHALL 將該條件併入查詢語意，SHALL NOT 忽略它

### Requirement: 問數工具的輸出契約

問數工具 SHALL 以成功狀態回傳結果，其資料內容 SHALL 包含結果狀態標記、中介表示、產出的物理 SQL、欄位清單、資料列、圖表建議、警告清單與耗時；需要澄清時 SHALL 以成功狀態回傳、帶有澄清狀態標記與提問文字，且 SHALL NOT 帶有資料列。

#### Scenario: 查詢成功

- **WHEN** 查詢成功執行
- **THEN** 回傳結果 SHALL 以成功狀態帶有資料列、欄位清單與圖表建議，並附上中介表示與物理 SQL

#### Scenario: 需要澄清

- **WHEN** 查詢無法確定語意
- **THEN** 回傳結果 SHALL 以成功狀態帶有澄清狀態標記與提問文字，且 SHALL NOT 帶有資料列

#### Scenario: 執行期發生未預期錯誤

- **WHEN** 工具執行期間發生未預期的錯誤
- **THEN** 回傳結果 SHALL 帶有失敗狀態與錯誤訊息，代理 SHALL 仍能繼續回答其他問題

### Requirement: 工具以平台級能力的方式註冊

問數工具 SHALL 以平台級能力註冊：SHALL NOT 進入可勾選工具清單，SHALL NOT 需要使用者逐次勾選；註冊 SHALL 為條件式——當功能旗標關閉、或該租戶沒有任何啟用中的語意模型時，工具 SHALL NOT 被註冊。

#### Scenario: 租戶有語意模型

- **WHEN** 功能旗標開啟且該租戶存在啟用中的語意模型
- **THEN** 工具 SHALL 被註冊進該次代理執行的可用工具集合

#### Scenario: 租戶沒有語意模型

- **WHEN** 該租戶不存在啟用中的語意模型
- **THEN** 工具 SHALL NOT 被註冊，模型 SHALL 完全看不到它

#### Scenario: 功能旗標關閉

- **WHEN** 功能旗標為關閉狀態
- **THEN** 工具 SHALL NOT 被註冊，且語義層管理端點 SHALL 回應未實作

#### Scenario: 過期的允許清單無法復活工具

- **WHEN** 先前的允許清單仍包含問數工具，但當前不滿足註冊條件
- **THEN** 工具 SHALL NOT 出現在可用工具集合中

### Requirement: 模型可見的結果內容

系統 SHALL 讓模型看到查詢的欄位與資料列，而不只是摘要文字；物理 SQL SHALL NOT 出現在提供給模型的內容中。

#### Scenario: 模型看到資料列

- **WHEN** 問數工具成功回傳資料列
- **THEN** 送給模型的內容 SHALL 包含欄位與資料列，SHALL NOT 只有摘要文字

#### Scenario: 物理 SQL 不進模型內容

- **WHEN** 組裝送給模型的內容
- **THEN** 物理 SQL SHALL NOT 出現在其中

### Requirement: 問數結果的呈現與降級

前端 SHALL 以結果卡片呈現問數結果：上半部為圖表（依圖表建議類型選擇折線圖、長條圖、數值卡或表格），下半部為資料表格，並可展開顯示 SQL、中介表示與警告；當卡片元件或型別分派失效時，系統 SHALL 退回顯示原始輸出文字。

#### Scenario: 卡片正常呈現

- **WHEN** 問數結果帶有圖表建議與資料列
- **THEN** 前端 SHALL 顯示對應的圖表與資料表格

#### Scenario: 圖表建議為表格

- **WHEN** 圖表建議類型為表格
- **THEN** 前端 SHALL 只顯示資料表格，SHALL NOT 繪製圖表

#### Scenario: 卡片元件失效時的降級

- **WHEN** 結果型別無法被卡片元件辨識
- **THEN** 前端 SHALL 退回顯示原始輸出文字，SHALL NOT 顯示空白

#### Scenario: 工具顯示名稱缺漏

- **WHEN** 工具顯示名稱對照表中沒有問數工具的名稱
- **THEN** 介面 SHALL 顯示工具的原始名稱，SHALL NOT 顯示空白或錯誤
