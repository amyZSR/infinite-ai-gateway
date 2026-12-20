import type { TFunction } from 'i18next'
/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

import { taskTotals } from './lib/task-price-filters'
import {
  priceSyncAdmissionText,
  priceSyncRatioText,
  type TaskTarget,
  upstreamStateText,
  type PriceSyncAdmission,
  type PriceSyncChannelRow,
  type PriceSyncReport,
  type PriceSyncUpstream,
  type PriceSyncUpstreamState,
} from './lib/upstream-price-sync'
import {
  PriceSyncRowChanges,
  PriceSyncRowStatus,
} from './upstream-price-sync-channels'

const STATE_VARIANT: Record<
  PriceSyncAdmission['state'],
  'success' | 'neutral' | 'info' | 'warning' | 'danger'
> = {
  synced: 'success',
  locked: 'neutral',
  candidate: 'info',
  blocked: 'danger',
  adopt: 'info',
  excluded: 'neutral',
  unmapped: 'neutral',
  not_admitted: 'warning',
}

// tokenText says how the upstream is read: as the account, or as a visitor.
function tokenText(t: TFunction, upstream: PriceSyncUpstreamState) {
  if (!upstream.has_token) return t('Read as public data')
  if (
    upstream.code === 'upstream_token_refused' ||
    upstream.code === 'upstream_token_unbound'
  ) {
    return t('Token not used')
  }
  return t('Read with your account')
}

type UpstreamPriceSyncAdmissionProps = {
  report: PriceSyncReport
  upstreams: PriceSyncUpstream[]
  onTasks: (target: TaskTarget) => void
  onBinding: (id: number, source: string, group: string) => void
  source: string
  editing: boolean
}

// UpstreamPriceSyncAdmission shows each upstream's state and, group by group,
// whether it is resold here and why not.
export function UpstreamPriceSyncAdmission(
  props: UpstreamPriceSyncAdmissionProps
) {
  const { t } = useTranslation()
  const sources = new Map<
    string,
    {
      name: string
      url: string
      report?: PriceSyncUpstreamState
      disabled?: boolean
    }
  >()
  for (const upstream of props.upstreams) {
    sources.set(upstream.id, {
      name: upstream.name,
      url: upstream.base_url,
      disabled: !upstream.enabled,
    })
  }
  for (const upstream of props.report.upstreams) {
    sources.set(upstream.id ?? upstream.url, {
      name: upstream.name ?? upstream.url,
      url: upstream.url,
      report: upstream,
      disabled: sources.get(upstream.id ?? upstream.url)?.disabled,
    })
  }
  const bindings = new Map<string, PriceSyncChannelRow[]>()
  for (const row of props.report.channels) {
    const source = row.upstream_id ?? row.upstream_url ?? ''
    if (!sources.has(source)) {
      sources.set(source, {
        name: row.upstream_url || t('Unassigned upstream'),
        url: row.upstream_url ?? '',
      })
    }
    const rows = bindings.get(source) ?? []
    rows.push(row)
    bindings.set(source, rows)
  }
  return (
    <div className='flex flex-col gap-4'>
      {[...sources]
        .filter(([id]) => !props.source || id === props.source)
        .map(([id, source]) => {
          const upstream = source.report
          const groups = props.report.admission.filter(
            (entry) => (entry.upstream_id ?? entry.url) === id
          )
          const rows = bindings.get(id) ?? []
          const byChannel = new Map(rows.map((row) => [row.channel_id, row]))
          const shown = new Set(groups.map((entry) => entry.channel_id))
          const entries = [
            ...groups.map((entry) => ({
              entry,
              row:
                entry.channel_id === null
                  ? undefined
                  : byChannel.get(entry.channel_id),
            })),
            ...rows
              .filter((row) => !shown.has(row.channel_id))
              .map((row) => ({ entry: undefined, row })),
          ]
          const keys = props.report.relay_keys.filter(
            (key) => key.url === source.url
          )
          return (
            <div key={id} className='flex flex-col gap-2'>
              <div className='flex flex-wrap items-center gap-2 text-sm'>
                <span className='font-medium'>{source.name}</span>
                {source.disabled && (
                  <StatusBadge variant='neutral' label={t('Disabled')} />
                )}
                {upstream && (
                  <>
                    <StatusBadge
                      variant={upstream.ok ? 'success' : 'danger'}
                      label={upstreamStateText(t, upstream)}
                    />
                    <StatusBadge
                      variant={
                        upstream.has_token && upstream.ok ? 'info' : 'neutral'
                      }
                      label={tokenText(t, upstream)}
                    />
                  </>
                )}
              </div>
              {upstream && !upstream.ok && upstream.message && (
                <p className='text-muted-foreground text-sm'>
                  {upstream.message}
                </p>
              )}
              {entries.length > 0 && (
                <Table className='block lg:table'>
                  <TableHeader className='hidden lg:table-header-group [&_th]:whitespace-normal'>
                    <TableRow>
                      <TableHead>
                        {t('Upstream group')} / {t('Downstream group')}
                      </TableHead>
                      <TableHead>{t('Channel')}</TableHead>
                      <TableHead>{t('Models')}</TableHead>
                      <TableHead>
                        {t('Upstream cost')} / {t('Group ratio here')}
                      </TableHead>
                      <TableHead>{t('Status')}</TableHead>
                      <TableHead>{t('Task pricing')}</TableHead>
                      <TableHead>{t('Actions')}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody className='block lg:table-row-group [&>tr]:h-auto'>
                    {entries.map(({ entry, row }) => {
                      const group = entry?.group ?? row?.upstream_group ?? ''
                      const tasks = props.report.task_pricing
                      const scoped =
                        tasks?.rows.filter(
                          (r) => r.upstream_id === id && r.group === group
                        ) ?? []
                      const counts = taskTotals(scoped)
                      const approval = tasks
                        ? counts.approval
                        : entry?.awaiting_approval
                      const adaptation = tasks
                        ? counts.adaptation
                        : entry?.needs_adaptation
                      const channelId =
                        row?.channel_id ?? entry?.channel_id ?? 0
                      return (
                        <TableRow
                          className='grid grid-cols-2 gap-1 py-2 lg:table-row lg:py-0 [&>td]:min-w-0 [&>td]:[overflow-wrap:anywhere] [&>td]:whitespace-normal'
                          key={
                            row
                              ? `channel-${row.channel_id}`
                              : `group-${entry?.group}`
                          }
                        >
                          <TableCell className='max-w-36 break-all whitespace-normal'>
                            {group}
                            <p className='text-muted-foreground'>
                              {(row?.group || entry?.downstream_group) !==
                                group &&
                                (row?.group || entry?.downstream_group || '-')}
                            </p>
                          </TableCell>
                          <TableCell>
                            {(row?.channel_id ?? entry?.channel_id)
                              ? `#${row?.channel_id ?? entry?.channel_id} ${row?.name ?? ''}`.trimEnd()
                              : '-'}
                          </TableCell>
                          <TableCell>
                            {entry ? (
                              <>
                                {entry.state === 'excluded' ||
                                entry.models === 0
                                  ? `${t('Models')} · ${entry.models}`
                                  : t(
                                      '{{priceable}} of {{models}} can be priced',
                                      {
                                        priceable: entry.priceable,
                                        models: entry.models,
                                      }
                                    )}
                                {entry.listed !== undefined && (
                                  <p className='text-muted-foreground'>
                                    {t('{{total}} listed on channel', {
                                      total: entry.listed,
                                    })}
                                  </p>
                                )}
                              </>
                            ) : (
                              '-'
                            )}
                          </TableCell>
                          <TableCell>
                            <span className='block text-xs lg:hidden'>
                              {t('Upstream cost')} / {t('Group ratio here')}
                            </span>
                            {row?.ratio?.cost ?? entry?.cost ?? '-'} /{' '}
                            {row?.ratio
                              ? priceSyncRatioText(row)
                              : (entry?.target ?? '-')}
                          </TableCell>
                          <TableCell>
                            {row ? (
                              <PriceSyncRowStatus row={row} />
                            ) : (
                              entry && (
                                <StatusBadge
                                  variant={
                                    STATE_VARIANT[entry.state] ?? 'neutral'
                                  }
                                  label={priceSyncAdmissionText(t, entry)}
                                />
                              )
                            )}
                          </TableCell>
                          <TableCell>
                            <div className='grid justify-items-start gap-1'>
                              {!!approval && (
                                <Button
                                  type='button'
                                  size='sm'
                                  variant='outline'
                                  onClick={() =>
                                    props.onTasks({
                                      source: id,
                                      group,
                                      kind: 'approval',
                                    })
                                  }
                                >
                                  {t('Approval required')} · {approval}
                                </Button>
                              )}
                              {!!adaptation && (
                                <Button
                                  type='button'
                                  size='sm'
                                  variant='outline'
                                  onClick={() =>
                                    props.onTasks({
                                      source: id,
                                      group,
                                      kind: 'adaptation',
                                    })
                                  }
                                >
                                  {t('Needs adaptation')} · {adaptation}
                                </Button>
                              )}
                              {!!counts.diagnostic && (
                                <Button
                                  type='button'
                                  size='sm'
                                  variant='ghost'
                                  onClick={() =>
                                    props.onTasks({
                                      source: id,
                                      group,
                                      kind: 'diagnostic',
                                    })
                                  }
                                >
                                  {t('Diagnostics only')} · {counts.diagnostic}
                                </Button>
                              )}
                              {!!counts.managed && (
                                <Button
                                  type='button'
                                  size='sm'
                                  variant='ghost'
                                  onClick={() =>
                                    props.onTasks({
                                      source: id,
                                      group,
                                      kind: 'managed',
                                    })
                                  }
                                >
                                  {t('Managed')} · {counts.managed}
                                </Button>
                              )}
                            </div>
                          </TableCell>
                          <TableCell className='col-span-full max-w-60 whitespace-normal'>
                            {entry?.state !== 'excluded' && (
                              <Button
                                type='button'
                                disabled={props.editing}
                                size='sm'
                                variant='outline'
                                onClick={() =>
                                  props.onBinding(channelId, id, group)
                                }
                              >
                                {channelId
                                  ? t('Edit binding')
                                  : t('Bind channel')}
                              </Button>
                            )}
                            {row &&
                              !!(
                                row.add.length +
                                row.remove.length +
                                row.prices.length +
                                row.blocked.length +
                                row.waiting.length
                              ) && (
                                <details className='mt-1 break-all'>
                                  <summary>{t('Changes')}</summary>
                                  <PriceSyncRowChanges row={row} />
                                </details>
                              )}
                          </TableCell>
                        </TableRow>
                      )
                    })}
                  </TableBody>
                </Table>
              )}
              {keys.length > 0 && (
                <details className='text-muted-foreground text-sm'>
                  <summary>
                    {t('Relay keys')} ({keys.length})
                  </summary>
                  {t('Relay keys: {{keys}}', {
                    keys: keys
                      .map((key) =>
                        key.unlimited || key.left_usd === null
                          ? t('{{group}} (unlimited)', { group: key.group })
                          : t(
                              '{{group}} ({{left}} of {{daily}} USD left today)',
                              {
                                group: key.group,
                                left: key.left_usd,
                                daily: key.daily_usd ?? '-',
                              }
                            )
                      )
                      .join(', '),
                  })}
                </details>
              )}
            </div>
          )
        })}
    </div>
  )
}
