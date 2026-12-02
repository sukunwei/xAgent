# Design

## Context

現況（已於 `docs/dev/chat-bi-design.md` 與前一變更 `add-chat-bi-module` 定義）：

- 後端 `internal/application/service/chatbi/chart.go` 的 `RecommendChart` 依語意規則推薦圖表類型，並把兩條軸以**欄位名**送出（`x` / `y` 與顯示名）。前一變更已把「依欄位位置取軸」的 bug 修掉。
- 前端 `frontend/src/views/chat/components/tool-results/biChart.ts` 只負責把軸解析成資料與依類型畫圖（echarts）；`BiQueryResult.vue` 畫卡片。
- 語意模型裡已有 `bi_metric.data_format`（如 `#,##0.00`）與 `bi_metric.unit`（如 `元`），**從未被使用**。
- SuperSonic 的做法（`webapp/packages/chat-sdk/src/components/ChatMsg/`）：語意層給每個欄位一個 `showType`（DATE / CATEGORY / NUMBER），前端依資料形狀在 `index.tsx` 選圖表（METRIC_CARD / TABLE / METRIC_TREND / METRIC_PIE / METRIC_BAR），互動在各自的圖表元件裡（圖例 `selectedMode`、tooltip 依 `dataFormatType` 格式化、`useExportByEcharts` 匯出 PNG、數值卡 `SwapOutlined` 切換、`FilterSection` 顯示條件）。

前端已有 echarts 6（tree-shaking 的 `echarts/core`），只 import 了 Bar/Line/Grid/Legend/Tooltip/Title/Canvas；**餅圖需要再加 `PieChart`**。

## Goals / Non-Goals

**Goals:**

- 圖表種類跟著資料的形狀走，而不是只看查詢的意圖。
- 圖上的數字是**指標口徑下的樣子**（千分位、小數位、百分比、單位），不是原值。
- 圖可互動：圖例切換、tooltip、匯出 PNG、數值卡切換原始值。
- 卡片說明這次查詢用了哪些條件。
- 後端仍然**不畫圖**：只送形狀。

**Non-Goals:**

- 同比／環比的比較列（語意模型本期不計算漲幅，問到會澄清）。
- 行動裝置的資料點上限差異（SuperSonic 有；我們一律用桌面上限）。
- 下鑽（點圖上某一點再查一次）、圖表組態面板、圖表另存為語意模型。
- 把 SuperSonic 的 React 元件搬過來——我們是 Vue，只取它的**行為**。

## Decisions

### D1. 圖表種類由前端依形狀決定，後端的推薦降為預設

後端仍依語意規則推薦（時間維度 → 折線、單一分類維度 → 長條、單一指標 → 數值卡、其餘 → 表格），前端再依**資料形狀**修正。

**為什麼要兩層：** 語意規則看的是查詢的意圖（「按月看趨勢」），形狀規則看的是資料本身（八個非負的類別值畫餅圖比畫長條好、五十個類別值畫長條會變成毛刺）。只用其中一層都會畫出不好的圖：只用語意規則，單一分類維度永遠是長條圖，不管資料點是三個還是三百個；只用形狀規則，「按月看趨勢」在資料點少時會變成餅圖，違背心裡。

**替代方案：** 全部交給後端（前端只畫）——前端拿不到「資料點數」與「值是否非負」以外的資訊也無妨，但後端要多一份「資料形狀」的規則副本；而且行動裝置的差異無法做。

### D2. 兩條軸依「欄位角色 + 欄位名」解析

後端在圖表建議裡多送兩個角色：`x_role`（`time` / `category`）與 `y_role`（`metric`）。前端依角色與**欄位名**解析索引，SHALL NOT 依位置。

**為什麼要角色：** SuperSonic 的 `showType` 就是這件事。前端要知道某一欄是「時間」才能畫趨勢、知道某一欄是「數值」才能畫長條；只有欄位名不夠。

**替代方案：** 前端從欄位名猜（「看起來像日期的」）。

**為什麼不改表：** 加結構化的 `data_format_type`（number/percent/decimal）與小數位欄位會動遷移、管理頁與 API；現有的 `data_format` 已經能表達「千分位 + 兩位小數 + 百分比」這三種，前端解析它就夠了。

**取捨：** `data_format` 是自由文字，格式寫錯時前端只能退回原值顯示。這比新增欄位更弱，但本期不值得為它動 schema。

### D4. 數字格式的解析規則

前端把 `data_format` 解析成三件事：**小數位**（小數點後的位數，預設 0）、**千分位**（格式裡有 `#,##0` 就開）、**百分比**（格式以 `%` 結尾就開，並依 `needMultiply100` 的慣例乘 100）。單位直接接在格式化後的數字後面。

**為什麼不支援 Excel 格式的全部：** 完整的格式語言（日期、條件段、填充符）超出需要；我們只需要三種數字形狀。

**數值卡的大數字：** 一萬以上顯示為「X.X 萬」、一億以上顯示為「X.X 億」（SuperSonic 的 `formatNumberWithCN`）；圖上的 tooltip 不做這個縮寫（tooltip 要精確值）。

### D5. 互動寫在 echarts 的 option 裡，不另做元件

圖例切換是 echarts legend 的 `selectedMode`（預設即可點）；tooltip 的 formatter 是一個函式，讀 `value_format` 格式化。

**圖例列的是系列，不是類別：** legend 的 `data` 要填**系列本身**——折線與長條填指標名（`成交總額`），餅圖填各塊的名稱（`north` / `south` / `central`）。填橫軸的值（類別）會讓 echarts 找不到對應的系列而**完全不畫圖例**：類別不是能切換的系列，切了也沒東西可切。

**為什麼不另做元件：** 這幾個互動都是 echarts 內建能力，包一層只會多一份狀態同步。

### D6. 匯出 PNG 用 echarts 的 `getConnectedDataURL`

工具列放一個下載按鈕，呼叫 `chart.getConnectedDataURL({ type: 'png', pixelRatio: 2, backgroundColor: '#fff' })`，再以 `<a download>` 觸發下載，檔名取問題或指標名。

**背景色寫死白色：** 匯出的圖是給人貼到簡報裡的，深色介面下匯出 shouldn’t 跟著變黑。

### D7. 數值卡的原始值切換

數值卡上的數字可點擊，在「格式化」與「原始值」之間切換（SuperSonic 的 `SwapOutlined`）。原始值 = 結果列中該指標欄位的值，不做任何格式化。

### D8. 條件清單由服務端組

前端沒有語意模型，不知道「這個指標的口徑是 `status = 'PAID'`」。服務端在圖表建議裡附上條件清單（維度 + 值 + 指標口徑），前端只負責顯示。

**條件從哪裡來：** 修正後的計畫（維度條件）＋ 展開後的指標口徑（`resolveMetricScope` 已在 renderer 算出）。

### D9. 資料點上限採桌面上限

SuperSonic 行動裝置用 5 點、桌機用 10（餅圖）與 50（長條）；我們一律用 10 與 50。

**取捨：** 行動裝置上 10 點的餅圖會擠，但本期的卡片本來就以桌面閱讀為主；真要分裝置，前端看 `window.innerWidth` 就行，規則表不必先做兩套。

### D10. 不做同比／環比

SuperSonic 的數值卡有一列同比／環比。我們的語意模型本期不計算漲幅，問到會澄清——若卡片上突然出現漲幅，那個數字就是假的。

## Risks / Trade-offs

- **前後端兩套選圖規則可能打架** → 前端的規則是**上位**規則：它只能在語意規則允許的類型裡選（長條可以變餅圖或表格，折線不會變餅圖）。實作上，前端以「推薦的類型 + 形狀條件」決定，且兩邊的規則表都寫在同一個 `biChart.ts` 的註解裡，讓後端的推薦與前端的修正一眼看得出關係。
- **`data_format` 是自由文字** → 解析不出來時退回原值顯示，並在卡片上不顯示單位（而不是顯示錯的單位）。
- **餅圖在類別很多時不可讀** → 資料點上限（10）就是這道防線；超過就畫長條或表格。
- **匯出的 PNG 與介面主題不一致** → 匯出固定白底，這是刻意的（貼到簡報用）。
- **兩條軸的欄位可能在結果裡不存在**（模型寫了別的欄位）→ 前端退回表格，不畫空圖。
