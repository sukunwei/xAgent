// The chart of a question-answering result.
//
// The backend recommends the shape of the chart; the front end only has to
// draw it. The decisions live here, apart from the component, so they can be
// checked without a browser.

export type BiChartType = 'line' | 'bar' | 'kpi' | 'table';

const chartTypes: BiChartType[] = ['line', 'bar', 'kpi', 'table'];

// resolveChartType reads the recommended chart type.
//
// An unknown type is drawn as a table: the rows are the result, and a chart
// that cannot be drawn must not hide them.
export function resolveChartType(chart?: { type?: string } | null): BiChartType {
  const type = chart?.type as BiChartType | undefined;
  if (type && chartTypes.includes(type)) {
    return type;
  }
  return 'table';
}

// kpiValue reads the number of a single-value result.
//
// The value is the last cell of the first row: the metric is the last column
// of the result.
export function kpiValue(rows: any[][]): any {
  const first = rows?.[0];
  if (!first || first.length === 0) {
    return undefined;
  }
  return first[first.length - 1];
}

// chartSeries builds the series of the chart.
//
// The first column holds the group of the row and the second one the number
// the chart draws. A value that is not a number is drawn as zero rather than
// as "NaN" on the axis.
export function chartSeries(
  type: BiChartType,
  rows: any[][],
  labels: string[]
): { name: string; type: 'line' | 'bar'; data: number[] } | null {
  if (type !== 'line' && type !== 'bar') {
    return null;
  }
  const data = rows.map((row) => {
    const cell = row[1];
    const parsed = typeof cell === 'number' ? cell : Number(cell);
    return Number.isFinite(parsed) ? parsed : 0;
  });
  return { name: '', type, data };
}
