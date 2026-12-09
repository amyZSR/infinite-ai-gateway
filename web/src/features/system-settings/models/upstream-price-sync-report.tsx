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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { updateSystemOption } from '../api'
import { SettingsCard } from '../components/settings-card'
import {
  PRICE_SYNC_KEYS,
  priceSyncAlertText,
  priceSyncCommandResultText,
  priceSyncHistoryText,
  priceSyncReasonText,
  type PriceSyncAction,
  type PriceSyncRemoval,
  type PriceSyncReport,
} from './lib/upstream-price-sync'
import { UpstreamPriceSyncAdmission } from './upstream-price-sync-admission'
import { UpstreamPriceSyncChannels } from './upstream-price-sync-channels'

// While the service works on a request, the page reloads the report this
// often, for at most this long.
const POLL_MS = 5000
const WAIT_LIMIT_MS = 2 * 60 * 1000
const HISTORY_SHOWN = 10

type CommandRequest = {
  action: PriceSyncAction
  removal_id?: string
  upstream_id?: string
}

type UpstreamPriceSyncReportProps = {
  report: PriceSyncReport | null
  enabled: boolean
}

export function UpstreamPriceSyncReport(props: UpstreamPriceSyncReportProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [sent, setSent] = useState<{ id: string; at: number } | null>(null)
  const [timedOut, setTimedOut] = useState(false)
  const [confirming, setConfirming] = useState<PriceSyncRemoval | null>(null)
  const report = props.report
  const lastCommand = report?.last_command ?? null
  const waiting = sent !== null && lastCommand?.id !== sent.id && !timedOut

  useEffect(() => {
    if (!waiting || sent === null) return
    const timer = window.setInterval(() => {
      if (Date.now() - sent.at > WAIT_LIMIT_MS) {
        setTimedOut(true)
        return
      }
      void queryClient.invalidateQueries({ queryKey: ['system-options'] })
    }, POLL_MS)
    return () => window.clearInterval(timer)
  }, [waiting, sent, queryClient])

  const send = useMutation({
    mutationFn: async (request: CommandRequest) => {
      const command = {
        ...request,
        id: crypto.randomUUID(),
        requested_at: Math.floor(Date.now() / 1000),
      }
      requireServerSuccess(
        await updateSystemOption({
          key: PRICE_SYNC_KEYS.command,
          value: JSON.stringify(command),
        })
      )
      return command
    },
    onSuccess: (command) => {
      setSent({ id: command.id, at: Date.now() })
      setTimedOut(false)
      setConfirming(null)
      toast.success(t('Sent to the price sync service'))
    },
    onError: (error) => {
      handleServerError(error, t('Failed to send the request'))
    },
  })

  const openAlerts = report?.alerts.filter((alert) => !alert.acknowledged) ?? []
  const busy = waiting || send.isPending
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
            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={busy}
              onClick={() => send.mutate({ action: 'test_notify' })}
            >
              {t('Send a test email')}
            </Button>
          </div>
          {!props.enabled && (
            <p className='text-muted-foreground text-sm'>
              {t(
                'Apply now and Confirm removals need Allow changes to be on and saved.'
              )}
            </p>
          )}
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

          {report?.removals.map((removal) => (
            <div
              key={`${removal.channel_id}-${removal.id}`}
              className='flex flex-col gap-2 rounded-md border p-3'
            >
              <p className='text-sm'>
                {t(
                  'Channel {{channel}} would lose these models at once. So many removals in one go can mean the upstream is having trouble, so they wait for you:',
                  { channel: removal.channel_id }
                )}
              </p>
              <ul className='text-muted-foreground text-sm'>
                {removal.items.map((item) => (
                  <li key={item.model}>
                    {t('{{model}} ({{reason}})', {
                      model: item.model,
                      reason: priceSyncReasonText(t, item.reason),
                    })}
                  </li>
                ))}
              </ul>
              <div>
                <Button
                  type='button'
                  variant='destructive'
                  size='sm'
                  disabled={busy || !props.enabled}
                  onClick={() => setConfirming(removal)}
                >
                  {t('Confirm removals')}
                </Button>
              </div>
            </div>
          ))}
          <ConfirmDialog
            open={confirming !== null}
            onOpenChange={(open) => {
              if (!open) setConfirming(null)
            }}
            title={t('Remove these models from synced channels?')}
            desc={t(
              'The service removes exactly the models listed. If the list has changed by then, it removes nothing and asks again.'
            )}
            destructive
            confirmText={t('Confirm removals')}
            isLoading={send.isPending}
            handleConfirm={() =>
              confirming &&
              send.mutate({
                action: 'confirm_removals',
                removal_id: confirming.id,
              })
            }
          />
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
          <UpstreamPriceSyncAdmission
            report={report}
            busy={busy}
            onAcceptDrop={(upstreamId) =>
              send.mutate({ action: 'accept_drop', upstream_id: upstreamId })
            }
          />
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
