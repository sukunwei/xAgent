<template>
  <div class="bi-query-display">
    <!-- The chart, when the result has a shape worth drawing. -->
    <div v-if="chartType !== 'table'" class="chart-container">
      <!-- A single number is shown as a number, not as a chart. -->
      <div v-if="chartType === 'kpi'" class="kpi-value">
        <span class="kpi-number">{{ kpiText }}</span>
        <span v-if="chartSpec?.y_label" class="kpi-label">{{ chartSpec.y_label }}</span>
      </div>
      <div v-else-if="chartData" ref="chartElement" class="chart-canvas"></div>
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
import { BarChart, LineChart } from 'echarts/charts';
import {
  GridComponent,
  LegendComponent,
  TitleComponent,
  TooltipComponent
} from 'echarts/components';
import { CanvasRenderer } from 'echarts/renderers';
import type { BiQueryData } from '@/types/tool-results';
import { chartSeries, kpiValue, resolveChartType } from './biChart';

echarts.use([
  BarChart,
  LineChart,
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
const chartType = computed(() => resolveChartType(props.data?.chart));
// The chart the backend recommended, if there is one.
const chartSpec = computed(() => props.data?.chart);
// The series of the chart, or nothing when the chart cannot be drawn.
//
// The axes are named after the columns they read, so the columns of the
// result decide where the labels and the values come from.
const chartData = computed(() =>
  chartSeries(chartSpec.value, columns.value, rows.value, formatValue)
);
const hasDetails = computed(() => Boolean(props.data?.s2sql || props.data?.sql));

const kpiText = computed(() => {
  const value = kpiValue(chartSpec.value, columns.value, rows.value);
  return value === undefined ? '' : formatValue(value);
});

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
  chart.setOption({
    tooltip: { trigger: 'axis' },
    grid: { left: 48, right: 16, top: 24, bottom: 40 },
    xAxis: { type: 'category', data: series.labels },
    yAxis: { type: 'value' },
    series: [
      {
        name: series.name,
        type: series.type,
        data: series.data,
        smooth: true
      }
    ]
  });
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
