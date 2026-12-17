import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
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
import {
  priceSyncReasonText,
  type TaskPriceRow,
  type TaskPolicy,
  type TaskPricePlugin,
} from './lib/upstream-price-sync'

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
    if (!policy || saving) return
    setSaving(true)
    try {
      const proof = await verification.requestVerification({
        scope: 'price_sync.task.approve',
      })
      if (!proof) return
      await saveTaskPolicy(policy, proof.proof_token)
      setEditing(null)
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
  const visible = [...rows]
  for (const p of active) {
    if (!visible.some((r) => r.model === p.model && r.group === p.group)) {
      visible.push({
        ...p,
        channel_id: 0,
        state: p.enabled ? 'unknown' : 'stopped',
      })
    }
  }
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
        {visible.length === 0 && <p>{t('No results')}</p>}
        {visible.map((item) => {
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
              <div className='min-w-0 flex-1 break-all'>
                <strong>{item.model}</strong> · {item.group}{' '}
                {item.channel_id > 0 && `#${item.channel_id}`}
                <p>
                  {priceSyncReasonText(t, item.state)} {item.plugin}{' '}
                  {item.plugin_version}
                </p>
                {Array.isArray(item.issues) && (
                  <p className='text-muted-foreground'>
                    {item.issues.join(', ')}
                  </p>
                )}
              </div>
              {old?.enabled && (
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
            </div>
          )
        })}
      </CollapsibleContent>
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
                      onClick={() =>
                        patch({
                          branch,
                          contract: row.contracts?.[branch] ?? '',
                        })
                      }
                    >
                      {branch}
                    </Button>
                  ))}
                {row.adapter && (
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
