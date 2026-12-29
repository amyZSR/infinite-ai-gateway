import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'

import { compareTaskPrices, type TaskPriceComparison } from '../api'
import { useTaskFormulaComparison } from './lib/task-approval'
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
  const query = useTaskFormulaComparison(row)
  return <TaskFormulaResult query={query} />
}

export function TaskFormulaResult({
  query,
}: {
  query: ReturnType<typeof useTaskFormulaComparison>
}) {
  const { t } = useTranslation()
  const { data, isFetching, isError, refetch } = query
  if (isFetching) return <p role='status'>{t('Loading...')}</p>
  if (
    isError ||
    !data ||
    !Array.isArray(data.upstream) ||
    !data.upstream.length
  ) {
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
      {data.key &&
        data.upstream.length === 1 &&
        data.local_ratio !== undefined && (
          <PriceExample key={JSON.stringify(data)} comparison={data} />
        )}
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

function PriceExample({ comparison }: { comparison: TaskPriceComparison }) {
  const { t } = useTranslation()
  const [input, setInput] = useState<Record<string, string>>({})
  const [quote, setQuote] = useState<TaskPriceComparison['example']>()
  const [problem, setProblem] = useState('')
  const [busy, setBusy] = useState(false)
  const fields = Object.entries(comparison.fields ?? {})
  const update = (name: string, value: string) => {
    setInput({ ...input, [name]: value })
    setQuote(undefined)
    setProblem('')
  }
  async function calculate() {
    if (!comparison.key || busy) return
    const usage = Object.fromEntries(
      fields.map(([name, f]) => [
        name,
        f.enum?.length ? input[name] : Number(input[name]),
      ])
    )
    setBusy(true)
    setQuote(undefined)
    setProblem('')
    try {
      const result = await compareTaskPrices(
        comparison.key,
        new AbortController().signal,
        usage
      )
      if (
        !result ||
        result.local_expr !== comparison.local_expr ||
        result.local_ratio !== comparison.local_ratio ||
        result.target_ratio !== comparison.target_ratio ||
        result.upstream_ratio !== comparison.upstream_ratio ||
        JSON.stringify(result.upstream) !==
          JSON.stringify(comparison.upstream) ||
        JSON.stringify(result.fields) !== JSON.stringify(comparison.fields)
      ) {
        setProblem(
          t(
            'Pricing results changed. Review the latest details before approving.'
          )
        )
      } else if (!result.example) {
        setProblem(t('Check the usage fields and pricing rule.'))
      } else setQuote(result.example)
    } catch {
      setProblem(t('Check failed'))
    } finally {
      setBusy(false)
    }
  }
  const money = (v?: number) =>
    v === undefined
      ? '—'
      : formatBillingCurrencyFromUSD(v, {
          digitsLarge: 6,
          digitsSmall: 8,
          compact: false,
          abbreviate: false,
        })
  const labels: Record<string, string> = {
    seconds: t('Seconds'),
    tokens: t('Tokens'),
    resolution: t('Resolution'),
    video_input: t('Video input'),
    image_count: t('Image count'),
  }
  const target = comparison.target_ratio ?? comparison.local_ratio
  return (
    <section className='bg-background mb-3 space-y-2 rounded-md border p-3 text-sm'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <strong>{t('Price estimate')}</strong>
        <span className='text-muted-foreground text-xs'>
          {t('No generation or charge')}
        </span>
      </div>
      <div className='text-muted-foreground text-xs'>
        {t('Group ratio')} × {comparison.upstream_ratio} → × {target}
        {target !== undefined && comparison.upstream_ratio > 0 && (
          <>
            {' '}
            · {t('Markup')}{' '}
            {Number(
              ((target / comparison.upstream_ratio - 1) * 100).toFixed(4)
            )}
            %
          </>
        )}
      </div>
      <fieldset
        disabled={busy}
        className='grid grid-cols-2 items-end gap-2 sm:grid-cols-3'
      >
        {fields.map(([name, field]) => (
          <label className='min-w-0 space-y-1 break-words' key={name}>
            <span>{labels[name] ?? name}</span>
            {field.enum?.length ? (
              <select
                className='bg-background h-9 w-full rounded-md border px-2'
                value={input[name] ?? ''}
                onChange={(e) => update(name, e.target.value)}
              >
                <option value=''>—</option>
                {field.enum.map((v) => (
                  <option key={v} value={v}>
                    {v}
                  </option>
                ))}
              </select>
            ) : (
              <Input
                type='number'
                min={0}
                step={
                  field.unit === 'count' || field.unit === 'token' ? 1 : 'any'
                }
                value={input[name] ?? ''}
                onChange={(e) => update(name, e.target.value)}
              />
            )}
          </label>
        ))}
        <Button
          type='button'
          variant='outline'
          disabled={
            busy ||
            fields.some(
              ([name, f]) =>
                !input[name] || (!f.enum?.length && !(Number(input[name]) > 0))
            )
          }
          onClick={() => void calculate()}
        >
          {busy ? t('Loading...') : t('Calculate')}
        </Button>
      </fieldset>
      {problem && (
        <p role='alert' className='text-destructive'>
          {problem}
        </p>
      )}
      {quote && (
        <div role='status' className='space-y-1'>
          <p className='text-muted-foreground text-xs'>
            {quote.tier} · {t('Base price')} {money(quote.base)}
          </p>
          <dl className='grid grid-cols-1 gap-2 sm:grid-cols-3'>
            {[
              [t('Upstream cost'), money(quote.upstream)],
              [t('Current price'), money(quote.current)],
              [
                comparison.target_ratio === undefined
                  ? t('At current ratio')
                  : t('Projected price'),
                money(quote.projected),
              ],
            ].map(([label, amount]) => (
              <div key={label} className='bg-muted min-w-0 rounded p-2'>
                <dt className='text-muted-foreground text-xs'>{label}</dt>
                <dd className='font-semibold break-all tabular-nums'>
                  {amount}
                </dd>
              </div>
            ))}
          </dl>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Single-channel estimate. Shared group rates, user rates and quota rounding may affect settlement.'
            )}
          </p>
        </div>
      )}
    </section>
  )
}
