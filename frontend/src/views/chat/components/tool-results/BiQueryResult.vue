<template>
  <div class="bi-query-display">
    <!-- The chart, when the result has a shape worth drawing. -->
    <div v-if="chartType !== 'table'" class="chart-container">
      <!-- A single number is shown as a number, not as a chart. -->
      <div v-if="chartType === 'kpi'" class="kpi-value">
        <span class="kpi-number" :title="t('chat.biRawValue')" @click="toggleRawValue">
          {{ kpiText }}
        </span>
        <span v-if="chartSpec?.y_label" class="kpi-label">{{ chartSpec.y_label }}</span>
        <span v-if="chartSpec?.value_unit" class="kpi-unit">{{ chartSpec.value_unit }}</span>
      </div>
      <template v-else-if="chartData">
        <div ref="chartElement" class="chart-canvas"></div>
        <div class="chart-actions">
          <t-button size="small" variant="text" @click="exportChart">
            {{ t('chat.biExportImage') }}
          </t-button>
        </div>
      </template>
    </div>

    <!-- The conditions the query looked at. -->
    <div v-if="filters.length > 0" class="bi-filters">
      <span class="bi-filters-label">{{ t('chat.biFilters') }}</span>
      <span v-for="(filter, index) in filters" :key="index" class="bi-filter">
        {{ filter.label }}：{{ filter.value }}
      </span>
    </div>

    <!-- The rows. -->
    <div v-if="hasRows" class="results-table-container">
      <table class="results-table">
        <thead>
          <tr>
            <th v-for="column in columns" :key="column">{{ column }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, index) in rows" :key="index">
            <td v-for="(cell, cellIndex) in row" :key="cellIndex">
              {{ formatValue(cell) }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-else class="no-results">
      {{ $t('chat.biNoData') }}
    </div>

    <!-- The warnings the pipeline left behind. -->
    <ul v-if="warnings.length > 0" class="bi-warnings">
      <li v-for="(warning, index) in warnings" :key="index">{{ warning }}</li>
    </ul>

    <!-- The statements, for the person who wants to check the work. -->
    <details v-if="hasDetails" class="bi-details">
      <summary>{{ $t('chat.biDetails') }}</summary>
      <div v-if="data.s2sql" class="bi-statement">
        <span class="bi-statement-label">{{ $t('chat.biS2SQL') }}</span>
        <pre>{{ data.s2sql }}</pre>
      </div>
      <div v-if="data.sql" class="bi-statement">
        <span class="bi-statement-label">{{ $t('chat.biSQL') }}</span>
        <pre>{{ data.sql }}</pre>
      </div>
    </details>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import * as echarts from 'echarts/core';
import { BarChart, LineChart, PieChart } from 'echarts/charts';
import {
  GridComponent,
  LegendComponent,
  TitleComponent,
  TooltipComponent
} from 'echarts/components';
import { CanvasRenderer } from 'echarts/renderers';
import type { BiQueryData } from '@/types/tool-results';
import {
  chartSeries,
  formatCompactCN,
  formatValueByFormat,
  kpiValue,
  parseValueFormat,
  resolveChartType
} from './biChart';

echarts.use([
  BarChart,
  LineChart,
  PieChart,
  GridComponent,
  LegendComponent,
  TitleComponent,
  TooltipComponent,
  CanvasRenderer
]);

interface Props {
  data: BiQueryData;
}

const props = defineProps<Props>();
const { t } = useI18n();

const chartElement = ref<HTMLElement | null>(null);
let chart: echarts.ECharts | null = null;

const columns = computed<string[]>(() => props.data?.columns ?? []);

// The backend sends the rows as lists, in the order of the columns.
const rows = computed<any[][]>(() => props.data?.rows ?? []);
const hasRows = computed(() => rows.value.length > 0);
const warnings = computed<string[]>(() => props.data?.warnings ?? []);
// The chart to draw: the recommendation, refined by the shape of the data.
const chartType = computed(() =>
  resolveChartType(chartSpec.value, columns.value, rows.value)
);
// The chart the backend recommended, if there is one.
const chartSpec = computed(() => props.data?.chart);
// The series of the chart, or nothing when the chart cannot be drawn.
//
// The axes are named after the columns they read, so the columns of the
// result decide where the labels and the values come from.
const chartData = computed(() =>
  chartSeries(chartSpec.value, columns.value, rows.value, formatValue)
);
// The conditions the query used.
const filters = computed(() => chartSpec.value?.filters ?? []);
// The number format of the metric, read from the pattern it carries.
const valueFormat = computed(() => parseValueFormat(chartSpec.value?.value_format));
// Whether the number card shows the raw value instead of the formatted one.
const showRawValue = ref(false);
const hasDetails = computed(() => Boolean(props.data?.s2sql || props.data?.sql));

// The number on the card.
//
// A card is read at a glance: a large number reads as "1.3 萬" rather than
// as thirteen thousand point zero zero. The exact value is one click away,
// and the tooltip of the chart always keeps the precise number.
const kpiText = computed(() => {
  const value = kpiValue(chartSpec.value, columns.value, rows.value);
  if (value === undefined) {
    return '';
  }
  if (showRawValue.value) {
    return formatValue(value);
  }
  const unit = chartSpec.value?.value_unit;
  const numeric = Number(value);
  if (Number.isFinite(numeric) && Math.abs(numeric) >= 10000) {
    const compact = formatCompactCN(numeric);
    return unit ? `${compact} ${unit}` : compact;
  }
  return formatValueByFormat(value, valueFormat.value, unit);
});

// toggleRawValue switches the number card between the formatted number and
// the raw value.
const toggleRawValue = () => {
  showRawValue.value = !showRawValue.value;
};

// exportChart saves the chart as a PNG.
//
// The background is white on purpose: the picture goes into a document, not
// into the dark interface.
const exportChart = () => {
  if (!chart) {
    return;
  }
  const url = chart.getConnectedDataURL({
    type: 'png',
    pixelRatio: 2,
    backgroundColor: '#fff'
  });
  const link = document.createElement('a');
  link.href = url;
  link.download = `${chartSpec.value?.y_label || 'chart'}.png`;
  link.click();
};

const formatValue = (value: any): string => {
  if (value === null || value === undefined) {
    return t('chat.nullValuePlaceholder');
  }
  if (typeof value === 'object') {
    return JSON.stringify(value);
  }
  return String(value);
};

// drawChart renders the chart of the result.
//
// The chart is drawn from the rows that are already in the payload; the
// component never asks the server for more.
const drawChart = async () => {
  await nextTick();
  const series = chartData.value;
  if (!series || !chartElement.value) {
    // The chart cannot be drawn: the table below is the result.
    chart?.dispose();
    chart = null;
    return;
  }
  if (!chart) {
    chart = echarts.init(chartElement.value);
  }
  const isPie = series.type === 'pie';
  chart.setOption({
    // The legend toggles a series: clicking one takes it off the chart.
    //
    // The items are the series themselves — the metric for a line or a bar,
    // the slices for a pie. Listing the horizontal axis' values here would
    // give a legend of categories, and a category is not a series that can
    // be switched off.
    legend: {
      type: 'scroll',
      selectedMode: true,
      data: isPie ? series.labels : series.name ? [series.name] : []
    },
    tooltip: {
      trigger: isPie ? 'item' : 'axis',
      formatter: (params: any) => tooltipText(params, series)
    },
    ...(isPie
      ? {}
      : { grid: { left: 48, right: 16, top: 24, bottom: 60 } }),
    ...(isPie
      ? {}
      : {
          xAxis: { type: 'category', data: series.labels },
          yAxis: { type: 'value' }
        }),
    series: [
      {
        name: series.name,
        type: series.type,
        data: isPie
          ? series.labels.map((label, index) => ({
              name: label,
              value: series.data[index]
            }))
          : series.data,
        ...(isPie ? { radius: ['40%', '70%'], avoidLabelOverlap: false } : { smooth: true })
      }
    ]
  });
};

// tooltipText writes the value of a data point the way the metric means it.
//
// The chart shows the number in the metric's own format, so a share reads as
// a percentage and an amount reads with its unit.
const tooltipText = (params: any, series: { labels: string[]; data: number[] }) => {
  const index = Array.isArray(params) ? params[0]?.dataIndex : params?.dataIndex;
  const value = index !== undefined ? series.data[index] : params?.value;
  const name = Array.isArray(params) ? params[0]?.axisValue : params?.name;
  const formatted = formatValueByFormat(value, valueFormat.value, chartSpec.value?.value_unit);
  return name ? `${name}: ${formatted}` : formatted;
};

const resizeChart = () => {
  chart?.resize();
};

onMounted(() => {
  drawChart();
  window.addEventListener('resize', resizeChart);
});

onBeforeUnmount(() => {
  window.removeEventListener('resize', resizeChart);
  chart?.dispose();
  chart = null;
});

watch(
  () => props.data,
  () => {
    drawChart();
  }
);
</script>

<style lang="less" scoped>
.bi-query-display {
  font-size: var(--app-text-md);
  color: var(--td-text-color-primary);
}

.chart-container {
  margin-bottom: 16px;
  padding: 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
}

.chart-canvas {
  width: 100%;
  height: 260px;
}

.chart-actions {
  display: flex;
  justify-content: flex-end;
  margin-top: 4px;
}

.bi-filters {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: baseline;
  margin-bottom: 12px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.bi-filters-label {
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.bi-filter {
  padding: 2px 8px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
}

.kpi-value {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  padding: 12px 0;
}

.kpi-number {
  font-size: 32px;
  font-weight: 600;
  color: var(--td-brand-color);
  cursor: pointer;
}

.kpi-unit {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.kpi-label {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.results-table-container {
  overflow-x: auto;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
}

.results-table {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--app-text-sm);

  thead {
    background: var(--td-bg-color-secondarycontainer);
    border-bottom: 2px solid var(--td-component-stroke);

    th {
      padding: 10px 12px;
      text-align: left;
      font-weight: 600;
      color: var(--td-text-color-primary);
      white-space: nowrap;
    }
  }

  tbody {
    tr {
      border-bottom: 1px solid var(--td-component-stroke);

      &:hover {
        background: var(--td-bg-color-secondarycontainer);
      }
    }

    &:last-child {
      border-bottom: none;
    }

    td {
      padding: 10px 12px;
      color: var(--td-text-color-primary);
      vertical-align: top;
      max-width: 400px;
      overflow: hidden;
      text-overflow: ellipsis;
    }
  }
}

.no-results {
  padding: 32px;
  text-align: center;
  color: var(--td-text-color-placeholder);
  font-style: italic;
  background: var(--td-bg-color-secondarycontainer);
  border-radius: var(--app-radius-sm);
  border: 1px solid var(--td-component-stroke);
}

.bi-warnings {
  margin: 12px 0 0;
  padding-left: 20px;
  font-size: var(--app-text-sm);
  color: var(--td-warning-color);
}

.bi-details {
  margin-top: 12px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);

  summary {
    cursor: pointer;
  }
}

.bi-statement {
  margin-top: 8px;

  .bi-statement-label {
    font-weight: 600;
  }

  pre {
    margin: 4px 0 0;
    padding: 8px;
    overflow-x: auto;
    border-radius: var(--app-radius-xs);
    background: var(--td-bg-color-secondarycontainer);
    font-size: var(--app-text-sm);
    white-space: pre-wrap;
    word-break: break-all;
  }
}
</style>
