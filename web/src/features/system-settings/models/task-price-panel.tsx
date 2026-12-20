import { useQuery } from '@tanstack/react-query'
import {
  getCoreRowModel,
  getPaginationRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { DataTablePagination } from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
  SheetFooter,
} from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'

import { getTaskPolicies, saveTaskPolicy } from '../api'
import {
  emptyFilters,
  matchesTaskFilters,
  taskCategory,
  taskTotals,
} from './lib/task-price-filters'
import {
  priceSyncReasonText,
  type TaskPriceRow,
  type TaskCategory,
  type TaskDiagnostics,
  type TaskTarget,
  type PriceSyncUpstream,
  type TaskPolicy,
  type TaskPricePlugin,
} from './lib/upstream-price-sync'
import { TaskFilterBar, TaskFormulaComparison } from './task-price-comparison'

async function officialReleases() {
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
    const matches = new Map<string, TaskPricePlugin[]>()
    for (const p of index.plugins) {
      const release = p.versions.find((v) => v.version === p.latest)
      if (
        release?.sha256 &&
        !index.revoked?.some((v) => v.sha256 === release.sha256)
      ) {
        for (const model of p.models ?? []) {
          const list = matches.get(model) ?? []
          list.push({
            plugin: p.key,
            plugin_version: release.version,
            sha256: release.sha256,
            protocol: '',
          })
          matches.set(model, list)
        }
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
  sources = [],
  snapshot,
  target,
  readOnly = false,
  onRefresh,
  onSettings,
}: {
  rows: TaskPriceRow[]
  source: string
  sources?: PriceSyncUpstream[]
  snapshot?: TaskDiagnostics
  target?: TaskTarget
  readOnly?: boolean
  onRefresh?: () => void
  onSettings?: () => void
}) {
  const { t } = useTranslation()
  const [kind, setKind] = useState<TaskCategory | 'all' | undefined>(
    target?.kind
  )
  const [group, setGroup] = useState(target?.group ?? '')
  const [search, setSearch] = useState(target?.model ?? '')
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 10 })
  const [advice, setAdvice] = useState<TaskPriceRow | null>(null)
  const [editing, setEditing] = useState<{
    row: TaskPriceRow
    policy: TaskPolicy
  } | null>(null)
  const [saving, setSaving] = useState(false)
  const [selected, setSelected] = useState<BatchItem[]>([])
  const [batch, setBatch] = useState<BatchItem[]>([])
  const [showFilters, setShowFilters] = useState(false)
  const [filters, setFilters] = useState(emptyFilters)
  const [comparison, setComparison] = useState<string | null>(null)
  const verification = useSecureVerification()
  const policies = useQuery({
    queryKey: ['price-sync', 'task-policies'],
    queryFn: getTaskPolicies,
    retry: false,
  })
  const row = editing?.row
  const policy = editing?.policy
  const matches = useQuery({
    queryKey: ['price-sync', 'official-releases'],
    queryFn: officialReleases,
    select: (data) => data.get(row?.model ?? '') ?? [],
    enabled: !!row && row.state === 'plugin_missing' && !row.inspect_only,
    staleTime: 60000,
    retry: false,
  })
  function patch(changes: Partial<TaskPolicy>) {
    setEditing(
      (prev) => prev && { ...prev, policy: { ...prev.policy, ...changes } }
    )
  }
  async function save() {
    if (
      (!policy && batch.length < 2) ||
      saving ||
      (readOnly && policy?.enabled !== false)
    ) {
      return
    }
    const stamp = {
      batch: snapshot?.batch,
      checked_at: snapshot?.checked_at,
      channel_id: row?.channel_id,
    }
    setSaving(true)
    try {
      const proof = await verification.requestVerification({
        scope: 'price_sync.task.approve',
      })
      if (!proof) return
      if (policy) {
        await saveTaskPolicy(policy, proof.proof_token, stamp)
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
          proof.proof_token,
          stamp
        )
      }
      setEditing(null)
      setBatch([])
      setSelected([])
      await policies.refetch()
      onRefresh?.()
      toast.success(t('Settings saved'))
    } catch (err) {
      const failure = AuthOperationError.from(err)
      if (failure.code !== 'AUTH_CANCELLED') handleServerError(failure)
    } finally {
      setSaving(false)
    }
  }
  const active = (policies.data ?? []).filter(
    (p) => !source || p.upstream_id === source
  )
  const allRows = rows.filter((r) => !source || r.upstream_id === source)
  const available = new Map(
    rows.map((item) => {
      const current =
        !readOnly &&
        !policies.isError &&
        policies.data &&
        !active.some(
          (p) =>
            p.upstream_id === item.upstream_id &&
            p.group === item.group &&
            p.model === item.model
        )
          ? batchItem(item, item.upstream_id)
          : undefined
      return [item, current]
    })
  )
  for (const p of active) {
    if (
      !allRows.some(
        (r) =>
          r.upstream_id === p.upstream_id &&
          r.model === p.model &&
          r.group === p.group
      )
    ) {
      allRows.push({
        ...p,
        managed: true,
        channel_id: 0,
        state: p.enabled ? 'unknown' : 'stopped',
      })
    }
  }
  const scoped = allRows.filter((r) => !group || r.group === group)
  const counts = taskTotals(scoped)
  let current: TaskCategory | 'all' = kind ?? 'all'
  if (!kind && !search) {
    if (counts.approval) current = 'approval'
    else if (counts.adaptation) current = 'adaptation'
  }
  const visible = scoped.filter(
    (item) =>
      (current === 'all' || taskCategory(item) === current) &&
      item.model.toLowerCase().includes(search.trim().toLowerCase()) &&
      matchesTaskFilters(item, filters)
  )
  const table = useReactTable({
    data: visible,
    columns: [],
    state: { pagination },
    onPaginationChange: setPagination,
    autoResetPageIndex: false,
    getCoreRowModel: getCoreRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
  })
  function resetSelection() {
    setPagination({ pageIndex: 0, pageSize: 10 })
    setSelected([])
    setComparison(null)
    setBatch([])
  }
  const eligible = new Set(visible.map((item) => available.get(item)?.key))
  const fresh = selected.filter((s) => eligible.has(s.key))
  const blocked =
    policy?.enabled &&
    (readOnly ||
      !policy.evidence.trim() ||
      !policy.contract ||
      Boolean(row?.branch_issues?.[policy.branch]?.length) ||
      !policy.plugin ||
      !policy.protocol ||
      !policy.plugin_version ||
      !/^[0-9a-f]{64}$/i.test(policy.sha256) ||
      ((row?.state === 'plugin_missing' ||
        row?.state === 'binding_required' ||
        !row?.channel_id) &&
        !policy.bind) ||
      (row?.state === 'plugin_missing' && !policy.install))
  const listed = fresh.filter((r) => r.listed).length
  return (
    <div className='min-w-0 space-y-3 text-sm'>
      {policies.isError && (
        <p role='alert'>
          {t('Check failed')}{' '}
          <Button
            size='sm'
            variant='outline'
            onClick={() => void policies.refetch()}
          >
            {t('Retry')}
          </Button>
        </p>
      )}
      {group && (
        <Button
          size='sm'
          variant='outline'
          onClick={() => {
            setGroup('')
            resetSelection()
          }}
        >
          {group} ×
        </Button>
      )}
      <div className='flex flex-wrap gap-1.5 max-sm:[&>button]:grow max-sm:[&>button]:basis-[28%]'>
        {(
          [
            ['approval', t('Approval required')],
            ['adaptation', t('Needs adaptation')],
            ['diagnostic', t('Diagnostics only')],
            ['managed', t('Managed')],
            ['all', t('All')],
          ] as const
        ).map(([key, label]) => (
          <Button
            type='button'
            key={key}
            size='sm'
            variant={current === key ? 'secondary' : 'ghost'}
            aria-pressed={current === key}
            onClick={() => {
              setKind(key)
              resetSelection()
            }}
          >
            {label} ({formatNumber(key === 'all' ? scoped.length : counts[key])}
            )
          </Button>
        ))}
      </div>
      <div className='flex flex-wrap items-center gap-2'>
        <Input
          className='min-w-28 flex-1'
          type='search'
          value={search}
          placeholder={t('Search models')}
          aria-label={t('Search models')}
          onChange={(e) => {
            setSearch(e.target.value)
            resetSelection()
          }}
        />
        <Button
          className='sm:hidden'
          size='sm'
          variant='outline'
          aria-expanded={showFilters}
          onClick={() => setShowFilters(!showFilters)}
        >
          {t('Filters')}
          {Object.values(filters).filter(Boolean).length || ''}
        </Button>
        {(current === 'approval' || current === 'all') &&
          counts.approval > 0 && (
            <Button
              type='button'
              variant='outline'
              disabled={
                readOnly ||
                fresh.length < 2 ||
                fresh.length !== selected.length ||
                saving
              }
              onClick={() => setBatch(fresh)}
            >
              {t('Batch approval')} ({fresh.length}/20)
            </Button>
          )}
        {selected.length > 0 && (
          <Button variant='ghost' size='sm' onClick={() => setSelected([])}>
            {t('Cancel')}
          </Button>
        )}
      </div>
      <div className={showFilters ? undefined : 'hidden sm:block'}>
        <TaskFilterBar
          rows={scoped}
          filters={filters}
          change={(next) => {
            setFilters(next)
            resetSelection()
          }}
        />
      </div>
      {fresh.length > 0 && (
        <div role='status' className='text-muted-foreground text-xs'>
          {t('On channel')} {listed} · {t('Not on channel')}{' '}
          {fresh.length - listed} ·{' '}
          {t(
            'Select 2–20 models with the same upstream, group, channel, plugin version and protocol.'
          )}
        </div>
      )}
      {!visible.length && (
        <p role='status' className='text-muted-foreground py-6 text-center'>
          {t('No results')}
        </p>
      )}
      {visible.length > 0 && (
        <div className='min-w-0 rounded-lg border'>
          {table.getRowModel().rows.map(({ original: item }) => {
            const candidate = available.get(item)
            const identity = JSON.stringify([
              item.upstream_id,
              item.channel_id,
              item.group,
              item.model,
            ])
            const comparing = comparison === identity
            let status = t('Unknown')
            if (item.inspect_only) status = t('Diagnostics only')
            else if (item.listed !== undefined) {
              status = item.listed ? t('On channel') : t('Not on channel')
              if (item.listed && item.channel_enabled === false) {
                status = t('Disabled')
              }
              if (item.listed && item.channel_enabled === true) {
                status = t('Listed for sale')
              }
            }
            let annotation = item.plugin
            if (item.inspect_only) annotation = t('Excluded')
            else if (item.adapter && item.state === 'plugin_missing') {
              annotation = t('Built-in adapter available')
            }
            let viewLabel = t('View details')
            if (item.inspect_only) viewLabel = t('View reason')
            else if (item.state === 'protocol_mismatch') {
              viewLabel = t('Check protocol')
            }
            let reviewLabel = t('Approve')
            if (item.state === 'plugin_missing') reviewLabel = t('Match plugin')
            else if (item.state === 'branch_ambiguous') {
              reviewLabel = t('Check branch')
            }
            const checked =
              candidate && fresh.some((s) => s.key === candidate.key)
            const old = active.find(
              (p) =>
                p.upstream_id === item.upstream_id &&
                p.group === item.group &&
                p.model === item.model
            )
            const branch =
              old?.branch ??
              item.branch ??
              (Object.keys(item.contracts ?? {}).length === 1
                ? Object.keys(item.contracts ?? {})[0]
                : '')
            return (
              <div
                key={identity}
                className='grid min-w-0 grid-cols-[auto_1fr] items-center gap-x-3 gap-y-2 border-b p-3 last:border-0 lg:grid-cols-[1.25rem_minmax(0,2fr)_minmax(5rem,0.7fr)_minmax(0,1.3fr)_auto]'
              >
                {!candidate ? (
                  <span />
                ) : (
                  <Checkbox
                    aria-label={`${t('Select')} ${item.model}`}
                    checked={Boolean(checked)}
                    disabled={
                      !checked &&
                      (fresh.length >= 20 ||
                        (fresh.length > 0 &&
                          fresh[0].scope !== candidate.scope))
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

                <div className='min-w-0 [overflow-wrap:anywhere]'>
                  <strong>{item.model}</strong>
                  <p className='text-muted-foreground text-xs'>
                    {sources.find((u) => u.id === item.upstream_id)?.name ??
                      item.upstream_id}{' '}
                    · {item.group}{' '}
                    {item.channel_id > 0 && `#${item.channel_id}`}
                  </p>
                </div>
                <div className='col-start-2 lg:col-auto'>
                  <StatusBadge
                    variant={
                      item.listed &&
                      item.channel_enabled !== false &&
                      !item.inspect_only
                        ? 'success'
                        : 'neutral'
                    }
                    label={status}
                  />
                </div>
                <div className='col-start-2 [overflow-wrap:anywhere] lg:col-auto'>
                  {item.price_current && item.state === 'approval_required'
                    ? t('Effective price matches')
                    : priceSyncReasonText(t, item.state)}
                  <p className='text-muted-foreground text-xs'>{annotation}</p>
                </div>
                <div className='col-start-2 flex flex-wrap gap-1 lg:col-auto'>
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
                  {item.inspect_only ||
                  readOnly ||
                  !Object.values(item.contracts ?? {}).some(Boolean) ||
                  [
                    'protocol_mismatch',
                    'route_conflict',
                    'price_conflict',
                    'invalid_rule',
                    'usage_mismatch',
                    'unknown',
                    'alias_review',
                    'binding_limit',
                  ].includes(item.state) ||
                  (item.state === 'approval_required' && !candidate) ? (
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      onClick={() => setAdvice(item)}
                    >
                      {viewLabel}
                    </Button>
                  ) : (
                    <Button
                      type='button'
                      size='sm'
                      variant='default'
                      disabled={
                        !policies.data ||
                        !Object.values(item.contracts ?? {}).some(Boolean)
                      }
                      onClick={() =>
                        setEditing({
                          row: item,
                          policy: {
                            upstream_id: item.upstream_id,
                            group: item.group,
                            model: item.model,
                            branch,
                            contract: item.contracts?.[branch] ?? '',
                            revision: old?.revision ?? 0,
                            plugin: item.plugin ?? old?.plugin ?? '',
                            plugin_version:
                              item.plugin_version ?? old?.plugin_version ?? '',
                            sha256: item.sha256 ?? old?.sha256 ?? '',
                            protocol:
                              old?.protocol ?? item.protocols?.[0] ?? '',
                            bind: false,
                            install: false,
                            enabled: true,
                            evidence: '',
                          },
                        })
                      }
                    >
                      {reviewLabel}
                    </Button>
                  )}

                  {available.has(item) && (
                    <Button
                      type='button'
                      size='sm'
                      variant='ghost'
                      aria-label={`${t('Compare formulas')} · ${item.model}`}
                      aria-expanded={comparing}
                      onClick={() => setComparison(comparing ? null : identity)}
                    >
                      {comparing ? t('Close') : t('Compare formulas')}
                    </Button>
                  )}
                </div>
                {comparing && (
                  <div className='col-span-full min-w-0'>
                    <TaskFormulaComparison row={item} />
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
      {visible.length > 10 && <DataTablePagination table={table} compact />}
      {advice && (
        <Sheet
          open
          onOpenChange={(v) => {
            if (!v) setAdvice(null)
          }}
        >
          <SheetContent className='w-full overflow-y-auto sm:max-w-xl'>
            <SheetHeader>
              <SheetTitle className='break-all'>{advice.model}</SheetTitle>
              <SheetDescription>
                {advice.group} · {priceSyncReasonText(t, advice.state)}
              </SheetDescription>
            </SheetHeader>
            <div className='space-y-3 px-4 pb-4 [overflow-wrap:anywhere]'>
              <TaskAdvice item={advice} />
              {advice.inspect_only && onSettings && (
                <Button
                  variant='outline'
                  onClick={() => {
                    setAdvice(null)
                    onSettings()
                  }}
                >
                  {t('Sync settings')}
                </Button>
              )}
              <TaskFormulaComparison row={advice} />
            </div>
          </SheetContent>
        </Sheet>
      )}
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
            readOnly ||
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
                {p.model} · {listed ? t('On channel') : t('Not on channel')}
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
        <Sheet
          open
          onOpenChange={(v) => {
            if (!v && !saving) setEditing(null)
          }}
        >
          <SheetContent className='w-full gap-2 sm:max-w-2xl'>
            <SheetHeader>
              <SheetTitle>
                {policy.enabled
                  ? t('Approve task pricing')
                  : t('Stop managing')}
              </SheetTitle>
              <SheetDescription className='break-all'>
                {row.group} · {row.model}{' '}
                {row.channel_id > 0 && `#${row.channel_id}`}
              </SheetDescription>
            </SheetHeader>
            <div className='min-h-0 flex-1 overflow-y-auto px-4 pb-4'>
              {policy.enabled && (
                <div className='grid gap-3 text-sm'>
                  <TaskAdvice item={row} />
                  <p className='text-destructive'>
                    {t('Approval may list this model at the next sync.')}
                  </p>
                  <TaskFormulaComparison row={row} />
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
                          variant={
                            branch === policy.branch ? 'default' : 'outline'
                          }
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
                    {matches.data?.length === 0 && (
                      <p>{t('No matching plugin')}</p>
                    )}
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
                        maxLength={field === 'evidence' ? 128 : undefined}
                        value={policy[field]}
                        onChange={(e) => patch({ [field]: e.target.value })}
                      />
                    </Label>
                  ))}
                  {row.protocols?.length ? (
                    <p>{row.protocols.join(', ')}</p>
                  ) : null}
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
            </div>
            <SheetFooter>
              {blocked && (
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Check the branch, plugin, protocol, permissions and settlement reference.'
                  )}
                </p>
              )}
              <div className='flex flex-wrap justify-end gap-2'>
                <Button
                  variant='outline'
                  disabled={saving}
                  onClick={() => setEditing(null)}
                >
                  {t('Cancel')}
                </Button>
                <Button
                  disabled={saving || blocked}
                  onClick={() => void save()}
                >
                  {t('Continue')}
                </Button>
              </div>
            </SheetFooter>
          </SheetContent>
        </Sheet>
      )}
      <SecureVerificationDialog {...verification.dialogProps} />
    </div>
  )
}

export function TaskAdvice({ item }: { item: TaskPriceRow }) {
  const { t } = useTranslation()
  let advice = t('Recheck task pricing')
  if (item.inspect_only) advice = t('Excluded groups are for diagnostics only.')
  else if (item.state === 'plugin_missing') {
    advice = t(
      'Check official plugins and built-in adapters in isolation before installation.'
    )
  } else if (item.state === 'protocol_mismatch') {
    advice = t(
      'Verify the channel type, submission route and usage fields on an isolated channel. Keep existing routes unchanged.'
    )
  } else if (item.state === 'branch_ambiguous') {
    advice = t(
      'Confirm the actual route and settlement before selecting a branch.'
    )
  } else if (item.state === 'approval_required' && item.price_current) {
    advice = t('Verify the final charge and enter a settlement reference.')
  } else if (item.state === 'binding_required') {
    advice = t('Check the channel binding before approval.')
  } else if (item.state === 'synced') advice = t('In step')
  return (
    <div className='bg-muted/40 space-y-1 rounded-md p-3 text-sm [overflow-wrap:anywhere]'>
      <p>{advice}</p>
      {item.issues?.length ? <p>{item.issues.join(', ')}</p> : null}
      {item.state === 'branch_ambiguous' &&
        Object.entries(item.usage ?? {}).map(([key, usage]) => (
          <p key={key}>
            {key} · {usage} ·{' '}
            {item.branch_issues?.[key]?.join(', ') || t('Check plugin routing')}
          </p>
        ))}
    </div>
  )
}

export function TaskRecommendations({
  rows,
  onTasks,
}: {
  rows: TaskPriceRow[]
  onTasks: (target: TaskTarget) => void
}) {
  const { t } = useTranslation()
  const todo = rows
    .filter((r) => ['adaptation', 'approval'].includes(taskCategory(r)))
    .sort((a, b) => Number(!!a.price_current) - Number(!!b.price_current))
  const releases = useQuery({
    queryKey: ['price-sync', 'official-releases'],
    queryFn: officialReleases,
    enabled: todo.some((r) => r.state === 'plugin_missing'),
    retry: false,
    staleTime: 60000,
  })
  const table = useReactTable({
    data: todo,
    columns: [],
    getCoreRowModel: getCoreRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    autoResetPageIndex: false,
  })
  return (
    <div className='min-w-0 space-y-3'>
      <div className='flex flex-wrap items-center gap-2'>
        <StatusBadge variant='info' label={t('Recommendations only')} />
        <span>
          {t(
            'Manual approval is required. Recommendations never install plugins, bind channels, change prices or list models.'
          )}
        </span>
      </div>
      {releases.isError && (
        <div role='alert'>
          {t('Check failed')} · {t('Find official plugins')}{' '}
          <Button
            size='sm'
            variant='outline'
            onClick={() => void releases.refetch()}
          >
            {t('Retry')}
          </Button>
        </div>
      )}
      {!todo.length && <p role='status'>{t('No results')}</p>}
      {table.getRowModel().rows.map(({ original: item }) => {
        const candidates =
          item.state === 'plugin_missing'
            ? releases.data?.get(item.model)
            : undefined
        return (
          <div
            key={JSON.stringify([item.upstream_id, item.group, item.model])}
            className='space-y-2 border-b pb-3 [overflow-wrap:anywhere]'
          >
            <div className='flex flex-wrap items-center gap-2'>
              <strong>{item.model}</strong>
              <span className='text-muted-foreground'>
                {item.upstream_id} · {item.group}{' '}
                {item.channel_id > 0 && `#${item.channel_id}`} ·{' '}
                {priceSyncReasonText(t, item.state)}
              </span>
              <Button
                size='sm'
                variant='outline'
                className='ms-auto'
                onClick={() =>
                  onTasks({
                    source: item.upstream_id,
                    group: item.group,
                    model: item.model,
                    kind: taskCategory(item),
                  })
                }
              >
                {t('Task pricing')}
              </Button>
            </div>
            {item.plugin && (
              <p>
                {item.plugin} {item.plugin_version} ·{' '}
                {item.protocols?.join(', ')}
              </p>
            )}
            {item.state === 'plugin_missing' && (
              <div>
                {item.adapter && (
                  <p>
                    {t('Built-in adapter available')} · {item.adapter.plugin}{' '}
                    {item.adapter.plugin_version} · {item.adapter.protocol}
                  </p>
                )}
                {releases.isFetching && t('Loading...')}
                {!releases.isFetching &&
                  (candidates?.length
                    ? candidates.map((p) => (
                        <p key={p.plugin}>
                          {p.plugin} · {p.plugin_version}
                        </p>
                      ))
                    : releases.data && t('No matching plugin'))}
              </div>
            )}
            <TaskAdvice item={item} />
          </div>
        )
      })}
      {todo.length > 10 && <DataTablePagination table={table} compact />}
    </div>
  )
}
