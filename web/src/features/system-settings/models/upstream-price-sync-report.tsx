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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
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
  type TaskTarget,
} from './lib/upstream-price-sync'

type Commands = ReturnType<typeof usePriceSyncCommand>
export function SyncRequestStatus({ commands }: { commands: Commands }) {
  const { t } = useTranslation()
  const { waiting, timedOut, lastCommand } = commands
  if (waiting) {
    return (
      <p role='status' className='flex items-center gap-2 text-sm'>
        <Spinner />
        {t('Waiting for the price sync service…')}
      </p>
    )
  }
  if (timedOut) {
    return (
      <p role='alert' className='text-destructive text-sm'>
        {t(
          'The price sync service did not answer within two minutes. Check that it is running.'
        )}
      </p>
    )
  }
  if (!lastCommand) return null
  const preview = lastCommand.preview
  const directions: Record<string, string> = {
    raise: t('Increase'),
    cut: t('Decrease'),
  }
  const label: Record<string, string> = {
    delete: t('Remove group and channel'),
    enable: t('Enable channel'),
    disable: t('Disable channel'),
    ratio: t('Group ratio'),
    price: t('Price'),
    publish: t('List model'),
    remove: t('Remove model'),
    prepare: t('Plugin'),
    adopt: t('Bind channel'),
    create: t('New channel'),
  }
  return (
    <div className='min-w-0 space-y-2 text-sm' role='status'>
      <p
        className={
          lastCommand.ok ? 'text-muted-foreground' : 'text-destructive'
        }
      >
        {t('Last request ({{time}}): {{result}}', {
          time: formatTimestampToDate(lastCommand.done_at),
          result: priceSyncCommandResultText(t, lastCommand),
        })}
      </p>
      {preview && (
        <details
          key={lastCommand.id}
          open
          className='min-w-0 rounded-lg border p-3'
        >
          <summary className='font-medium'>
            {t('Preview sync')} · {preview.total}
          </summary>
          <p className='text-muted-foreground my-2'>
            {t(
              'First pass across all upstreams using saved settings. No business changes. Later steps depend on fresh checks.'
            )}
          </p>
          <div className='flex flex-wrap gap-2'>
            {Object.entries(preview.counts).map(([key, n]) => (
              <StatusBadge
                key={key}
                variant={
                  key === 'delete' || key === 'remove' ? 'warning' : 'neutral'
                }
                label={`${label[key] ?? key} · ${n}`}
              />
            ))}
          </div>
          {preview.total > preview.changes.length && (
            <p>{t('Some results are omitted')}</p>
          )}
          <ul className='mt-2 max-h-56 overflow-y-auto'>
            {preview.changes.map(({ kind, target, detail }) => (
              <li
                key={JSON.stringify([kind, target, detail])}
                className='break-all'
              >
                {label[kind] ?? kind} · {target} ·{' '}
                {kind === 'price' ? (directions[detail] ?? detail) : detail}
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  )
}

export function UpstreamPriceSyncReport(props: {
  report: PriceSyncReport | null
  enabled: boolean
  commands: Commands
  onTasks: (target: TaskTarget) => void
}) {
  const { t } = useTranslation()
  const { report, commands } = props
  const { send, busy } = commands
  const [confirm, setConfirm] = useState<
    'apply' | 'check' | 'acknowledge_alerts' | null
  >(null)
  const openAlerts = report?.alerts.filter((a) => !a.acknowledged) ?? []
  const [history, setHistory] = useState(false)
  const action = {
    apply: t('Apply now'),
    check: t('Run full sync'),
    acknowledge_alerts: t('Acknowledge alerts'),
  }[confirm ?? 'check']
  let explanation = t(
    'This runs a full sync across all upstreams. When enabled it may change prices, listings and channels.'
  )
  if (confirm === 'apply') {
    explanation = t(
      'Apply across all upstreams, including locked channels. Prices, listings and channels may change.'
    )
  } else if (confirm === 'acknowledge_alerts' && report?.preview_supported) {
    explanation = t('Acknowledge alerts')
  }
  return (
    <>
      <SettingsCard title={t('Sync report')} className='shadow-none'>
        <div className='flex flex-wrap gap-2'>
          <Button
            variant='outline'
            size='sm'
            disabled={busy}
            onClick={() => setConfirm('check')}
          >
            {t('Run full sync')}
          </Button>
          <Button
            variant='outline'
            size='sm'
            disabled={busy || !props.enabled}
            onClick={() => setConfirm('apply')}
          >
            {t('Apply now')}
          </Button>
          {openAlerts.length > 0 && (
            <Button
              variant='outline'
              size='sm'
              disabled={busy}
              onClick={() => setConfirm('acknowledge_alerts')}
            >
              {t('Acknowledge alerts')}
            </Button>
          )}
        </div>
        <ConfirmDialog
          open={confirm !== null}
          onOpenChange={(v) => {
            if (!v) setConfirm(null)
          }}
          title={action}
          disabled={busy || (confirm === 'apply' && !props.enabled)}
          desc={explanation}
          handleConfirm={() => {
            if (confirm) send.mutate({ action: confirm })
            setConfirm(null)
          }}
        />
      </SettingsCard>
      <SettingsCard title={t('Alerts')} className='shadow-none'>
        <Button
          variant='outline'
          size='sm'
          aria-pressed={history}
          onClick={() => setHistory(!history)}
        >
          {history ? t('Alerts') : t('Acknowledged')}
        </Button>
        <ul className='mt-3 space-y-2' aria-label={t('Alerts')}>
          {(history
            ? report?.alerts.filter((a) => a.acknowledged)
            : openAlerts
          )?.map((alert) => (
            <li
              key={alert.key}
              className='flex flex-wrap items-start gap-2 text-sm'
            >
              <StatusBadge
                variant={alert.acknowledged ? 'neutral' : 'warning'}
                label={alert.acknowledged ? t('Acknowledged') : t('Alert')}
              />
              <span className='min-w-0 flex-1 [overflow-wrap:anywhere]'>
                {priceSyncAlertText(t, alert)} ·{' '}
                {formatTimestampToDate(alert.since)}
              </span>
              {typeof alert.params.model === 'string' && (
                <Button
                  variant='outline'
                  size='sm'
                  onClick={() =>
                    props.onTasks({
                      source: String(alert.params.upstream_id ?? ''),
                      model: String(alert.params.model),
                    })
                  }
                >
                  {t('Task pricing')}
                </Button>
              )}
            </li>
          ))}
        </ul>
        {!history && !openAlerts.length && (
          <p className='text-muted-foreground mt-3 text-sm'>
            {t('No results')}
          </p>
        )}
      </SettingsCard>
      {report && report.history.length > 0 && (
        <SettingsCard title={t('Recent changes')} className='shadow-none'>
          <ul className='text-muted-foreground text-sm'>
            {report.history.map((entry) => (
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
