import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'

import { getTaskPolicies, saveTaskPolicy } from '../api'
import { emptyFilters, matchesTaskFilters } from './lib/task-price-filters'
import {
  priceSyncReasonText,
  type TaskPriceRow,
  type TaskPolicy,
  type TaskPricePlugin,
} from './lib/upstream-price-sync'
import { TaskFilterBar, TaskFormulaComparison } from './task-price-comparison'

async function releasesFor(model: string) {
  const [
    { listMarketplaceSources },
    { marketplaceSourceKind, fetchMarketplaceIndex },
  ] = await Promise.all([
    import('@/features/task-plugins/api'),
    import('@/features/task-plugins/lib/marketplace'),
  ])
  const sources = (await listMarketplaceSources()).filter(
    (s) => marketplaceSourceKind(s.index_url) === 'official'
  )
  for (const source of sources) {
    const index = await fetchMarketplaceIndex(source.index_url).catch(
      () => null
    )
    if (!index) continue
    const matches: TaskPricePlugin[] = []
    for (const p of index.plugins) {
      if (!p.models?.includes(model)) continue
      const release = p.versions.find((v) => v.version === p.latest)
      if (
        release?.sha256 &&
        !index.revoked?.some((v) => v.sha256 === release.sha256)
      ) {
        matches.push({
          plugin: p.key,
          plugin_version: release.version,
          sha256: release.sha256,
          protocol: '',
        })
      }
    }
    return matches
  }
  throw new Error('Marketplace unavailable')
}

function batchItem(row: TaskPriceRow, source: string) {
  const review = row.review
  const protocol = row.protocols?.[0]
  const rule = review?.input?.rules?.[0]
  const contract = rule && row.contracts?.[rule.branch]
  if (
    !review ||
    !rule ||
    !contract ||
    !protocol ||
    !row.plugin ||
    !row.plugin_version ||
    !row.sha256 ||
    row.protocols?.length !== 1 ||
    row.channel_id <= 0 ||
    row.inspect_only ||
    row.managed ||
    !row.price_current ||
    row.state !== 'approval_required' ||
    review.input.rules.length !== 1 ||
    row.upstream_id !== source ||
    review.input.channel_id !== row.channel_id ||
    !/^[0-9a-f]{64}$/.test(review.price_hash)
  ) {
    return
  }
  const policy: TaskPolicy = {
    upstream_id: source,
    group: row.group,
    model: row.model,
    branch: rule.branch,
    plugin: row.plugin,
    plugin_version: row.plugin_version,
    sha256: row.sha256,
    protocol,
    contract,
    revision: 0,
    enabled: true,
    install: false,
    bind: false,
    evidence: '',
  }
  const scope = JSON.stringify([
    source,
    row.group,
    row.channel_id,
    row.plugin,
    row.plugin_version,
    row.sha256,
    protocol,
  ])
  const key = JSON.stringify([
    scope,
    row.model,
    contract,
    review.version,
    review.price_hash,
  ])
  return {
    key,
    scope,
    review,
    policy,
    listed: row.listed,
    channel: row.channel_id,
    usage: row.usage?.[rule.branch],
  }
}

type BatchItem = NonNullable<ReturnType<typeof batchItem>>

export function TaskPricePanel({
  rows,
  source,
}: {
  rows: TaskPriceRow[]
  source: string
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [editing, setEditing] = useState<{
    row: TaskPriceRow
    policy: TaskPolicy
  } | null>(null)
  const [saving, setSaving] = useState(false)
  const [selected, setSelected] = useState<BatchItem[]>([])
  const [batch, setBatch] = useState<BatchItem[]>([])
  const [filters, setFilters] = useState(emptyFilters)
  const [comparison, setComparison] = useState<string | null>(null)
  const verification = useSecureVerification()
  const policies = useQuery({
    queryKey: ['price-sync', 'task-policies'],
    queryFn: getTaskPolicies,
    enabled: open,
  })
  const row = editing?.row
  const policy = editing?.policy
  const matches = useQuery({
    queryKey: ['task-market', row?.model],
    queryFn: () => releasesFor(row?.model ?? ''),
    enabled: false,
    retry: false,
  })
  function patch(changes: Partial<TaskPolicy>) {
    setEditing(
      (prev) => prev && { ...prev, policy: { ...prev.policy, ...changes } }
    )
  }
  async function save() {
    if ((!policy && batch.length < 2) || saving) return
    setSaving(true)
    try {
      const proof = await verification.requestVerification({
        scope: 'price_sync.task.approve',
      })
      if (!proof) return
      if (policy) {
        await saveTaskPolicy(policy, proof.proof_token)
      } else {
        await saveTaskPolicy(
          {
            items: batch.map(({ review, policy }) => ({
              input: review.input,
              version: review.version,
              price_hash: review.price_hash,
              policy,
            })),
          },
          proof.proof_token
        )
      }
      setEditing(null)
      setBatch([])
      setSelected([])
      await policies.refetch()
      toast.success(t('Settings saved'))
    } catch (err) {
      const failure = AuthOperationError.from(err)
      if (failure.code !== 'AUTH_CANCELLED') handleServerError(failure)
    } finally {
      setSaving(false)
    }
  }
  const active = (policies.data ?? []).filter((p) => p.upstream_id === source)
  const allRows = [...rows]
  const available = new Map(
    rows.map((item) => {
      const current =
        policies.data &&
        !active.some((p) => p.group === item.group && p.model === item.model)
          ? batchItem(item, source)
          : undefined
      return [item, current]
    })
  )
  for (const p of active) {
    if (!allRows.some((r) => r.model === p.model && r.group === p.group)) {
      allRows.push({
        ...p,
        channel_id: 0,
        state: p.enabled ? 'unknown' : 'stopped',
      })
    }
  }
  const visible = allRows.filter((item) => matchesTaskFilters(item, filters))
  const eligible = new Set(visible.map((item) => available.get(item)?.key))
  const fresh = selected.filter((s) => eligible.has(s.key))
  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <CollapsibleTrigger
        render={<Button type='button' variant='outline' size='sm' />}
      >
        {t('Task pricing')}
      </CollapsibleTrigger>
      <CollapsibleContent className='mt-2 space-y-2 text-sm'>
        <p className='text-muted-foreground'>
          {t(
            'Only approved models can install plugins and bind channels automatically.'
          )}
        </p>
        {policies.isError && <p>{t('Check failed')}</p>}
        {allRows.length > 0 && (
          <TaskFilterBar
            rows={allRows}
            filters={filters}
            change={(next) => {
              setFilters(next)
              setSelected([])
              setComparison(null)
            }}
          />
        )}
        {visible.length === 0 && <p role='status'>{t('No results')}</p>}
        {selected.length > 0 && (
          <div className='flex items-center gap-2'>
            <Button
              type='button'
              size='sm'
              disabled={
                fresh.length < 2 || fresh.length !== selected.length || saving
              }
              onClick={() => setBatch(fresh)}
            >
              {t('Review selected changes')} ({fresh.length}/20)
            </Button>
            <Button
              type='button'
              size='sm'
              variant='outline'
              onClick={() => setSelected([])}
            >
              {t('Cancel')}
            </Button>
          </div>
        )}
        {visible.map((item) => {
          const candidate = available.get(item)
          const identity = JSON.stringify([
            source,
            item.channel_id,
            item.group,
            item.model,
          ])
          const comparing = comparison === identity
          const checked =
            candidate && fresh.some((s) => s.key === candidate.key)
          const old = active.find(
            (p) => p.group === item.group && p.model === item.model
          )
          const branch =
            old?.branch ??
            item.branch ??
            (Object.keys(item.contracts ?? {}).length === 1
              ? Object.keys(item.contracts ?? {})[0]
              : '')
          return (
            <div
              key={JSON.stringify([item.group, item.model])}
              className='flex flex-wrap items-center gap-2 border-b py-2'
            >
              {candidate && (
                <Checkbox
                  aria-label={`${t('Select')} ${item.model}`}
                  checked={Boolean(checked)}
                  disabled={
                    !checked &&
                    (fresh.length >= 20 ||
                      (fresh.length > 0 && fresh[0].scope !== candidate.scope))
                  }
                  onCheckedChange={(v) =>
                    setSelected(
                      v
                        ? [...fresh, candidate]
                        : fresh.filter((s) => s.key !== candidate.key)
                    )
                  }
                />
              )}
              <div className='min-w-0 flex-1 break-all'>
                <strong>{item.model}</strong> · {item.group}{' '}
                {item.channel_id > 0 && `#${item.channel_id}`}
                <p>
                  {priceSyncReasonText(t, item.state)} {item.plugin}{' '}
                  {item.plugin_version}
                  {item.channel_id > 0 &&
                    item.listed !== undefined &&
                    ` · ${item.listed ? t('On channel') : t('Not listed')}`}
                  {item.price_current && ` · ${t('Effective price matches')}`}
                  {item.inspect_only && ` · ${t('Diagnostics only')}`}
                  {item.state === 'plugin_missing' &&
                    item.adapter &&
                    ` · ${t('Built-in adapter available')}`}
                </p>
                {Array.isArray(item.issues) && (
                  <p className='text-muted-foreground'>
                    {item.issues.join(', ')}
                  </p>
                )}
              </div>
              {available.has(item) && (
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  aria-label={`${t('Compare formulas')} · ${item.model}`}
                  aria-expanded={comparing}
                  onClick={() => setComparison(comparing ? null : identity)}
                >
                  {comparing ? t('Close') : t('Compare formulas')}
                </Button>
              )}
              {old?.enabled && !item.inspect_only && (
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  onClick={() =>
                    setEditing({
                      row: item,
                      policy: { ...old, enabled: false },
                    })
                  }
                >
                  {t('Stop managing')}
                </Button>
              )}
              {!item.inspect_only && (
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  disabled={
                    !policies.data ||
                    !Object.values(item.contracts ?? {}).some(Boolean)
                  }
                  onClick={() =>
                    setEditing({
                      row: item,
                      policy: {
                        upstream_id: source,
                        group: item.group,
                        model: item.model,
                        branch,
                        contract: item.contracts?.[branch] ?? '',
                        revision: old?.revision ?? 0,
                        plugin: item.plugin ?? old?.plugin ?? '',
                        plugin_version:
                          item.plugin_version ?? old?.plugin_version ?? '',
                        sha256: item.sha256 ?? old?.sha256 ?? '',
                        protocol: old?.protocol ?? item.protocols?.[0] ?? '',
                        bind: false,
                        install: false,
                        enabled: true,
                        evidence: '',
                      },
                    })
                  }
                >
                  {t('Review')}
                </Button>
              )}
              {comparing && available.has(item) && (
                <div className='min-w-0 basis-full'>
                  <TaskFormulaComparison row={item} />
                </div>
              )}
            </div>
          )
        })}
      </CollapsibleContent>
      {batch.length > 0 && (
        <ConfirmDialog
          open
          onOpenChange={(v) => {
            if (!v && !saving) setBatch([])
          }}
          title={`${t('Approve task pricing')} (${batch.length})`}
          desc={`${batch[0].policy.group} · #${batch[0].channel} · ${
            batch[0].policy.plugin
          } ${batch[0].policy.plugin_version} · ${batch[0].policy.protocol}`}
          className='max-h-[90vh] overflow-auto'
          isLoading={saving}
          disabled={
            saving ||
            batch.some(
              (item) =>
                !item.policy.evidence.trim() ||
                !fresh.some((s) => s.key === item.key)
            )
          }
          handleConfirm={() => void save()}
        >
          <p className='text-sm'>
            {t(
              'Approval allows future price updates for this rule. Verify the protocol and settlement first.'
            )}
          </p>
          <p className='text-sm'>
            {t(
              'Approved models may be listed at the next sync. No plugins will be installed or bound.'
            )}
          </p>
          <p className='text-xs break-all'>
            SHA-256 · {batch[0].policy.sha256}
          </p>
          {batch.map(({ key, policy: p, usage, listed }) => (
            <div key={key} className='grid gap-1 border-t py-2 text-sm'>
              <strong>
                {p.model} · {listed ? t('On channel') : t('Not listed')}
              </strong>
              {usage && <p className='break-all'>{usage}</p>}
              <Label>
                {t('Settlement test reference')}
                <Input
                  aria-label={`${t('Settlement test reference')} ${p.model}`}
                  value={p.evidence}
                  maxLength={128}
                  onChange={(event) => {
                    const evidence = event.target.value
                    setBatch((prev) =>
                      prev.map((s) =>
                        s.key === key
                          ? { ...s, policy: { ...s.policy, evidence } }
                          : s
                      )
                    )
                  }}
                />
              </Label>
            </div>
          ))}
        </ConfirmDialog>
      )}
      {policy && row && (
        <ConfirmDialog
          open
          onOpenChange={(v) => {
            if (!v && !saving) setEditing(null)
          }}
          title={
            policy.enabled ? t('Approve task pricing') : t('Stop managing')
          }
          desc={
            <span className='break-all'>
              {row.group} · {row.model}{' '}
              {row.channel_id > 0 && `#${row.channel_id}`}
            </span>
          }
          className='max-h-[90vh] overflow-auto'
          isLoading={saving}
          disabled={
            saving ||
            (policy.enabled &&
              (!policy.evidence.trim() ||
                !policy.contract ||
                Boolean(row.branch_issues?.[policy.branch]?.length) ||
                !policy.plugin ||
                !policy.protocol ||
                !policy.plugin_version ||
                !/^[0-9a-f]{64}$/i.test(policy.sha256)))
          }
          handleConfirm={() => void save()}
        >
          {policy.enabled && (
            <div className='grid gap-3 text-sm'>
              <p>
                {t(
                  'Approval allows future price updates for this rule. Verify the protocol and settlement first.'
                )}
              </p>
              {row.usage?.[policy.branch] && (
                <p className='break-all'>{row.usage[policy.branch]}</p>
              )}
              <div className='flex flex-wrap gap-2'>
                {Object.keys(row.contracts ?? {})
                  .filter(Boolean)
                  .map((branch) => (
                    <Button
                      key={branch}
                      type='button'
                      size='sm'
                      variant={branch === policy.branch ? 'default' : 'outline'}
                      disabled={
                        !row.contracts?.[branch] ||
                        Boolean(row.branch_issues?.[branch]?.length)
                      }
                      onClick={() =>
                        patch({
                          branch,
                          contract: row.contracts?.[branch] ?? '',
                        })
                      }
                    >
                      {branch} {row.branch_issues?.[branch]?.join(', ')}
                    </Button>
                  ))}
                {row.adapter && row.state === 'plugin_missing' && (
                  <Button
                    type='button'
                    size='sm'
                    variant='outline'
                    onClick={() => patch({ ...row.adapter, install: true })}
                  >
                    {t('Use built-in adapter')}
                  </Button>
                )}
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  disabled={matches.isFetching}
                  onClick={() => void matches.refetch()}
                >
                  {t('Find official plugins')}
                </Button>
                {matches.isError && <p>{t('Check failed')}</p>}
                {matches.data?.length === 0 && <p>{t('No matching plugin')}</p>}
                {matches.data?.map((m) => (
                  <Button
                    key={m.plugin}
                    type='button'
                    variant='outline'
                    size='sm'
                    onClick={() => patch({ ...m, install: true })}
                  >
                    {m.plugin} {m.plugin_version}
                  </Button>
                ))}
              </div>
              {(
                [
                  ['plugin', t('Plugin')],
                  ['plugin_version', t('Version')],
                  ['sha256', 'SHA-256'],
                  ['protocol', t('Protocol')],
                  ['evidence', t('Settlement test reference')],
                ] as const
              ).map(([field, label]) => (
                <Label key={field} className='grid gap-1'>
                  {label}
                  <Input
                    value={policy[field]}
                    onChange={(e) => patch({ [field]: e.target.value })}
                  />
                </Label>
              ))}
              {row.protocols?.length ? <p>{row.protocols.join(', ')}</p> : null}
              <Label>
                <Switch
                  checked={policy.install}
                  onCheckedChange={(install) => patch({ install })}
                />
                {t('Install this exact version automatically')}
              </Label>
              <Label>
                <Switch
                  checked={policy.bind}
                  onCheckedChange={(bind) => patch({ bind })}
                />
                {t('Allow automatic channel binding')}
              </Label>
            </div>
          )}
        </ConfirmDialog>
      )}
      <SecureVerificationDialog {...verification.dialogProps} />
    </Collapsible>
  )
}
