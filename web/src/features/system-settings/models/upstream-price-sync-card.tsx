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
import { requireServerSuccess } from '@/lib/server-error-message'

import { getSystemOptions, updatePriceSyncUpstreams } from '../api'
import { SettingsCard } from '../components/settings-card'
import { SettingsForm } from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { usePriceSyncCommand } from '../hooks/use-price-sync-command'
import { useUpdateOption } from '../hooks/use-update-option'
import {
  PRICE_SYNC_CREDENTIALS_KEY,
  PRICE_SYNC_KEYS,
  packPriceSyncUpstreams,
  priceSyncSettingsFromOptions,
  priceSyncSettingsSchema,
  priceSyncUpdates,
  type PriceSyncReport,
  type PriceSyncSettings,
} from './lib/upstream-price-sync'
import { UpstreamPriceSyncCredentials } from './upstream-price-sync-credentials'
import { UpstreamPriceSyncNotify } from './upstream-price-sync-notify'
import { UpstreamPriceSyncReport } from './upstream-price-sync-report'
import { UpstreamPriceSyncRules } from './upstream-price-sync-rules'
import { UpstreamPriceSyncSwitches } from './upstream-price-sync-switches'
import { UpstreamPriceSyncSyncedChannels } from './upstream-price-sync-synced-channels'
import { UpstreamPriceSyncTemplate } from './upstream-price-sync-template'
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
    if (updates.length === 0 && Object.keys(tokens).length === 0) {
      toast.info(t('No changes to save'))
      return
    }
    setSaving(true)
    let saved = false
    try {
      for (const update of updates) {
        if (update.key === PRICE_SYNC_KEYS.upstreams) continue
        // The service adds the channels it creates to the list: an edit made
        // on the list as it was before would drop them. Checked right before
        // the list is written.
        if (update.key === PRICE_SYNC_KEYS.channels) {
          const options = requireServerSuccess(
            await getSystemOptions({ disableDuplicate: true })
          )
          const stored = options.data?.find(
            (option) => option.key === PRICE_SYNC_KEYS.channels
          )?.value
          const current = priceSyncSettingsFromOptions({
            [PRICE_SYNC_KEYS.channels]: stored ?? '[]',
          }).channels
          if (
            JSON.stringify(current) !== JSON.stringify(loaded.current.channels)
          ) {
            loaded.current = { ...loaded.current, channels: current }
            form.setValue('channels', current)
            toast.error(
              t(
                'The synced channels changed while this page was open: the service adds the channels it creates, or someone else saved them. The list now shows them as stored; make your change to it again.'
              )
            )
            return
          }
        }
        await updateOption.mutateAsync(update)
      }
      if (upstreamsChanged || Object.keys(tokens).length > 0) {
        const status = await updatePriceSyncUpstreams(
          packPriceSyncUpstreams(loaded.current.upstreams),
          packPriceSyncUpstreams(values.upstreams),
          tokens
        )
        queryClient.setQueryData(PRICE_SYNC_CREDENTIALS_KEY, status)
        setUpstreamTokens({})
      }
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
              'The service still reads the upstreams and lists what it would change, but changes nothing by itself. Apply now still writes.'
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
        <SettingsCard
          title={t('Credentials of the service')}
          description={t(
            'They go to a file only the service reads; the console shows only their last characters.'
          )}
          className='shadow-none'
        >
          <UpstreamPriceSyncCredentials />
        </SettingsCard>
        <SettingsForm onSubmit={submit} className='gap-y-4'>
          <SettingsCard
            title={t('New channels')}
            description={t(
              'Channels created for upstream groups are named after the upstream and the group, serve a group of the same name, and are listed in the synced channels below, where they can be locked or given their own markup.'
            )}
            className='shadow-none'
          >
            <UpstreamPriceSyncTemplate form={form} />
          </SettingsCard>
          <SettingsCard title={t('Email notices')} className='shadow-none'>
            <UpstreamPriceSyncNotify
              report={props.report}
              commands={commands}
            />
          </SettingsCard>
          <SettingsCard
            title={t('Synced channels')}
            description={t(
              "Each channel's key is a token of one upstream group, and the channel's own group gets the ratio. An empty markup uses the default markup. A locked channel keeps its models and ratio until you click Apply now; models whose upstream price cannot be copied still leave it. A ratio limit only raises an alert, 0 means no limit."
            )}
            className='shadow-none'
          >
            <UpstreamPriceSyncSyncedChannels form={form} />
          </SettingsCard>
        </SettingsForm>
      </Form>
      <UpstreamPriceSyncReport
        report={props.report}
        enabled={props.defaultValues.enabled}
        commands={commands}
      />
    </SettingsSection>
  )
}
