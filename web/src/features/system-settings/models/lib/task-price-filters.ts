import type { TaskPriceRow } from './upstream-price-sync'

export const emptyFilters = { channel: '', plugin: '', billing: '' }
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
    (!filter.channel || String(row.channel_id) === filter.channel) &&
    (!filter.plugin || pluginKey(row) === filter.plugin) &&
    (!filter.billing || kinds(row).includes(filter.billing))
  )
}
