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
  priceSyncDirectionText,
  priceSyncIssueText,
  priceSyncReasonText,
  type PriceSyncChannelRow,
  type PriceSyncReport,
} from './lib/upstream-price-sync'

function RowStatus(props: { row: PriceSyncChannelRow }) {
  const { t } = useTranslation()
  return (
    <div className='flex flex-col items-start gap-1'>
      <RowState row={props.row} />
      {props.row.locked && (
        <StatusBadge variant='neutral' label={t('Locked')} />
      )}
      {props.row.auto_created && (
        <StatusBadge variant='info' label={t('Created by the service')} />
      )}
    </div>
  )
}

function RowState(props: { row: PriceSyncChannelRow }) {
  const { t } = useTranslation()
  if (props.row.state === 'skipped') {
    return (
      <StatusBadge
        variant='danger'
        label={t('Skipped: {{reason}}', {
          reason: priceSyncIssueText(t, props.row.issue ?? ''),
        })}
      />
    )
  }
  if (props.row.status === 2 && props.row.disabled_reason) {
    return (
      <StatusBadge
        variant='warning'
        label={t('Disabled by the service: {{reason}}', {
          reason: priceSyncReasonText(t, props.row.disabled_reason),
        })}
      />
    )
  }
  if (props.row.state === 'pending') {
    return <StatusBadge variant='warning' label={t('Changes pending')} />
  }
  return <StatusBadge variant='success' label={t('In step')} />
}

function RowChanges(props: { row: PriceSyncChannelRow }) {
  const { t } = useTranslation()
  const row = props.row
  const lines: string[] = []
  if (row.add.length > 0) {
    lines.push(t('To add: {{models}}', { models: row.add.join(', ') }))
  }
  if (row.remove.length > 0) {
    lines.push(
      t('To remove: {{models}}', {
        models: row.remove
          .map(
            (item) => `${item.model} (${priceSyncReasonText(t, item.reason)})`
          )
          .join(', '),
      })
    )
  }
  if (row.prices.length > 0) {
    lines.push(
      t('Prices to change: {{models}}', {
        models: row.prices
          .map((price) => {
            const direction = priceSyncDirectionText(t, price.direction)
            return price.state === 'held'
              ? `${price.model} (${direction}, ${t('held for review')})`
              : `${price.model} (${direction})`
          })
          .join(', '),
      })
    )
  }
  if (row.waiting.length > 0) {
    lines.push(
      t(
        'Gone from the upstream group, removed if still gone at the next check: {{models}}',
        {
          models: row.waiting.map((item) => item.model).join(', '),
        }
      )
    )
  }
  if (row.blocked.length > 0) {
    lines.push(
      t('Kept out because they cannot be priced: {{models}}', {
        models: row.blocked
          .map((item) => `${item.model} (${priceSyncReasonText(t, item.code)})`)
          .join(', '),
      })
    )
  }
  if (lines.length === 0) {
    return <span className='text-muted-foreground'>-</span>
  }
  return (
    <ul className='flex flex-col gap-1'>
      {lines.map((line) => (
        <li key={line} className='break-words'>
          {line}
        </li>
      ))}
    </ul>
  )
}

function ratioText(row: PriceSyncChannelRow) {
  if (row.ratio === null) return '-'
  const current = row.ratio.current === null ? '-' : String(row.ratio.current)
  return row.ratio.current === row.ratio.target
    ? current
    : `${current} → ${row.ratio.target}`
}

export function UpstreamPriceSyncChannels(props: { report: PriceSyncReport }) {
  const { t } = useTranslation()
  const rows = props.report.channels
  return (
    <div className='flex flex-col gap-2'>
      {rows.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('Channel')}</TableHead>
              <TableHead>{t('Group')}</TableHead>
              <TableHead>{t('Group ratio')}</TableHead>
              <TableHead>{t('Status')}</TableHead>
              <TableHead>{t('Pending changes')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((row) => (
              <TableRow key={row.channel_id}>
                <TableCell className='align-top'>
                  #{row.channel_id} {row.name}
                </TableCell>
                <TableCell className='align-top'>
                  {row.group}
                  <div className='text-muted-foreground text-xs'>
                    {t('Upstream: {{group}}', { group: row.upstream_group })}
                  </div>
                </TableCell>
                <TableCell className='align-top'>
                  {ratioText(row)}
                  {row.ratio && (
                    <div className='text-muted-foreground text-xs'>
                      {t('Upstream cost: {{cost}}', { cost: row.ratio.cost })}
                    </div>
                  )}
                </TableCell>
                <TableCell className='align-top'>
                  <RowStatus row={row} />
                </TableCell>
                <TableCell className='max-w-96 align-top text-sm whitespace-normal'>
                  <RowChanges row={row} />
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </div>
  )
}
