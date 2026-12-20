import type { TaskPriceRow, TaskCategory } from './upstream-price-sync'

export const emptyFilters = { channel: '', plugin: '', billing: '', sale: '' }
export type TaskFilters = typeof emptyFilters

function kinds(row: TaskPriceRow) {
  if (row.billing_kinds?.length) return row.billing_kinds
  // A legacy report can list unused fields, even for a fixed price.
  return Object.keys(row.contracts ?? {}).length > 1
    ? ['multiple']
    : ['unknown']
}

export function pluginKey(row: TaskPriceRow) {
  return row.plugin ? `key:${row.plugin}` : 'unmatched'
}

export function matchesTaskFilters(row: TaskPriceRow, filter: TaskFilters) {
  return (
    (!filter.sale ||
      (filter.sale === 'listed'
        ? row.listed === true
        : row.listed === false)) &&
    (!filter.channel || String(row.channel_id) === filter.channel) &&
    (!filter.plugin || pluginKey(row) === filter.plugin) &&
    (!filter.billing || kinds(row).includes(filter.billing))
  )
}

export function taskCategory(row: TaskPriceRow): TaskCategory {
  if (row.inspect_only) return 'diagnostic'
  if (
    row.state === 'approval_required' &&
    row.review &&
    row.price_current &&
    !row.managed
  ) {
    return 'approval'
  }
  if (
    row.managed &&
    ['synced', 'stopped', 'price', 'prepare', 'publish', 'candidate'].includes(
      row.state
    )
  ) {
    return 'managed'
  }
  return 'adaptation'
}

export function taskTotals(rows: TaskPriceRow[]) {
  const totals = { approval: 0, adaptation: 0, diagnostic: 0, managed: 0 }
  for (const row of rows) totals[taskCategory(row)]++
  return totals
}
