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
  priceSyncDirectionText,
  priceSyncIssueText,
  priceSyncReasonText,
  type PriceSyncChannelRow,
} from './lib/upstream-price-sync'

export function PriceSyncRowStatus(props: { row: PriceSyncChannelRow }) {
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
  if (props.row.issue === 'ratio_over_limit') {
    return (
      <StatusBadge
        variant='danger'
        label={
          props.row.status === 2
            ? t('Ratio over limit, delisted')
            : t('Ratio over limit, delisting pending')
        }
      />
    )
  }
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
  if (props.row.status != null && props.row.status !== 1) {
    return <StatusBadge variant='warning' label={t('Disabled')} />
  }
  if (props.row.state === 'pending') {
    return <StatusBadge variant='warning' label={t('Changes pending')} />
  }
  return <StatusBadge variant='success' label={t('In step')} />
}

export function PriceSyncRowChanges(props: { row: PriceSyncChannelRow }) {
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
      t('Price sync pending for {{models}}', {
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
    <ul className='flex max-w-md min-w-48 flex-col gap-1 whitespace-normal'>
      {lines.map((line) => (
        <li key={line} className='break-words'>
          {line}
        </li>
      ))}
    </ul>
  )
}
