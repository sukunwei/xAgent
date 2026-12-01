# Spec Delta

## Purpose

定義 Chat BI 的語義層：使用者如何登錄外部業務資料庫、如何描述一個可問數的語義模型（dataset）、指標（metric）與維度（dimension），以及這些描述在寫入時必須通過的校驗與索引重建行為。語義層是整套問數能力的唯一口徑真相來源。

## ADDED Requirements

### Requirement: 數據源登錄與憑證保護

系統 SHALL 允許租戶管理員登錄外部業務資料庫連線，包含名稱、方言、主機、埠、資料庫名稱、使用者帳密、SSL 模式與允許查詢的 schema 白名單；連線密碼 SHALL 以 AES-GCM 加密儲存，且 SHALL NOT 以明文形式回應或儲存。

#### Scenario: 建立數據源並加密密碼

- **WHEN** 管理員以明文密碼建立數據源
- **THEN** 系統將密碼加密後儲存，且 API 回應與資料庫中都不出現明文密碼

#### Scenario: 加密金鑰缺失時拒絕寫入

- **WHEN** 系統無法取得有效的加密金鑰（`SYSTEM_AES_KEY` 缺失或長度不符）
- **THEN** 系統 SHALL 回應 400 並且不寫入該筆數據源記錄，且不因此讓整個應用啟動失敗

#### Scenario: 對未啟用白名單的 schema 查詢

- **WHEN** 一個查詢的目標 schema 不在該數據源的 `allowed_schemas` 白名單內
- **THEN** 系統 SHALL 拒絕執行該查詢並回報明確錯誤

### Requirement: 語義模型綁定實體表

系統 SHALL 允許建立語義模型（dataset），將其綁定到一個數據源與一張實體表，並記錄顯示名、技術名、主題域、主鍵、分區時間欄位、預設時間區間與行數上限；同一租戶內的 dataset 技術名 SHALL 唯一。

#### Scenario: 建立 dataset 並綁定資料表

- **WHEN** 管理員建立一個 dataset，指定數據源、表名與 schema
- **THEN** 系統儲存該綁定，且查詢時以該表作為唯一的 FROM 目標

#### Scenario: 技術名重複

- **WHEN** 同一租戶下已存在相同 `biz_name` 的 dataset（且未被軟刪除）
- **THEN** 系統 SHALL 拒絕建立並回報名稱衝突

### Requirement: 指標口徑的定義與唯一來源

系統 SHALL 允許定義指標，包含顯示名、技術名、類型（`ATOMIC` / `DERIVED`）、定義方式（`MEASURE` / `METRIC`）、聚合函數、聚合表達式、口徑過濾條件、單位、顯示格式與別名；聚合函數與口徑 SHALL 只存在於指標定義中，語意模型的問題描述 SHALL NOT 自帶聚合。

#### Scenario: 定義一個帶口徑的原子指標

- **WHEN** 管理員定義指標 `gmv` 為 `MEASURE`、聚合 `SUM`、表達式 `amount`、口徑 `status = 'PAID'`
- **THEN** 系統儲存該定義，且該指標在查詢時以 `SUM(amount)` 渲染並套用該口徑

#### Scenario: 別名含逗號

- **WHEN** 管理員為指標設定別名陣列 `["成交金額, 含稅", "銷售額"]`
- **THEN** 系統 SHALL 逐項儲存兩個別名，不因逗號而拆成多個別名

#### Scenario: 派生指標引用不存在的指標

- **WHEN** 管理員定義 `METRIC` 型指標，其表達式引用了同一 dataset 中不存在的指標技術名
- **THEN** 系統 SHALL 拒絕寫入並指出不存在的指標

### Requirement: 維度定義與值域映射

系統 SHALL 允許定義維度，包含顯示名、技術名、維度類型、語意類型、物理表達式、資料型別、時間粒度、別名與值域映射；值域映射 SHALL 同時支援「維度值 → 物理值」與「別名 → 維度值」兩種方向，且 SHALL 以 JSON 物件而非逗號分隔字串儲存。

#### Scenario: 維度值域把別名對應到物理值

- **WHEN** 維度的值域映射為 `{"華北": ["north", "華北區"], "north": "north"}`
- **THEN** 使用者說「華北」或「華北區」時，系統 SHALL 皆解析為物理值 `north`

#### Scenario: 值域映射為空時原樣下推

- **WHEN** 某維度的值域映射為空物件
- **THEN** 使用者提供的字面值 SHALL 原樣下推至物理 SQL，不被拒絕

### Requirement: 建模期校驗拒絕不安全的口徑定義

系統 SHALL 在寫入指標時校驗其定義：`MEASURE` 的表達式 SHALL NOT 含聚合函數；`METRIC` 的表達式 SHALL NOT 含聚合函數且引用之指標 SHALL 存在於同一 dataset；口徑過濾條件 SHALL NOT 含子查詢、多語句或 JOIN，且其函數 SHALL 落在允許清單；指標之間的引用圖 SHALL NOT 存在循環。

#### Scenario: 表達式含聚合函數

- **WHEN** 管理員把 `MEASURE` 指標的表達式設為 `SUM(amount)`
- **THEN** 系統 SHALL 拒絕寫入並說明聚合應由指標的聚合欄位指定

#### Scenario: 指標循環引用

- **WHEN** 管理員讓指標 A 的表達式引用指標 B，而 B 又引用 A
- **THEN** 系統 SHALL 拒絕寫入並指出循環路徑

#### Scenario: 口徑含子查詢

- **WHEN** 管理員把口徑過濾條件設為 `id IN (SELECT id FROM orders)`
- **THEN** 系統 SHALL 拒絕寫入

### Requirement: 語義元素索引的建立與重建

系統 SHALL 為每個指標與維度產生一句自然語言描述並向量化，寫入專屬的語義元素索引表，同時建立以該描述為欄位之全文檢索索引；向量索引 SHALL 以實際的向量維度建立，SHALL NOT 將維度寫死在資料庫遷移中。

#### Scenario: 重建索引

- **WHEN** 管理員呼叫 dataset 的重建索引端點
- **THEN** 系統重新產生全部指標與維度的描述與向量，並重建對應的向量與全文檢索索引

#### Scenario: 遷移不寫死向量維度

- **WHEN** 系統部署語義元素索引的資料庫遷移
- **THEN** 遷移只建立資料表與全文檢索索引，SHALL NOT 建立維度為固定值的向量索引

#### Scenario: 換用不同的向量模型

- **WHEN** 租戶的預設向量模型變更，而既有索引列記錄的模型與之不符
- **THEN** 系統 SHALL 拒絕使用這些向量進行檢索，並要求重新建立索引

### Requirement: 語義層資料的租戶隔離

系統 SHALL 為所有語義層資料記錄租戶識別，且讀取與寫入 SHALL 一律帶有租戶條件；跨租戶的存取 SHALL NOT 發生。

#### Scenario: 讀取其他租戶的 dataset

- **WHEN** 租戶 A 的使用者以租戶 B 的 dataset 識別碼發出請求
- **THEN** 系統 SHALL 回應找不到該資源，SHALL NOT 回傳租戶 B 的資料內容

### Requirement: 語意模型關係的儲存與使用範圍

系統 SHALL 允許儲存語意模型之間的關係與連接條件，以支援後續的跨模型查詢；在本期支援範圍內，關係記錄 SHALL NOT 被用於產生查詢的 JOIN。

#### Scenario: 儲存模型關係

- **WHEN** 管理員建立兩個 dataset 之間的 inner join 關係與連接條件
- **THEN** 系統儲存該關係，且執行查詢時 SHALL NOT 依此產生 JOIN
