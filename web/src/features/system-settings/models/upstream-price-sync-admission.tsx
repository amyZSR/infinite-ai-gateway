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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

import {
  priceSyncAdmissionText,
  priceSyncRatioText,
  priceSyncReasonText,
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
      {[...sources].map(([id, source]) => {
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
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t('Upstream group')}</TableHead>
                    <TableHead>{t('Downstream group')}</TableHead>
                    <TableHead>{t('Channel')}</TableHead>
                    <TableHead>{t('Models')}</TableHead>
                    <TableHead>{t('Upstream cost')}</TableHead>
                    <TableHead>{t('Group ratio here')}</TableHead>
                    <TableHead>{t('Status')}</TableHead>
                    <TableHead>{t('Changes')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {entries.map(({ entry, row }) => (
                    <TableRow
                      key={
                        row
                          ? `channel-${row.channel_id}`
                          : `group-${entry?.group}`
                      }
                    >
                      <TableCell>
                        {entry?.group ?? row?.upstream_group}
                      </TableCell>
                      <TableCell>
                        {row?.group || entry?.downstream_group || '-'}
                      </TableCell>
                      <TableCell>
                        {(row?.channel_id ?? entry?.channel_id)
                          ? `#${row?.channel_id ?? entry?.channel_id} ${row?.name ?? ''}`.trimEnd()
                          : '-'}
                      </TableCell>
                      <TableCell>
                        {entry ? (
                          <>
                            {entry.state === 'excluded' || entry.models === 0
                              ? `${t('Models')} · ${entry.models}`
                              : t('{{priceable}} of {{models}} can be priced', {
                                  priceable: entry.priceable,
                                  models: entry.models,
                                })}
                            {entry.listed !== undefined && (
                              <p className='text-muted-foreground'>
                                {t('{{total}} listed on channel', {
                                  total: entry.listed,
                                })}
                              </p>
                            )}
                            {Boolean(entry.awaiting_approval) && (
                              <p className='text-muted-foreground'>
                                {t('Approval required')} ·{' '}
                                {entry.awaiting_approval}
                              </p>
                            )}
                            {Boolean(entry.needs_adaptation) && (
                              <p className='text-muted-foreground'>
                                {t('Needs adaptation')} ·{' '}
                                {entry.needs_adaptation}
                              </p>
                            )}
                          </>
                        ) : (
                          '-'
                        )}
                      </TableCell>
                      <TableCell>
                        {row?.ratio?.cost ?? entry?.cost ?? '-'}
                      </TableCell>
                      <TableCell>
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
                              variant={STATE_VARIANT[entry.state] ?? 'neutral'}
                              label={priceSyncAdmissionText(t, entry)}
                            />
                          )
                        )}
                      </TableCell>
                      <TableCell>
                        {row && <PriceSyncRowChanges row={row} />}
                        {entry &&
                          props.report.task_pricing?.rows.some(
                            (item) =>
                              item.upstream_id === id &&
                              item.group === entry.group
                          ) && (
                            <details className='mt-1 max-w-md whitespace-normal'>
                              <summary className='text-primary cursor-pointer'>
                                {t('Task pricing')}
                              </summary>
                              {props.report.task_pricing.rows
                                .filter(
                                  (item) =>
                                    item.upstream_id === id &&
                                    item.group === entry.group
                                )
                                .map((item) => (
                                  <p
                                    key={item.model}
                                    className='py-1 break-words'
                                  >
                                    {item.model} ·{' '}
                                    {priceSyncReasonText(t, item.state)}
                                    {item.price_current &&
                                      ` · ${t('Effective price matches')}`}
                                    {item.inspect_only &&
                                      ` · ${t('Diagnostics only')}`}
                                  </p>
                                ))}
                            </details>
                          )}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
            {keys.length > 0 && (
              <p className='text-muted-foreground text-sm'>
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
              </p>
            )}
          </div>
        )
      })}
    </div>
  )
}
