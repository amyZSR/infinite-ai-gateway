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
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormLabel,
} from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { getSystemOptions } from '../api'
import {
  SettingsForm,
  SettingsFormGrid,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'
import {
  PRICE_SYNC_KEYS,
  priceSyncSettingsFromOptions,
  priceSyncSettingsSchema,
  priceSyncUpdates,
  type PriceSyncReport,
  type PriceSyncSettings,
} from './lib/upstream-price-sync'
import { UpstreamPriceSyncCredentials } from './upstream-price-sync-credentials'
import { UpstreamPriceSyncNotify } from './upstream-price-sync-notify'
import { PriceSyncNumberField } from './upstream-price-sync-number-field'
import { UpstreamPriceSyncReport } from './upstream-price-sync-report'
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
    if (updates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }
    setSaving(true)
    let saved = false
    try {
      for (const update of updates) {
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
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={saving}
          />
          <FormField
            control={form.control}
            name='enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Allow changes')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Off, the service only checks and reports what it would change. On, it applies the changes of channels that are not locked, and of the others when you click Apply now. Models whose upstream price cannot be copied leave synced channels whenever this is on.'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />
          <FormField
            control={form.control}
            name='locked'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Global lock')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Locks every channel at once: the service keeps reading the upstreams and lists the changes it would make, and makes them once the lock is off. Apply now still writes.'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />
          <FormField
            control={form.control}
            name='sync_metadata'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Sync model details')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Copies the description, icon, tags and vendor of the models in unlocked synced channels from the upstream to Models. Details the upstream leaves empty stay as they are.'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />

          <SettingsFormGrid>
            <PriceSyncNumberField
              form={form}
              name='default_markup'
              label={t('Default markup')}
              description={t(
                'For synced channels that set no markup, including the channels the service creates.'
              )}
              step='0.01'
              min={1}
            />
            <PriceSyncNumberField
              form={form}
              name='min_margin'
              label={t('Minimum margin')}
              description={t(
                'Every markup must be at least 1 plus this, so 0.05 keeps 5% above the upstream cost. Markups that would not keep it cannot be saved.'
              )}
              step='0.01'
            />
            <PriceSyncNumberField
              form={form}
              name='max_drop_ratio'
              label={t('Pause an upstream whose groups or models drop by')}
              description={t(
                'A share from 0 to 1 between two reads. Its channels wait until the counts recover or you accept the change. 0 turns this off.'
              )}
              step='0.05'
            />
            <PriceSyncNumberField
              form={form}
              name='max_removal_ratio'
              label={t(
                'Pause a channel that would lose more of its models than'
              )}
              description={t(
                'A share from 0 to 1 in one round. The removals wait until you confirm them. 0 turns this off.'
              )}
              step='0.05'
            />
            <PriceSyncNumberField
              form={form}
              name='poll_seconds'
              label={t('Change check interval (seconds)')}
              description={t(
                'How often the service asks whether settings, ratios or prices here changed. 5 to 600.'
              )}
              min={5}
            />
            <PriceSyncNumberField
              form={form}
              name='upstream_seconds'
              label={t('Upstream read interval (seconds)')}
              description={t(
                'How often the upstream prices are read. 60 to 86400.'
              )}
              min={60}
            />
            <PriceSyncNumberField
              form={form}
              name='full_seconds'
              label={t('Full check interval (seconds)')}
              description={t(
                'The longest the service goes without reading everything here. 600 to 604800.'
              )}
              min={600}
            />
          </SettingsFormGrid>

          <UpstreamPriceSyncUpstreams form={form} />
          <UpstreamPriceSyncTemplate form={form} />
          <UpstreamPriceSyncNotify form={form} />
          <UpstreamPriceSyncSyncedChannels form={form} />
        </SettingsForm>
      </Form>
      <UpstreamPriceSyncCredentials upstreams={props.defaultValues.upstreams} />
      <UpstreamPriceSyncReport
        report={props.report}
        enabled={props.defaultValues.enabled}
      />
    </SettingsSection>
  )
}
