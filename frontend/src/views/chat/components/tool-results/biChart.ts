// The chart of a question-answering result.
//
// The backend recommends the shape of the chart: the type, the two axes
// named after the columns they read, the role each column plays, the number
// format of the metric and the conditions the query used. It never draws
// anything.
//
// The front end refines the recommendation by the shape of the data and draws
// the chart with its own chart component. A bar chart of eight shares reads
// better as a pie; a bar chart of three hundred categories is a table.
//
// The columns of a result come back in the order the language model wrote
// them, so the axes have to be found by name. Assuming the first column is
// the horizontal axis draws a chart whose labels are the numbers and whose
// values are zero.

export type BiChartType = 'line' | 'bar' | 'kpi' | 'table' | 'pie';

// The role a column plays in the result.
export type BiColumnRole = 'time' | 'category' | 'metric';

// The shape of the chart, as the backend recommends it.
export interface BiChartSpec {
  type?: string;
  x?: string;
  y?: string;
  x_label?: string;
  y_label?: string;
  x_role?: string;
  y_role?: string;
  value_format?: string;
  value_unit?: string;
  filters?: BiChartFilter[];
}

// One condition the query used.
export interface BiChartFilter {
  kind: string;
  dimension?: string;
  label: string;
  value: string;
}

// How many points a pie may hold before it stops reading as a pie.
export const MAX_PIE_POINTS = 10;
// How many points a bar may hold before it stops reading as a bar.
export const MAX_BAR_POINTS = 50;

const chartTypes: BiChartType[] = ['line', 'bar', 'kpi', 'table', 'pie'];

// recommendationType reads the type the backend recommended.
//
// An unknown type is a table: the rows are the result, and a chart that
// cannot be drawn must not hide them.
export function recommendedChartType(chart?: BiChartSpec | null): BiChartType {
  const type = chart?.type as BiChartType | undefined;
  if (type && chartTypes.includes(type)) {
    return type;
  }
  return 'table';
}

// resolveChartType picks the chart to draw.
//
// The recommendation comes from the semantic rules: they know what the
// question wanted. The shape of the data may refine it within that family —
// a bar may become a pie or a table — but it never turns a trend into a
// distribution.
export function resolveChartType(
  chart?: BiChartSpec | null,
  columns: string[] = [],
  rows: any[][] = []
): BiChartType {
  const recommended = recommendedChartType(chart);

  if (recommended === 'kpi') {
    // A number is only a number when there is one.
    return rows.length === 1 ? 'kpi' : 'table';
  }

  if (recommended === 'line') {
    // The question wanted a trend. If the time values do not vary there is
    // no trend to draw.
    return hasVaryingAxis(chart, columns, rows) ? 'line' : 'table';
  }

  if (recommended === 'bar') {
    if (!hasBothAxes(chart, columns)) {
      return 'table';
    }
    if (rows.length > MAX_BAR_POINTS) {
      return 'table';
    }
    if (rows.length <= MAX_PIE_POINTS && allAxisValuesNonNegative(chart, columns, rows)) {
      return 'pie';
    }
    return 'bar';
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
// The axes are named after the columns they read. A chart that names a
// column the result does not have cannot be drawn, so it returns null rather
// than guessing a position.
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

// hasBothAxes reports whether the chart names two columns the result has.
export function hasBothAxes(
  chart: BiChartSpec | undefined | null,
  columns: string[]
): boolean {
  return chartAxes(chart, columns) !== null;
}

// hasVaryingAxis reports whether the values of the horizontal axis differ.
//
// A trend needs a moving axis; a single point on a line chart is a number
// wearing a costume.
export function hasVaryingAxis(
  chart: BiChartSpec | undefined | null,
  columns: string[],
  rows: any[][]
): boolean {
  const axes = chartAxes(chart, columns);
  if (!axes || rows.length < 2) {
    return false;
  }
  const first = String(rows[0][axes.x]);
  return rows.some((row) => String(row[axes.x]) !== first);
}

// allAxisValuesNonNegative reports whether every value of the vertical axis is
// zero or more.
//
// A pie cannot hold a negative share, so a result with one is a bar.
export function allAxisValuesNonNegative(
  chart: BiChartSpec | undefined | null,
  columns: string[],
  rows: any[][]
): boolean {
  const axes = chartAxes(chart, columns);
  if (!axes) {
    return false;
  }
  return rows.every((row) => {
    const value = Number(row[axes.y]);
    return !Number.isFinite(value) || value >= 0;
  });
}

// The series of a chart: the labels of the horizontal axis and the values of
// the vertical one.
export interface ChartSeries {
  name: string;
  type: 'line' | 'bar' | 'pie';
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
  const type = resolveChartType(chart, columns, rows);
  if (type !== 'line' && type !== 'bar' && type !== 'pie') {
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

// How a number is written.
export interface ValueFormat {
  // decimals is the number of decimal places.
  decimals: number;
  // thousands says whether the digits are grouped.
  thousands: boolean;
  // percent says whether the number is a percentage.
  percent: boolean;
}

// parseValueFormat reads the number format of a metric.
//
// The format is the text the metric carries ("#,##0.00"). Three things are
// read from it: the number of decimal places, whether the digits are grouped,
// and whether it is a percentage. A format that says none of these is not a
// number format, and the caller falls back to the raw value.
export function parseValueFormat(pattern?: string | null): ValueFormat | null {
  const text = (pattern || '').trim();
  if (!text) {
    return null;
  }
  const percent = text.endsWith('%');
  const body = percent ? text.slice(0, -1).trim() : text;
  const dot = body.lastIndexOf('.');
  const decimals = dot >= 0 ? body.length - dot - 1 : 0;
  if (!/^[0-9#,.]+$/.test(body)) {
    return null;
  }
  return { decimals, thousands: body.includes(','), percent };
}

// formatValueByFormat writes a number the way the metric means it.
//
// A format that cannot be read falls back to the raw value: a wrong number
// is worse than an unformatted one.
export function formatValueByFormat(
  value: any,
  format: ValueFormat | null,
  unit?: string | null
): string {
  if (value === null || value === undefined || value === '') {
    return '-';
  }
  const numeric = Number(value);
  if (!Number.isFinite(numeric)) {
    return String(value);
  }
  if (!format) {
    return unit ? `${numeric} ${unit}` : String(numeric);
  }
  const fixed = numeric.toFixed(format.decimals);
  const grouped = format.thousands ? groupDigits(fixed) : fixed;
  const suffix = format.percent ? '%' : '';
  const space = unit ? ` ${unit}` : '';
  return `${grouped}${suffix}${space}`;
}

// formatCompactCN writes a large number the way a Chinese reader expects.
//
// A number card shows "12.3 萬" rather than "123,456": the card is read at
// a glance, and the exact value is one click away.
export function formatCompactCN(value: any): string {
  const numeric = Number(value);
  if (!Number.isFinite(numeric)) {
    return String(value ?? '-');
  }
  const absolute = Math.abs(numeric);
  if (absolute >= 100000000) {
    return `${(numeric / 100000000).toFixed(1)} 億`;
  }
  if (absolute >= 10000) {
    return `${(numeric / 10000).toFixed(1)} 萬`;
  }
  return numeric.toLocaleString('zh-CN', { maximumFractionDigits: 2 });
}

// groupDigits puts a thousands separator into the integer part.
function groupDigits(text: string): string {
  const negative = text.startsWith('-');
  const body = negative ? text.slice(1) : text;
  const [integer, decimals] = body.split('.');
  const grouped = integer.replace(/\B(?=(\d{3})+(?!\d))/g, ',');
  return `${negative ? '-' : ''}${grouped}${decimals ? `.${decimals}` : ''}`;
}

// toNumber reads a cell as a number.
//
// A cell that is not a number is drawn as zero rather than as "NaN" on the
// axis.
function toNumber(value: any): number {
  const parsed = typeof value === 'number' ? value : Number(value);
  return Number.isFinite(parsed) ? parsed : 0;
}
