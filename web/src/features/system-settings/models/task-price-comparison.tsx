import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import { compareTaskPrices } from '../api'
import {
  emptyFilters,
  pluginKey,
  type TaskFilters,
} from './lib/task-price-filters'
import {
  priceSyncReasonText,
  type TaskPriceRow,
} from './lib/upstream-price-sync'

export function TaskFilterBar({
  rows,
  filters,
  change,
}: {
  rows: TaskPriceRow[]
  filters: TaskFilters
  change: (next: TaskFilters) => void
}) {
  const { t } = useTranslation()
  const channels = new Map<string, string>()
  const plugins = new Map<string, string>()
  for (const row of rows) {
    channels.set(
      String(row.channel_id),
      row.channel_id
        ? `#${row.channel_id} · ${row.group}`
        : t('No channel selected')
    )
    plugins.set(pluginKey(row), row.plugin || t('No matching plugin'))
  }
  const menus: {
    key: keyof TaskFilters
    label: string
    options: Map<string, string>
  }[] = [
    { key: 'channel', label: t('Channel'), options: channels },
    {
      key: 'sale',
      label: t('Listing status'),
      options: new Map([
        ['listed', t('On channel')],
        ['unlisted', t('Not on channel')],
      ]),
    },
    { key: 'plugin', label: t('Plugin'), options: plugins },
    {
      key: 'billing',
      label: t('Task billing type'),
      options: new Map([
        ['per_call', t('Per request')],
        ['usage', t('Usage-based')],
        ['multiple', t('Multiple pricing branches')],
        ['unknown', t('Unknown')],
      ]),
    },
  ]
  return (
    <div className='flex flex-wrap items-end gap-2'>
      {menus.map(({ key, label, options }) => {
        const items = [
          { value: '', label: t('All') },
          ...Array.from(options, ([value, name]) => ({ value, label: name })),
        ]
        return (
          <div key={key} className='min-w-32 flex-1 space-y-1'>
            <div className='text-muted-foreground text-xs'>{label}</div>
            <Select
              items={items}
              value={filters[key]}
              onValueChange={(value) =>
                change({ ...filters, [key]: value ?? '' })
              }
            >
              <SelectTrigger className='w-full' aria-label={label}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                {items.map((item) => (
                  <SelectItem value={item.value} key={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        )
      })}
      <Button
        type='button'
        variant='outline'
        disabled={!Object.values(filters).some(Boolean)}
        onClick={() => change(emptyFilters)}
      >
        {t('Clear filters')}
      </Button>
    </div>
  )
}

export function TaskFormulaComparison({ row }: { row: TaskPriceRow }) {
  const { t } = useTranslation()
  const { upstream_id, group, channel_id, model } = row
  const key = { upstream_id, group, channel_id, model }
  const { data, isFetching, isError, refetch } = useQuery({
    queryKey: ['price-sync', 'formula-comparison', key],
    queryFn: ({ signal }) => compareTaskPrices(key, signal),
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
  if (isFetching) return <p role='status'>{t('Loading...')}</p>
  if (isError || !data) {
    return (
      <div className='flex flex-wrap items-center gap-2'>
        <p role='alert'>
          {t(
            'Could not compare formulas. Check the upstream and channel binding.'
          )}
        </p>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={() => void refetch()}
        >
          {t('Retry')}
        </Button>
      </div>
    )
  }
  // Preserve the exact multiplier, including sub-cent values.
  const ratio = (value?: number) => (value === undefined ? '—' : String(value))
  const formula = (expr?: string) => (
    <pre
      dir='ltr'
      className='bg-background mt-1 rounded border p-2 font-mono text-xs [overflow-wrap:anywhere] whitespace-pre-wrap'
    >
      {expr || t('Not configured')}
    </pre>
  )
  return (
    <div className='bg-muted/40 rounded-md border p-3'>
      <div className='mb-2 flex flex-wrap items-center justify-between gap-2'>
        <span>
          {t('Live comparison')} · {priceSyncReasonText(t, data.state)}
        </span>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={() => void refetch()}
        >
          {t('Refresh')}
        </Button>
      </div>
      <div className='grid gap-3 md:grid-cols-2'>
        <section className='min-w-0'>
          <strong>{t('Upstream formula')}</strong>
          <p className='text-muted-foreground text-xs'>
            {t('Group ratio')} × {ratio(data.upstream_ratio)}
          </p>
          {data.upstream.map((rule) => (
            <div className='mt-2 break-all' key={rule.branch}>
              {rule.branch && (
                <span className='font-medium'>{rule.branch} </span>
              )}
              {data.local_expr && rule.expr && (
                <span className='text-muted-foreground text-xs'>
                  {rule.expr === data.local_expr
                    ? t('Identical formula text')
                    : t('Different formula text')}
                </span>
              )}
              {formula(rule.expr)}
            </div>
          ))}
        </section>
        <section className='min-w-0'>
          <strong>{t('Local formula')}</strong>
          <p className='text-muted-foreground text-xs'>
            {t('Group ratio')} × {ratio(data.local_ratio)}
          </p>
          <div className='mt-2 break-all'>
            <span className='text-muted-foreground text-xs'>
              {data.local_expr &&
                (data.override ? t('Plugin override') : t('Model default'))}
              {data.plugin && ` · ${data.plugin}`}
            </span>
            {formula(data.local_expr)}
          </div>
        </section>
      </div>
      <p className='text-muted-foreground mt-2 text-xs'>
        {t(
          'Formula text alone does not verify routing, usage or the final charge.'
        )}
      </p>
    </div>
  )
}
