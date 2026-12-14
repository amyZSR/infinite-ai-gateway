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
import { useQueryClient } from '@tanstack/react-query'
import { LockKeyhole } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Form } from '@/components/ui/form'
import { handleServerError } from '@/lib/handle-server-error'

import { updatePriceSyncUpstreams } from '../api'
import { SettingsCard } from '../components/settings-card'
import { SettingsForm } from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { usePriceSyncCommand } from '../hooks/use-price-sync-command'
import { useUpdateOption } from '../hooks/use-update-option'
import {
  PRICE_SYNC_CREDENTIALS_KEY,
  PRICE_SYNC_KEYS,
  packPriceSyncChannels,
  packPriceSyncUpstreams,
  priceSyncSettingsSchema,
  priceSyncUpdates,
  type PriceSyncReport,
  type PriceSyncSettings,
} from './lib/upstream-price-sync'
import { UpstreamPriceSyncNotify } from './upstream-price-sync-notify'
import { UpstreamPriceSyncReport } from './upstream-price-sync-report'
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
        await queryClient.invalidateQueries({ queryKey: ['system-options'] })
      }
      setSaving(false)
    }
  }

  const submit = form.handleSubmit(onSubmit)

  return (
    <SettingsSection title={t('Upstream Price Sync')}>
      <p className='text-muted-foreground text-sm'>
        {t(
          'The price sync service of the deploy kit keeps the group ratio, the model prices and the model list of each synced channel in step with the upstream New API it resells, and creates channels for the upstream groups it can resell. The group ratio is the upstream ratio times the markup, rounded up at the fourth decimal.'
        )}
      </p>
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
      <Form {...form}>
        <SettingsPageFormActions onSave={submit} isSaving={saving} />
        <SettingsForm onSubmit={submit} className='gap-y-4'>
          <UpstreamPriceSyncSwitches form={form} />
          <UpstreamPriceSyncRules form={form} />
          <SettingsCard title={t('Upstreams')} className='shadow-none'>
            <UpstreamPriceSyncUpstreams
              form={form}
              report={props.report}
              tokens={upstreamTokens}
              onTokenChange={(id, token) =>
                setUpstreamTokens((previous) => ({ ...previous, [id]: token }))
              }
            />
          </SettingsCard>
        </SettingsForm>
        <SettingsForm onSubmit={submit} className='gap-y-4'>
          <SettingsCard title={t('Email notices')} className='shadow-none'>
            <UpstreamPriceSyncNotify
              report={props.report}
              commands={commands}
            />
          </SettingsCard>
          <SettingsCard
            title={t('Synced channels')}
            description={t(
              'Bind each upstream group to a different downstream group and channel.'
            )}
            className='shadow-none'
          >
            <UpstreamPriceSyncSyncedChannels form={form} />
          </SettingsCard>
        </SettingsForm>
      </Form>
      <UpstreamPriceSyncReport
        report={props.report}
        upstreams={props.defaultValues.upstreams}
        enabled={props.defaultValues.enabled}
        commands={commands}
      />
    </SettingsSection>
  )
}
