import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { getServerErrorMessage } from '@/lib/server-error-message'

import {
  getTaskGrants,
  previewTaskGrant,
  saveTaskGrant,
  type GrantSimulation,
  type TaskGrantOptions,
} from '../api'
import { approvalMessage } from './lib/task-approval'
import {
  priceSyncReasonText,
  type TaskPriceRow,
  type TaskDiagnostics,
} from './lib/upstream-price-sync'

const defaults: TaskGrantOptions = {
  install: false,
  bind: false,
  first_sale: false,
  restore: false,
}

type Props = {
  source?: string
  rows: TaskPriceRow[]
  snapshot?: TaskDiagnostics
  readOnly: boolean
  inline?: boolean
}

export function TaskAutomation(props: Props) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  return (
    <section className='bg-card rounded-lg border p-4'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <div className='space-y-1'>
          <h3 className='font-semibold'>{t('Model authorizations')}</h3>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Off by default. Each scheduled check verifies both bills. No paid tests.'
            )}
          </p>
        </div>
        <Button
          type='button'
          aria-expanded={open}
          variant={open ? 'outline' : 'default'}
          onClick={() => setOpen(!open)}
        >
          {open ? t('Close') : t('Manage authorizations')}
        </Button>
      </div>
      {open && <GrantManager {...props} />}
    </section>
  )
}

const identify = (r: TaskPriceRow) =>
  JSON.stringify([r.upstream_id, r.channel_id, r.group, r.model])

export function GrantManager({
  source,
  rows,
  snapshot,
  readOnly,
  inline,
}: Props) {
  const { t } = useTranslation()
  const verification = useSecureVerification()
  const query = useQuery({
    queryKey: ['price-sync', 'task-grants'],
    queryFn: getTaskGrants,
    retry: false,
    refetchOnMount: 'always',
  })
  const [selected, setSelected] = useState(
    inline && rows.length ? identify(rows[0]) : ''
  )
  const [continuous, setContinuous] = useState(false)
  const [follow, setFollow] = useState(false)
  const [error, setError] = useState('')
  const [flags, setFlags] = useState(defaults)
  const [limit, setLimit] = useState('0')
  const [hours, setHours] = useState('24')
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<{
    request: Record<string, unknown>
    value: GrantSimulation
  }>()
  const choices = rows.filter((r) => !r.inspect_only && r.channel_id > 0)
  const row = choices.find((r) => identify(r) === selected)
  const priceOnly =
    !!row?.listed &&
    row.channel_enabled !== false &&
    snapshot?.follow_version === 1
  const grants = (query.data?.grants ?? []).filter(
    (g) =>
      (!source || g.upstream_id === source) &&
      (!inline ||
        (row?.upstream_id === g.upstream_id &&
          row.model === g.model &&
          row.group === g.group &&
          row.channel_id === g.channel_id))
  )
  const existing = grants.find(
    (g) =>
      g.upstream_id === row?.upstream_id &&
      g.group === row.group &&
      g.model === row.model
  )
  const options: Record<keyof TaskGrantOptions, string> = {
    install: t('Install pinned version'),
    bind: t('Bind plugin'),
    first_sale: t('First listing'),
    restore: t('Restore sale'),
  }
  const fields = Object.keys(options) as (keyof TaskGrantOptions)[]
  function reason(code: string) {
    const labels: Record<string, string> = {
      worker_upgrade: t('Update the sync service to enable automatic pricing.'),
      approved: t('Settlement verified'),
      active: t('Pending'),
      paused: t('Paused'),
      revoked: t('Revoked'),
      expired: t('Expired'),
      no_evidence: t(
        'Awaiting verified settlement. No changes until verified.'
      ),
      settlement_mismatch: t('Settlement mismatch. Review manually.'),
      ledger_unavailable: t('Settlement unavailable'),
      evidence_changed: t('Settlement mismatch. Review manually.'),
      installed_review: t(
        'Review the installed plugin version and SHA256. Trust applies only to price updates for this model.'
      ),
      package_revoked: t('Revoked'),
      package_conflict: t('Check plugin routing'),
      catalog_unavailable: t('Marketplace unavailable'),
      first_required: options.first_sale,
      restore_required: options.restore,
      install_required: options.install,
      excess_permissions: t('Remove unused permissions'),
      sale_removed: t('Not on channel'),
      outside_grant: t('Outside authorization'),
      manual_policy: t('Manual review required'),
      channel_type: t(
        'Use an isolated New API channel. Do not change the original route.'
      ),
      ratio_or_channel: t('Check channel status and group ratio'),
      unavailable: t('Check upstream and binding'),
      grant_changed: t('Recheck task pricing'),
      snapshot_changed: t('Recheck task pricing'),
      replay_failed: t('Check failed'),
      history_unknown: t('Manual review required'),
      impact: t('Preview impact'),
    }
    return labels[code] ?? priceSyncReasonText(t, code)
  }
  const valid =
    /^\d+$/.test(limit) &&
    Number(limit) <= 50 &&
    ((priceOnly && continuous) ||
      (/^\d+$/.test(hours) && Number(hours) >= 1 && Number(hours) <= 168))
  const blocked =
    readOnly || !row || !valid || busy || !query.isSuccess || query.isFetching
  async function preview(request: Record<string, unknown>) {
    setBusy(true)
    setError('')
    setResult(undefined)
    try {
      const value = await previewTaskGrant(request)
      if (value) setResult({ request, value })
    } catch (err) {
      setError(getServerErrorMessage(err) || t('Check failed'))
      handleServerError(err)
    } finally {
      setBusy(false)
    }
  }
  async function save(request: Record<string, unknown>) {
    let submitted = false
    setBusy(true)
    setError('')
    try {
      const proof = await verification.requestVerification({
        scope: 'price_sync.task.grant',
        context: {
          action: String(request.action),
          target: String(
            request.action === 'activate' ? request.stamp : request.scope
          ),
          revision: Number(request.revision),
        },
      })
      if (!proof) return
      submitted = true
      await saveTaskGrant(request, proof.proof_token)
      setResult(undefined)
      await query.refetch()
      toast.success(t('Settings saved'))
    } catch (err) {
      const failure = AuthOperationError.from(err)
      if (failure.code !== 'AUTH_CANCELLED') {
        const detail = approvalMessage(
          t,
          failure.code ?? (submitted ? 'TASK_SAVE_UNKNOWN' : '')
        )
        setError(detail || getServerErrorMessage(failure) || t('Check failed'))
        if (!detail) handleServerError(failure)
      }
      setResult(undefined)
      await query.refetch()
    } finally {
      setBusy(false)
    }
  }
  const v = result?.value
  const g = v?.grant
  return (
    <div className='mt-4 space-y-4 border-t pt-4 text-sm'>
      {error && (
        <p role='alert' className='text-destructive'>
          {error}
        </p>
      )}
      {query.isError && (
        <div role='alert'>
          {t('Check failed')}{' '}
          <Button
            type='button'
            variant='outline'
            onClick={() => void query.refetch()}
          >
            {t('Retry')}
          </Button>
        </div>
      )}
      {readOnly && (
        <p className='text-muted-foreground'>
          {t('Recheck incomplete or outdated results before approving.')}
        </p>
      )}
      <fieldset className='space-y-3' disabled={readOnly || busy}>
        <div className='grid items-end gap-3 lg:grid-cols-[minmax(0,1fr)_10rem_10rem]'>
          <label className='min-w-0 space-y-1'>
            <span>{t('Model')}</span>
            <select
              aria-label={t('Model')}
              className='bg-background h-9 w-full rounded-md border px-2'
              value={selected}
              onChange={(e) => {
                setSelected(e.target.value)
                setContinuous(false)
                setFollow(false)
                setError('')
                setFlags(defaults)
                setResult(undefined)
              }}
            >
              <option value=''>—</option>
              {choices.map((r) => (
                <option key={identify(r)} value={identify(r)}>
                  {r.upstream_id} · {r.group} · #{r.channel_id} · {r.model}
                </option>
              ))}
            </select>
          </label>
          <label className='space-y-1'>
            {t('Max change (%)')}
            <Input
              type='number'
              min={0}
              max={50}
              step={1}
              value={limit}
              onChange={(e) => {
                setLimit(e.target.value)
                setResult(undefined)
              }}
            />
          </label>
          <label className='space-y-1'>
            {t('Valid hours (1–168)')}
            <Input
              type='number'
              min={1}
              max={168}
              step={1}
              disabled={continuous && priceOnly}
              value={hours}
              onChange={(e) => {
                setHours(e.target.value)
                setResult(undefined)
              }}
            />
          </label>
        </div>
        <div className='flex flex-wrap items-center gap-4'>
          {priceOnly && (
            <>
              <div className='flex items-center gap-2'>
                <Switch
                  aria-label={t('Until revoked')}
                  disabled={busy || readOnly}
                  checked={continuous}
                  onCheckedChange={(on) => {
                    setContinuous(on)
                    setResult(undefined)
                  }}
                />
                {t('Until revoked')}
              </div>
              <div className='flex items-center gap-2'>
                <Switch
                  aria-label={t('Follow group ratio changes')}
                  disabled={busy || readOnly}
                  checked={follow}
                  onCheckedChange={(on) => {
                    setFollow(on)
                    setResult(undefined)
                  }}
                />
                {t('Follow group ratio changes')}
              </div>
            </>
          )}
          {!row?.listed &&
            fields.map((f) => (
              <div key={f} className='flex items-center gap-2'>
                <Switch
                  aria-label={options[f]}
                  checked={flags[f]}
                  disabled={busy || readOnly || !!row?.listed}
                  onCheckedChange={(on) => {
                    setFlags({
                      ...flags,
                      ...(on && f === 'restore' ? { first_sale: false } : {}),
                      ...(on && f === 'first_sale' ? { restore: false } : {}),
                      [f]: on,
                    })
                    setResult(undefined)
                  }}
                />
                {options[f]}
              </div>
            ))}
          <Button
            type='button'
            variant='outline'
            disabled={blocked}
            onClick={() =>
              row &&
              void preview({
                action: 'simulate',
                batch: snapshot?.batch,
                checked_at: snapshot?.checked_at,
                revision: existing?.revision ?? 0,
                upstream_id: row.upstream_id,
                channel_id: row.channel_id,
                group: row.group,
                model: row.model,
                expires:
                  priceOnly && continuous
                    ? 0
                    : Math.floor(Date.now() / 1000) + 3600 * Number(hours),
                until_revoked: priceOnly && continuous,
                follow_ratio: priceOnly && follow,
                max_change: Number(limit),
                ...(row.listed ? defaults : flags),
              })
            }
          >
            {t('Simulate')}
          </Button>
        </div>
        {row?.listed && (
          <p className='text-muted-foreground'>
            {t(
              'Price updates only. No installation, binding or listing. Bills are matched automatically.'
            )}
          </p>
        )}
        {Number(limit) === 0 && (
          <p className='text-amber-700 dark:text-amber-400'>
            {t('0% blocks unit price changes. Set a limit to follow prices.')}
          </p>
        )}
      </fieldset>
      {v && g && result && (
        <div
          role='status'
          className='bg-muted space-y-2 rounded-md p-3 break-words'
        >
          <strong>{reason(v.reason)}</strong>
          {g.scope && (
            <p>
              {g.model} · #{g.channel_id} ·{' '}
              {v.listed ? t('Listed for sale') : t('Not on channel')} ·{' '}
              {g.plugin} {g.plugin_version} · {g.protocol} {g.branch} ·{' '}
              {g.source === 'installed' ? t('Installed plugin') : g.source}{' '}
              {v.replay && t('Offline replay passed')}
            </p>
          )}
          {v.stamp && (
            <p>
              {t('Max change (%)')} ±{g.max_change}% ·{' '}
              {g.until_revoked
                ? t('Until revoked')
                : new Date(g.expires * 1000).toLocaleString()}{' '}
              {g.follow_ratio && <>· {t('Follow group ratio changes')}</>}
            </p>
          )}
          {g.sha256 && (
            <p className='font-mono text-xs break-all'>SHA256 {g.sha256}</p>
          )}
          {v.reason === 'installed_review' &&
            g.source === 'installed' &&
            v.listed &&
            v.bound &&
            g.sha256 &&
            result.request.action === 'simulate' && (
              <Button
                type='button'
                variant='outline'
                disabled={blocked}
                onClick={() =>
                  void preview({ ...result.request, trust_installed: g.sha256 })
                }
              >
                {t('Simulate with this installed version')}
              </Button>
            )}
          {g.evidence_id && (
            <p className='font-mono text-xs break-all'>
              {t('Evidence')} {g.evidence_id}
            </p>
          )}
          {v.reason === 'impact' && (
            <p>
              {t('Price changed')} {v.price_changed ? '✓' : '—'} ·{' '}
              {options.bind} {v.bound ? '✓' : '—'} ·{' '}
              {t(
                'Pause or revoke stops future writes. Existing prices and listings stay in place.'
              )}
            </p>
          )}
          {v.stamp && result.request.action === 'simulate' && (
            <Button
              type='button'
              disabled={
                blocked ||
                (existing?.revision !== undefined &&
                  existing.revision !== g.revision)
              }
              onClick={() =>
                void save({
                  ...result.request,
                  action: 'activate',
                  stamp: v.stamp,
                })
              }
            >
              {t('Authorize this model')}
            </Button>
          )}
        </div>
      )}
      {grants.length > 0 && (
        <div className='space-y-2 border-t pt-3'>
          <p className='text-muted-foreground'>
            {t(
              'Pause or revoke stops future writes. Existing prices and listings stay in place.'
            )}
          </p>
          {grants.map((item) => {
            const ref = { scope: item.scope, revision: item.revision }
            const expired =
              !item.until_revoked && item.expires <= Date.now() / 1000
            return (
              <div
                key={item.scope}
                className='flex flex-wrap items-center justify-between gap-2 rounded-md border p-3'
              >
                <div className='min-w-0 space-y-1 break-words'>
                  <strong>
                    {item.model} · {item.group} · #{item.channel_id}
                  </strong>{' '}
                  ·{' '}
                  {reason(
                    expired && item.status === 'active'
                      ? 'expired'
                      : item.decision
                  )}
                  <p className='text-muted-foreground'>
                    {item.upstream_id} · {item.plugin} {item.plugin_version} · ±
                    {item.max_change}% ·{' '}
                    {item.until_revoked
                      ? t('Until revoked')
                      : new Date(item.expires * 1000).toLocaleString()}{' '}
                    {item.follow_ratio && t('Follow group ratio changes')}{' '}
                    {fields
                      .filter((f) => item[f])
                      .map((f) => options[f])
                      .join(' · ')}
                  </p>
                  <details>
                    <summary className='cursor-pointer'>
                      {t('Activity log')} · v{item.revision}
                    </summary>
                    {query.data?.events
                      .filter((e) => e.scope === item.scope)
                      .map((e) => (
                        <p key={e.id} className='break-all'>
                          {new Date(e.at * 1000).toLocaleString()} · v
                          {e.revision} · #{e.actor} · {reason(e.result)}{' '}
                          {e.evidence_id?.slice(0, 12)}
                        </p>
                      ))}
                  </details>
                </div>
                <div className='flex flex-wrap gap-2'>
                  <Button
                    type='button'
                    size='sm'
                    variant='outline'
                    disabled={busy}
                    onClick={() => void preview({ ...ref, action: 'impact' })}
                  >
                    {t('Preview impact')}
                  </Button>
                  {item.status === 'active' && (
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      disabled={busy}
                      onClick={() => void save({ ...ref, action: 'pause' })}
                    >
                      {t('Pause')}
                    </Button>
                  )}
                  {item.status !== 'revoked' && (
                    <Button
                      type='button'
                      size='sm'
                      variant='destructive'
                      disabled={busy}
                      onClick={() => void save({ ...ref, action: 'revoke' })}
                    >
                      {t('Revoke')}
                    </Button>
                  )}
                </div>
              </div>
            )
          })}
        </div>
      )}
      <SecureVerificationDialog {...verification.dialogProps} />
    </div>
  )
}
