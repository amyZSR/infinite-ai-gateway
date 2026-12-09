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

import {
  priceSyncAdmissionText,
  type PriceSyncAdmission,
  type PriceSyncReport,
} from './lib/upstream-price-sync'

const STATE_VARIANT: Record<
  PriceSyncAdmission['state'],
  'success' | 'neutral' | 'info' | 'warning' | 'danger'
> = {
  synced: 'success',
  locked: 'neutral',
  candidate: 'info',
  adopt: 'info',
  excluded: 'neutral',
  unmapped: 'neutral',
  not_admitted: 'warning',
}

type UpstreamPriceSyncAdmissionProps = {
  report: PriceSyncReport
  busy: boolean
  onAcceptDrop: (upstreamId: string) => void
}

// UpstreamPriceSyncAdmission shows each upstream's state and, group by group,
// whether it is resold here and why not.
export function UpstreamPriceSyncAdmission(
  props: UpstreamPriceSyncAdmissionProps
) {
  const { t } = useTranslation()
  if (props.report.upstreams.length === 0) return null
  return (
    <div className='flex flex-col gap-4'>
      {props.report.upstreams.map((upstream) => {
        const groups = props.report.admission.filter(
          (entry) => entry.url === upstream.url
        )
        const keys = props.report.relay_keys.filter(
          (key) => key.url === upstream.url
        )
        const tokenOk = upstream.has_token && !upstream.token_error
        let tokenLabel = t('Read as public data')
        if (tokenOk) tokenLabel = t('Read with your account')
        else if (upstream.has_token) tokenLabel = t('Token refused')
        return (
          <div key={upstream.url} className='flex flex-col gap-2'>
            <div className='flex flex-wrap items-center gap-2 text-sm'>
              <span className='font-medium'>
                {upstream.name ?? upstream.url}
              </span>
              {upstream.ok ? (
                <StatusBadge
                  variant='success'
                  label={t('{{groups}} groups, {{models}} models', {
                    groups: upstream.groups ?? 0,
                    models: upstream.models ?? 0,
                  })}
                />
              ) : (
                <StatusBadge
                  variant='danger'
                  label={
                    upstream.code === 'upstream_dropped'
                      ? t('Paused: far fewer groups or models')
                      : t('Unreachable')
                  }
                />
              )}
              <StatusBadge
                variant={tokenOk ? 'info' : 'neutral'}
                label={tokenLabel}
              />
            </div>
            {upstream.drop && upstream.id && (
              <div className='flex flex-wrap items-center gap-2 text-sm'>
                <span>
                  {t(
                    'Groups {{groups_from}} → {{groups_to}}, models {{models_from}} → {{models_to}}.',
                    upstream.drop
                  )}
                </span>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  disabled={props.busy}
                  onClick={() => props.onAcceptDrop(upstream.id ?? '')}
                >
                  {t('Accept the change')}
                </Button>
              </div>
            )}
            {groups.length > 0 && (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t('Upstream group')}</TableHead>
                    <TableHead>{t('Models')}</TableHead>
                    <TableHead>{t('Upstream cost')}</TableHead>
                    <TableHead>{t('Group ratio here')}</TableHead>
                    <TableHead>{t('Status')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {groups.map((entry) => (
                    <TableRow key={entry.group}>
                      <TableCell>
                        {entry.group}
                        {entry.downstream_group !== entry.group && (
                          <div className='text-muted-foreground text-xs'>
                            {t('Here: {{group}}', {
                              group: entry.downstream_group,
                            })}
                          </div>
                        )}
                      </TableCell>
                      <TableCell>
                        {t('{{priceable}} of {{models}} can be priced', {
                          priceable: entry.priceable,
                          models: entry.models,
                        })}
                      </TableCell>
                      <TableCell>{entry.cost}</TableCell>
                      <TableCell>{entry.target}</TableCell>
                      <TableCell>
                        <StatusBadge
                          variant={STATE_VARIANT[entry.state] ?? 'neutral'}
                          label={priceSyncAdmissionText(t, entry)}
                        />
                        {entry.channel_id !== null && (
                          <span className='text-muted-foreground ml-2 text-xs'>
                            #{entry.channel_id}
                          </span>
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
