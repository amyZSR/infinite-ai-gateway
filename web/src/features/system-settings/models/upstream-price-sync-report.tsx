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
import { Spinner } from '@/components/ui/spinner'
import { formatTimestampToDate } from '@/lib/format'

import { SettingsCard } from '../components/settings-card'
import type { usePriceSyncCommand } from '../hooks/use-price-sync-command'
import {
  priceSyncAlertText,
  priceSyncCommandResultText,
  priceSyncHistoryText,
  type PriceSyncReport,
} from './lib/upstream-price-sync'
import { UpstreamPriceSyncAdmission } from './upstream-price-sync-admission'
import { UpstreamPriceSyncChannels } from './upstream-price-sync-channels'

const HISTORY_SHOWN = 10

type UpstreamPriceSyncReportProps = {
  report: PriceSyncReport | null
  enabled: boolean
  commands: ReturnType<typeof usePriceSyncCommand>
}

export function UpstreamPriceSyncReport(props: UpstreamPriceSyncReportProps) {
  const { t } = useTranslation()
  const report = props.report
  const { send, waiting, timedOut, lastCommand, busy } = props.commands
  const openAlerts = report?.alerts.filter((alert) => !alert.acknowledged) ?? []
  let mode = t('Report only')
  if (report?.enabled) {
    mode = report.locked ? t('Locked') : t('Applying changes')
  }

  // The report is four cards: what the service did last and the requests
  // to it, each upstream's groups, each synced channel, the latest changes.
  return (
    <>
      <SettingsCard title={t('Sync report')} className='shadow-none'>
        <div className='flex flex-col gap-4'>
          {report && (
            <div>
              <StatusBadge
                variant={
                  report.enabled && !report.locked ? 'success' : 'neutral'
                }
                label={mode}
              />
            </div>
          )}
          {report ? (
            <p className='text-muted-foreground text-sm'>
              {t(
                'Last full check: {{checked}}; upstream prices read: {{upstream}}',
                {
                  checked: formatTimestampToDate(report.checked_at),
                  upstream: formatTimestampToDate(report.upstream_checked_at),
                }
              )}
            </p>
          ) : (
            <p className='text-muted-foreground text-sm'>
              {t(
                'No report yet. Once the price sync service of the deploy kit runs with its token, it reports here within a minute.'
              )}
            </p>
          )}
          {report?.notify && (
            <p className='text-muted-foreground text-sm'>
              {report.notify.ready
                ? t('Email notices: on, {{queued}} waiting', {
                    queued: report.notify.queued,
                  })
                : t('Email notices: off or not set up')}
              {report.notify.last_error &&
                ` · ${t('Last email failed: {{message}}', { message: report.notify.last_error })}`}
            </p>
          )}

          <div className='flex flex-wrap gap-2'>
            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={busy}
              onClick={() => send.mutate({ action: 'check' })}
            >
              {t('Check now')}
            </Button>
            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={busy || !props.enabled}
              onClick={() => send.mutate({ action: 'apply' })}
            >
              {t('Apply now')}
            </Button>
            {openAlerts.length > 0 && (
              <Button
                type='button'
                variant='outline'
                size='sm'
                disabled={busy}
                onClick={() => send.mutate({ action: 'acknowledge_alerts' })}
              >
                {t('Acknowledge alerts')}
              </Button>
            )}
          </div>
          {waiting && (
            <p className='text-muted-foreground flex items-center gap-2 text-sm'>
              <Spinner aria-hidden='true' />
              {t('Waiting for the price sync service…')}
            </p>
          )}
          {timedOut && (
            <p className='text-destructive text-sm'>
              {t(
                'The price sync service did not answer within two minutes. Check that it is running.'
              )}
            </p>
          )}
          {!waiting && lastCommand && (
            <p className='text-muted-foreground text-sm'>
              {t('Last request ({{time}}): {{result}}', {
                time: formatTimestampToDate(lastCommand.done_at),
                result: priceSyncCommandResultText(t, lastCommand),
              })}
            </p>
          )}

          {report && report.alerts.length > 0 && (
            <ul className='flex flex-col gap-2' aria-label={t('Alerts')}>
              {report.alerts.map((alert) => (
                <li key={alert.key} className='flex items-start gap-2 text-sm'>
                  <StatusBadge
                    variant={alert.acknowledged ? 'neutral' : 'warning'}
                    label={alert.acknowledged ? t('Acknowledged') : t('Alert')}
                    className='shrink-0'
                  />
                  <span>
                    {priceSyncAlertText(t, alert)}
                    <span className='text-muted-foreground'>
                      {' · '}
                      {formatTimestampToDate(alert.since)}
                    </span>
                  </span>
                </li>
              ))}
            </ul>
          )}
        </div>
      </SettingsCard>

      {report && report.upstreams.length > 0 && (
        <SettingsCard
          title={t('Upstream groups')}
          description={t(
            'For each group of each upstream: whether it is resold here, and why not.'
          )}
          className='shadow-none'
        >
          <UpstreamPriceSyncAdmission report={report} />
        </SettingsCard>
      )}
      {report && report.channels.length > 0 && (
        <SettingsCard title={t('Channel status')} className='shadow-none'>
          <UpstreamPriceSyncChannels report={report} />
        </SettingsCard>
      )}
      {report && report.history.length > 0 && (
        <SettingsCard title={t('Recent changes')} className='shadow-none'>
          <ul className='text-muted-foreground text-sm'>
            {report.history.slice(0, HISTORY_SHOWN).map((entry) => (
              <li
                key={`${entry.at}-${entry.code}-${JSON.stringify(entry.params)}`}
              >
                {formatTimestampToDate(entry.at)}{' '}
                {priceSyncHistoryText(t, entry)}
              </li>
            ))}
          </ul>
        </SettingsCard>
      )}
    </>
  )
}
