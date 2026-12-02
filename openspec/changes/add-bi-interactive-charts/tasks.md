# Tasks

實作順序：後端先把圖表建議送齊（前端才有東西可畫）→ 前端依形狀選圖與互動 → 最後補翻譯與驗證。

## 1. 後端：圖表建議送齊欄位角色、格式與條件

- [x] 1.1 `chatbi/chart.go` 的 `ChartSpec` 加上 `x_role`（`time` / `category`）、`y_role`（`metric`）、`value_format`（`bi_metric.data_format`）、`value_unit`（`bi_metric.unit`）與 `filters`（條件清單） — 驗證：合約測試斷言建議裡有角色與格式
- [x] 1.2 `RecommendChart` 依語意模型填角色：維度是時間維度時 `x_role=time`，否則 `category`；指標是 `y_role=metric` — 驗證：單元測試覆蓋時間維度、分類維度與數值卡三種情形
- [x] 1.3 組裝條件清單：修正後計畫的維度條件（維度顯示名與值）＋ 展開後的指標口徑；沒有條件時回空清單 — 驗證：單元測試確認條件清單的內容與沒有條件時為空
- [x] 1.4 澄清結果不帶圖表的軸與條件 — 驗證：合約測試確認澄清結果的圖表建議沒有軸

## 2. 前端：依資料形狀選圖表

- [x] 2.1 `biChart.ts` 新增形狀規則：單一指標單列 → 數值卡；沒有指標或多個分類維度 → 表格；有時間欄位且單一指標 → 折線；單一分類維度、單一指標、值皆非負且不超過 10 點 → 餅圖；單一分類維度、單一指標且不超過 50 點 → 長條；其餘 → 表格 — 驗證：單元測試逐條覆蓋六種形狀
- [x] 2.2 形狀規則只在後端推薦的類型範圍內修正（長條可變餅圖或表格，折線不變） — 驗證：單元測試斷言推薦折線時資料形狀不會改成餅圖
- [x] 2.3 兩條軸依角色與欄位名解析，找不到欄位時不畫圖 — 驗證：沿用既有「欄位缺漏時不畫圖」的測試並補上角色

## 3. 前端：數字格式化

- [x] 3.1 `biChart.ts` 解析 `value_format`：小數位、千分位、百分比三種 — 驗證：單元測試以 `#,##0.00`、`0.0%` 與無格式三種輸入斷言輸出
- [x] 3.2 格式化後的數字附上單位；解析不出格式時退回原值且不顯示單位 — 驗證：單元測試確認退回行為
- [x] 3.3 數值卡的大數字以中文萬／億顯示，tooltip 不用縮寫 — 驗證：單元測試以 12345 與 123456789 斷言

## 4. 前端：互動

- [x] 4.1 `BiQueryResult.vue` 的圖表加入可點擊的圖例與依格式化的 tooltip — 驗證：元件測試斷言 option 裡有圖例的 `selectedMode` 與 tooltip 的 formatter
  - 瀏覽器實測發現：圖例原本填的是橫軸的值（類別），echarts 因此找不到對應的系列而**不畫任何圖例**；改成填系列本身（折線／長條填指標名，餅圖填各塊的名稱）後，圖例才出現且可點擊切換
- [x] 4.2 加入匯出 PNG 的按鈕（`getConnectedDataURL`，白底、pixelRatio 2），沒有圖表時不顯示 — 驗證：元件測試斷言按鈕的有無
- [x] 4.3 數值卡的數字可點擊切換格式化與原始值 — 驗證：元件測試斷言切換後的文字
- [x] 4.4 卡片列出圖表建議帶來的條件；沒有條件時不顯示該區塊 — 驗證：元件測試以有條件與無條件兩種資料斷言
- [x] 4.5 圖表改用 echarts 的 `PieChart`，並在 `echarts.use` 註冊 — 驗證：`pnpm build` 通過且型別檢查無錯

## 5. 型別、翻譯與文件

- [x] 5.1 `frontend/src/types/tool-results.ts` 的 `BiQueryChart` 加上角色、格式、單位與條件的型別 — 驗證：型別檢查通過
- [x] 5.2 六個語系補上圖表的字串（圖例、匯出、原始值、條件區塊、圖表種類的無障礙說明） — 驗證：`pnpm check-i18n` 通過
- [x] 5.3 `docs/dev/chatbi-api.md` 說明圖表建議多了哪些欄位，以及前端如何依形狀修正 — 驗證：文件中的欄位與實作一致

## 6. 驗證

- [x] 6.1 跑後端與前端的完整測試 — 驗證：`go test ./...`（受環境限制的套件另以容器驗證）與 `pnpm test` 全綠
  - 後端：`internal/chatbi`、`internal/application/service/chatbi`、`handler/bi`、`repository`、`modelcontext`、`agent/tools` 全綠
  - 前端：3103 個測試，0 失敗（1 個 skip）；`pnpm build` 通過
- [x] 6.2 瀏覽器實測：以「各月的成交總額」（折線）與「各地區的成交總額」（餅圖）兩題，確認圖表的種類、兩條軸、數字格式、圖例切換與匯出 — 驗證：畫面截圖與結果 payload 一致
  - 畫面截圖：`evidence/line-chart.png`、`evidence/line-chart-legend-off.png`、`evidence/pie-chart.png`、`evidence/pie-chart-legend-off.png`、`evidence/pie-chart-tooltip.png`
  - 折線圖：橫軸＝`created_at`（時間角色），縱軸＝`gmv`（指標角色），tooltip 顯示 `3,000.00 元`；點圖例的「成交總額」後折線消失、其餘不變
  - 餅圖：三個非負的分類值（north / south / central）畫成餅圖，tooltip 顯示 `north: 6,000.00 元`；點掉圖例的 south 後該塊消失
  - 匯出：兩張圖都能下載白底 PNG（檔名取指標名 `成交總額.png`）
  - 卡片另列出這次查詢的條件（`口徑：status = 'PAID'`）與資料表格
