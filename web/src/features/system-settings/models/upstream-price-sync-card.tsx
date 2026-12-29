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
import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { LockKeyhole } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Form } from '@/components/ui/form'
import {
  Select,
  SelectTrigger,
  SelectItem,
  SelectContent,
  SelectValue,
} from '@/components/ui/select'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs'
import { formatTimestampToDate, formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { getTaskRows, updatePriceSyncUpstreams } from '../api'
import { SettingsCard } from '../components/settings-card'
import { SettingsForm } from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { usePriceSyncCommand } from '../hooks/use-price-sync-command'
import { useUpdateOption } from '../hooks/use-update-option'
import { taskTotals } from './lib/task-price-filters'
import {
  PRICE_SYNC_CREDENTIALS_KEY,
  PRICE_SYNC_KEYS,
  packPriceSyncChannels,
  packPriceSyncUpstreams,
  priceSyncSettingsSchema,
  priceSyncUpdates,
  type PriceSyncReport,
  type TaskTarget,
  splitGroups,
  type PriceSyncSettings,
} from './lib/upstream-price-sync'
import { TaskAutomation } from './task-automation'
import { TaskPricePanel, TaskRecommendations } from './task-price-panel'
import { UpstreamPriceSyncAdmission } from './upstream-price-sync-admission'
import { UpstreamPriceSyncNotify } from './upstream-price-sync-notify'
import {
  SyncRequestStatus,
  UpstreamPriceSyncReport,
} from './upstream-price-sync-report'
import { UpstreamPriceSyncRules } from './upstream-price-sync-rules'
import { UpstreamPriceSyncSwitches } from './upstream-price-sync-switches'
import { UpstreamPriceSyncSyncedChannels } from './upstream-price-sync-synced-channels'
import { UpstreamPriceSyncUpstreams } from './upstream-price-sync-upstreams'

type UpstreamPriceSyncCardProps = {
  defaultValues: PriceSyncSettings
  report: PriceSyncReport | null
}

export function UpstreamPriceSyncCard(props: UpstreamPriceSyncCardProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const updateOption = useUpdateOption()
  const [saving, setSaving] = useState(false)
  const [upstreamTokens, setUpstreamTokens] = useState<Record<string, string>>(
    {}
  )
  const commands = usePriceSyncCommand(props.report)
  const form = useForm<PriceSyncSettings>({
    resolver: zodResolver(priceSyncSettingsSchema),
    defaultValues: props.defaultValues,
  })
  // The stored settings the form was filled with. Stored settings that change
  // while the form holds edits not saved yet (a save that stopped halfway,
  // the service adding the channels it creates) do not replace those edits.
  const loaded = useRef(props.defaultValues)
  useEffect(() => {
    if (saving) return
    const edited =
      JSON.stringify(form.getValues()) !== JSON.stringify(loaded.current)
    if (
      edited ||
      JSON.stringify(props.defaultValues) === JSON.stringify(loaded.current)
    ) {
      return
    }
    loaded.current = props.defaultValues
    form.reset(props.defaultValues)
  }, [form, props.defaultValues, saving])

  const [tab, setTab] = useState('tasks')
  const [target, setTarget] = useState<TaskTarget>(() => {
    const params = new URLSearchParams(window.location.hash.slice(1))
    const id = params.get('upstream')
    if (!id || !props.defaultValues.upstreams.some((up) => up.id === id)) {
      return {}
    }
    return {
      source: id,
      group: params.get('group')?.slice(0, 191),
      model: params.get('model')?.slice(0, 191),
    }
  })
  const [bindingsOpen, setBindingsOpen] = useState(false)
  const bindingsRef = useRef<HTMLDivElement>(null)
  const groupOrigin = useRef<HTMLButtonElement | null>(null)
  const [next, setNext] = useState<{ tab: string; target?: TaskTarget } | null>(
    null
  )
  const [recipientDraft, setRecipientDraft] = useState(false)
  const [focusId, setFocusId] = useState<number>()
  const [resetKey, setResetKey] = useState(0)
  const [now, setNow] = useState(() => Date.now() / 1000)
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now() / 1000), 30000)
    return () => window.clearInterval(timer)
  }, [])
  const settings = props.defaultValues
  const task = props.report?.task_pricing
  const pages = useQuery({
    queryKey: ['price-sync', 'task-rows', task?.batch, task?.checked_at],
    queryFn: ({ signal }) =>
      getTaskRows(task?.batch ?? '', task?.total ?? 0, signal),
    enabled: !!task?.batch && task.total > task.rows.length,
    retry: false,
    staleTime: Infinity,
    gcTime: 0,
  })
  const unique = new Map<string, NonNullable<typeof task>['rows'][number]>()
  for (const r of pages.data ?? task?.rows ?? []) {
    const up = settings.upstreams.find((u) => u.id === r.upstream_id)
    const excluded = up && splitGroups(up.excluded_groups).includes(r.group)
    const key = JSON.stringify([r.upstream_id, r.group, r.model])
    unique.set(key, excluded ? { ...r, inspect_only: true } : r)
  }
  const rows = [...unique.values()]
  const incomplete = !!task && task.total !== rows.length
  const outdated =
    !!task &&
    ((task.total > 0 && !task.batch) ||
      task.stale ||
      now - task.checked_at > 3600 ||
      task.checked_at > now + 60)
  const source =
    target.source && settings.upstreams.some((u) => u.id === target.source)
      ? target.source
      : ''
  const scope = rows.filter((r) => !source || r.upstream_id === source)
  const counts =
    incomplete && !source && task?.counts ? task.counts : taskTotals(scope)
  const report = props.report && {
    ...props.report,
    task_pricing: task && { ...task, rows },
  }
  const dirty =
    form.formState.isDirty ||
    Object.values(upstreamTokens).some(Boolean) ||
    recipientDraft
  const go = (page: string, filter?: TaskTarget) => {
    if (saving) return
    if (dirty) {
      setNext({ tab: page, target: filter })
      return
    }
    if (filter) setTarget(filter)
    if (page === 'groups' && tab !== 'groups' && groupOrigin.current) {
      const previous = groupOrigin.current
      requestAnimationFrame(() => {
        if (previous.isConnected) {
          previous.focus({ preventScroll: true })
          previous.scrollIntoView?.({ block: 'center' })
        }
      })
    }
    if (page !== 'groups') {
      setBindingsOpen(false)
      setFocusId(undefined)
    }
    setTab(page)
  }
  const tasks = (filter: TaskTarget) => {
    if (
      tab === 'groups' &&
      document.activeElement instanceof HTMLButtonElement
    ) {
      groupOrigin.current = document.activeElement
    }
    go('tasks', filter)
  }
  const onSubmit = async (values: PriceSyncSettings) => {
    // Only what was edited here: settings stored meanwhile stay as stored.
    const updates = priceSyncUpdates(values, loaded.current)
    const tokens = Object.fromEntries(
      values.upstreams.flatMap((upstream) => {
        const secret = upstreamTokens[upstream.id]?.trim()
        return secret ? [[upstream.id, secret]] : []
      })
    )
    const upstreamsChanged = updates.some(
      (update) => update.key === PRICE_SYNC_KEYS.upstreams
    )
    const bindingsChanged = updates.some(
      (update) => update.key === PRICE_SYNC_KEYS.channels
    )
    const defaultMarkupChanged =
      values.default_markup !== loaded.current.default_markup
    const defaultLimitChanged = values.max_ratio !== loaded.current.max_ratio
    if (updates.length === 0 && Object.keys(tokens).length === 0) {
      toast.info(t('No changes to save'))
      return
    }
    setSaving(true)
    let saved = false
    try {
      const enable = updates.find(
        (update) =>
          update.key === PRICE_SYNC_KEYS.enabled && update.value === true
      )
      const unlock = updates.find(
        (update) =>
          update.key === PRICE_SYNC_KEYS.locked && update.value === false
      )
      for (const update of updates) {
        if (
          update === enable ||
          update === unlock ||
          update.key === PRICE_SYNC_KEYS.upstreams ||
          update.key === PRICE_SYNC_KEYS.channels ||
          update.key === PRICE_SYNC_KEYS.default_markup ||
          update.key === PRICE_SYNC_KEYS.max_ratio
        ) {
          continue
        }
        await updateOption.mutateAsync(update)
      }
      if (
        upstreamsChanged ||
        bindingsChanged ||
        defaultMarkupChanged ||
        defaultLimitChanged ||
        Object.keys(tokens).length > 0
      ) {
        const status = await updatePriceSyncUpstreams(
          packPriceSyncUpstreams(loaded.current.upstreams),
          packPriceSyncUpstreams(values.upstreams),
          tokens,
          {
            ...(bindingsChanged
              ? {
                  expected_channels: packPriceSyncChannels(
                    loaded.current.channels
                  ),
                  channels: packPriceSyncChannels(values.channels),
                }
              : {}),
            ...(defaultMarkupChanged
              ? { default_markup: values.default_markup }
              : {}),
            ...(defaultLimitChanged ? { max_ratio: values.max_ratio } : {}),
          }
        )
        queryClient.setQueryData(PRICE_SYNC_CREDENTIALS_KEY, status)
        setUpstreamTokens({})
        loaded.current = {
          ...loaded.current,
          upstreams: values.upstreams,
          default_markup: values.default_markup,
          max_ratio: values.max_ratio,
          ...(bindingsChanged ? { channels: values.channels } : {}),
        }
      }
      if (unlock) await updateOption.mutateAsync(unlock)
      if (enable) await updateOption.mutateAsync(enable)
      saved = true
    } catch (error) {
      handleServerError(error, t('Failed to update setting'))
    } finally {
      if (saved) {
        loaded.current = values
        form.reset(values)
        setFocusId(undefined)
        if (next && !recipientDraft) {
          setTab(next.tab)
          if (next.target) setTarget(next.target)
          setNext(null)
        }
        await queryClient.invalidateQueries({ queryKey: ['system-options'] })
      }
      setSaving(false)
    }
  }

  const submit = form.handleSubmit(onSubmit)

  return (
    <SettingsSection title={t('Upstream Price Sync')}>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-1 text-xs'>
          {settings.upstreams.length > 1 ? (
            <Select
              items={[
                { value: '', label: t('All upstreams') },
                ...settings.upstreams.map((u) => ({
                  value: u.id,
                  label: u.name,
                })),
              ]}
              value={source}
              onValueChange={(value) => go(tab, { source: value ?? '' })}
            >
              <SelectTrigger aria-label={t('Upstream')} className='max-w-48'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value=''>{t('All upstreams')}</SelectItem>
                {settings.upstreams.map((u) => (
                  <SelectItem value={u.id} key={u.id}>
                    {u.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : (
            settings.upstreams[0]?.name
          )}
          <span>
            {settings.enabled ? t('Allow changes') : t('Report only')} ·{' '}
            {settings.locked ? t('Locked') : t('Unlocked')}
          </span>
          <span>
            {t('Upstream sync interval')} ·{' '}
            {formatNumber(settings.upstream_seconds)} s
          </span>
          {!!report?.checked_at && (
            <span>
              {t('Last full check')} ·{' '}
              {formatTimestampToDate(report.checked_at)}
            </span>
          )}
          {!!task?.checked_at && (
            <span>
              {t('Task pricing')} · {formatTimestampToDate(task.checked_at)}
            </span>
          )}
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <Button
            size='sm'
            variant='outline'
            disabled={commands.busy || dirty || saving}
            onClick={() => commands.send.mutate({ action: 'recheck_task' })}
          >
            {t('Recheck task pricing')}
          </Button>
          {report?.preview_supported && (
            <Button
              size='sm'
              disabled={commands.busy || dirty || saving}
              onClick={() =>
                commands.send.mutate({ action: 'recheck_task', preview: true })
              }
            >
              {t('Preview sync')}
            </Button>
          )}
        </div>
      </div>
      <SyncRequestStatus commands={commands} />
      {!report && (
        <p role='status'>
          {t(
            'No report yet. Once the price sync service of the deploy kit runs with its token, it reports here within a minute.'
          )}
        </p>
      )}
      {(incomplete || outdated) && (
        <div className='text-destructive text-sm' role='alert'>
          {incomplete && (
            <span>
              {pages.isFetching
                ? t('Loading...')
                : t('Some results are omitted')}{' '}
              · {rows.length}/{task?.total}{' '}
            </span>
          )}
          {t('Recheck incomplete or outdated results before approving.')}
          {pages.isError && (
            <Button
              size='sm'
              variant='outline'
              onClick={() => void pages.refetch()}
            >
              {t('Retry')}
            </Button>
          )}
        </div>
      )}
      {props.defaultValues.locked && (
        <Alert variant='destructive'>
          <LockKeyhole aria-hidden='true' />
          <AlertTitle>{t('The global lock is on')}</AlertTitle>
          <AlertDescription>
            {t(
              'The global lock pauses routine changes. Ratio limits still delist groups when changes are allowed.'
            )}
          </AlertDescription>
        </Alert>
      )}
      <Tabs
        value={tab}
        onValueChange={(value) => go(String(value))}
        className='min-w-0 gap-4'
      >
        <TabsList
          variant='line'
          className='w-full flex-wrap justify-start gap-x-2 gap-y-2 border-b group-data-horizontal/tabs:h-auto max-sm:[&>button]:basis-[28%] max-sm:[&>button]:whitespace-normal'
        >
          <TabsTrigger value='tasks'>
            {t('Task pricing')} ({counts.approval + counts.adaptation})
          </TabsTrigger>
          <TabsTrigger value='groups'>{t('Groups and channels')}</TabsTrigger>
          <TabsTrigger value='recommend'>{t('Automatic approval')}</TabsTrigger>
          <TabsTrigger value='history'>{t('Run history')}</TabsTrigger>
          <TabsTrigger value='settings'>{t('Sync settings')}</TabsTrigger>
        </TabsList>
        <TabsContent value='tasks' className='min-w-0'>
          <TaskPricePanel
            key={JSON.stringify([target, source])}
            lastCommand={commands.lastCommand}
            onRecheck={async () =>
              (await commands.send.mutateAsync({ action: 'recheck_task' })).id
            }
            checking={commands.busy}
            source={source}
            sources={settings.upstreams}
            rows={rows}
            snapshot={task}
            target={target}
            readOnly={!!outdated || incomplete || commands.busy || !task}
            followDisabled={
              dirty || !settings.enabled || settings.locked || !task?.batch
            }
            onSettings={() => go('settings')}
            onRefresh={() => commands.send.mutate({ action: 'recheck_task' })}
          />
        </TabsContent>
        <TabsContent value='recommend' className='min-w-0 space-y-4'>
          <TaskAutomation
            key={JSON.stringify([source, task?.batch])}
            source={source}
            rows={scope}
            snapshot={task}
            readOnly={
              !!outdated ||
              incomplete ||
              commands.busy ||
              !task?.batch ||
              dirty ||
              !settings.enabled ||
              settings.locked
            }
          />
          <TaskRecommendations key={source} rows={scope} onTasks={tasks} />
        </TabsContent>
        <TabsContent value='history' className='min-w-0 space-y-4'>
          <UpstreamPriceSyncReport
            report={report}
            enabled={settings.enabled}
            commands={commands}
            onTasks={tasks}
          />
        </TabsContent>
        <Form {...form}>
          {(tab === 'groups' || tab === 'settings') && (
            <SettingsPageFormActions onSave={submit} isSaving={saving} />
          )}
          <TabsContent value='groups' keepMounted className='min-w-0 space-y-4'>
            <Button
              type='button'
              variant='outline'
              size='sm'
              aria-expanded={bindingsOpen}
              disabled={dirty}
              onClick={() => {
                setFocusId(undefined)
                setBindingsOpen(!bindingsOpen)
                if (!bindingsOpen) {
                  requestAnimationFrame(() =>
                    bindingsRef.current?.scrollIntoView?.({ block: 'start' })
                  )
                }
              }}
            >
              {t('Synced channels')}
            </Button>
            {report && (
              <UpstreamPriceSyncAdmission
                report={report}
                upstreams={settings.upstreams}
                source={source}
                onTasks={tasks}
                editing={dirty}
                onBinding={(id, src, group) => {
                  if (dirty) return
                  setBindingsOpen(true)
                  if (!id) {
                    form.setValue(
                      'channels',
                      [
                        ...form.getValues('channels'),
                        {
                          channel_id: 0,
                          upstream_id: settings.upstreams.some(
                            (u) => u.id === src
                          )
                            ? src
                            : '',
                          upstream_group: group,
                          markup: 0,
                          max_ratio: 0,
                          auto_apply: false,
                          auto_created: false,
                        },
                      ],
                      { shouldDirty: true }
                    )
                  }
                  setFocusId(id || undefined)
                  requestAnimationFrame(() =>
                    bindingsRef.current?.scrollIntoView?.({
                      block: id ? 'start' : 'end',
                    })
                  )
                }}
              />
            )}
            {bindingsOpen && (
              <SettingsForm onSubmit={submit} className='gap-y-4'>
                <div ref={bindingsRef} className='min-w-0 scroll-mt-20'>
                  <SettingsCard
                    title={t('Synced channels')}
                    description={t(
                      'Bind each upstream group to a different downstream group and channel.'
                    )}
                    className='shadow-none'
                  >
                    {focusId !== undefined && (
                      <Button
                        variant='outline'
                        type='button'
                        onClick={() => setFocusId(undefined)}
                      >
                        {t('All')}
                      </Button>
                    )}
                    <UpstreamPriceSyncSyncedChannels
                      form={form}
                      focusId={focusId}
                    />
                  </SettingsCard>
                </div>
              </SettingsForm>
            )}
          </TabsContent>
          <TabsContent value='settings' className='min-w-0 space-y-4'>
            <SettingsForm onSubmit={submit} className='gap-y-4'>
              <UpstreamPriceSyncSwitches form={form} />
              <UpstreamPriceSyncRules form={form} />
              <SettingsCard title={t('Upstreams')} className='shadow-none'>
                <UpstreamPriceSyncUpstreams
                  form={form}
                  report={report}
                  onTasks={(id) => tasks({ source: id })}
                  tokens={upstreamTokens}
                  onTokenChange={(id, token) =>
                    setUpstreamTokens((previous) => ({
                      ...previous,
                      [id]: token,
                    }))
                  }
                />
              </SettingsCard>
            </SettingsForm>
            <SettingsCard title={t('Email notices')} className='shadow-none'>
              <UpstreamPriceSyncNotify
                key={resetKey}
                report={report}
                commands={commands}
                onDraft={setRecipientDraft}
              />
            </SettingsCard>
            <SettingsCard title={t('Service status')} className='shadow-none'>
              <p className='text-sm'>
                {report?.credentials?.token
                  ? t('Configured')
                  : t('Not configured')}
              </p>
            </SettingsCard>
          </TabsContent>
        </Form>
      </Tabs>
      <ConfirmDialog
        open={!!next}
        onOpenChange={(v) => {
          if (!v) setNext(null)
        }}
        title={t('Unsaved changes')}
        desc={
          recipientDraft
            ? t('Save recipients in Email notices before leaving.')
            : t('Save or discard changes before switching tabs.')
        }
        confirmText={t('Save Changes')}
        isLoading={saving}
        disabled={recipientDraft}
        handleConfirm={() => void submit().then(() => setNext(null))}
      >
        <Button
          variant='outline'
          disabled={saving}
          onClick={() => {
            form.reset(settings)
            loaded.current = settings
            setUpstreamTokens({})
            setRecipientDraft(false)
            setResetKey((k) => k + 1)
            if (next) {
              setTab(next.tab)
              if (next.target) setTarget(next.target)
            }
            setNext(null)
          }}
        >
          {t('Discard changes')}
        </Button>
      </ConfirmDialog>
    </SettingsSection>
  )
}
