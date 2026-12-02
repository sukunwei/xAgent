// The chart of a question-answering result.
//
// The backend recommends the shape of the chart: the type and the two axes,
// named after the columns they read. It never draws the chart and never
// sends an image — that is the front end's job.
//
// The columns of a result come back in the order the language model wrote
// them, so the axes have to be found by name. Assuming the first column is
// the horizontal axis draws a chart whose labels are the numbers and whose
// values are zero.

export type BiChartType = 'line' | 'bar' | 'kpi' | 'table';

// The shape of the chart, as the backend recommends it.
export interface BiChartSpec {
  type?: string;
  x?: string;
  y?: string;
  x_label?: string;
  y_label?: string;
}

const chartTypes: BiChartType[] = ['line', 'bar', 'kpi', 'table'];

// resolveChartType reads the recommended chart type.
//
// An unknown type is drawn as a table: the rows are the result, and a chart
// that cannot be drawn must not hide them.
export function resolveChartType(chart?: BiChartSpec | null): BiChartType {
  const type = chart?.type as BiChartType | undefined;
  if (type && chartTypes.includes(type)) {
    return type;
  }
  return 'table';
}

// The two axes of a chart, as indices into the columns of the result.
export interface ChartAxes {
  x: number;
  y: number;
}

// chartAxes finds the two axes of the chart.
//
// The axes are named after the columns they read. A chart that names a column
// the result does not have cannot be drawn, so it returns null rather than
// guessing a position.
export function chartAxes(
  chart: BiChartSpec | undefined | null,
  columns: string[]
): ChartAxes | null {
  if (!chart?.x || !chart?.y) {
    return null;
  }
  const x = columns.indexOf(chart.x);
  const y = columns.indexOf(chart.y);
  if (x < 0 || y < 0) {
    return null;
  }
  return { x, y };
}

// The series of a chart: the labels of the horizontal axis and the values of
// the vertical one.
export interface ChartSeries {
  name: string;
  type: 'line' | 'bar';
  labels: string[];
  data: number[];
}

// chartSeries builds the series of the chart from the result.
//
// It returns null when the chart cannot be drawn: the type is not a chart,
// or one of the axes names a column the result does not have.
export function chartSeries(
  chart: BiChartSpec | undefined | null,
  columns: string[],
  rows: any[][],
  formatLabel: (value: any) => string = String
): ChartSeries | null {
  const type = resolveChartType(chart);
  if (type !== 'line' && type !== 'bar') {
    return null;
  }
  const axes = chartAxes(chart, columns);
  if (!axes) {
    return null;
  }
  return {
    name: chart?.y_label || '',
    type,
    labels: rows.map((row) => formatLabel(row[axes.x])),
    data: rows.map((row) => toNumber(row[axes.y]))
  };
}

// chartValueIndex finds the column the chart measures.
//
// A number card has no horizontal axis, so only the vertical one is looked
// up.
export function chartValueIndex(
  chart: BiChartSpec | undefined | null,
  columns: string[]
): number | null {
  if (!chart?.y) {
    return null;
  }
  const y = columns.indexOf(chart.y);
  return y < 0 ? null : y;
}

// kpiValue reads the number of a single-value result.
//
// The number is the metric, which the chart names as its vertical axis; it is
// not necessarily the last column of the row.
export function kpiValue(
  chart: BiChartSpec | undefined | null,
  columns: string[],
  rows: any[][]
): any {
  if (!rows.length || !rows[0]?.length) {
    return undefined;
  }
  const y = chartValueIndex(chart, columns);
  if (y !== null) {
    return rows[0][y];
  }
  return rows[0][rows[0].length - 1];
}

// toNumber reads a cell as a number.
//
// A cell that is not a number is drawn as zero rather than as "NaN" on the
// axis.
function toNumber(value: any): number {
  const parsed = typeof value === 'number' ? value : Number(value);
  return Number.isFinite(parsed) ? parsed : 0;
}
