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
import type { UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Checkbox } from '@/components/ui/checkbox'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

import {
  SettingsFormGrid,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import {
  PRICE_SYNC_NOTIFY_TYPES,
  type PriceSyncNotifyType,
  type PriceSyncSettings,
} from './lib/upstream-price-sync'
import { PriceSyncNumberField } from './upstream-price-sync-number-field'

type UpstreamPriceSyncNotifyProps = {
  form: UseFormReturn<PriceSyncSettings>
}

export function UpstreamPriceSyncNotify(props: UpstreamPriceSyncNotifyProps) {
  const { t } = useTranslation()
  const typeLabels: Record<PriceSyncNotifyType, string> = {
    prices: t('Group ratio and price changes'),
    models: t('Models added and removed'),
    channels: t('Channels created, enabled and disabled'),
    relay_keys: t('Relay keys created'),
    locks: t('Locks turned on and off'),
    alerts: t('Alerts and their recovery'),
  }

  return (
    <div className='flex flex-col gap-3'>
      <div className='text-sm font-medium'>{t('Email notices')}</div>
      <SettingsFormGrid>
        <FormField
          control={props.form.control}
          name='notify.enabled'
          render={({ field }) => (
            <SettingsSwitchItem>
              <SettingsSwitchContent>
                <FormLabel>{t('Send email notices')}</FormLabel>
                <FormDescription>
                  {t(
                    'The service mails what it changed and every alert, through Resend with its own sending key (set below, after saving). The same alert is mailed once, and again when it is over. Without email, alerts go through the healthchecks.io check.'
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
          control={props.form.control}
          name='notify.types'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Notices to send')}</FormLabel>
              <div className='flex flex-col gap-2'>
                {PRICE_SYNC_NOTIFY_TYPES.map((kind) => {
                  const id = `price-sync-notify-${kind}`
                  return (
                    <div key={kind} className='flex items-center gap-2'>
                      <Checkbox
                        id={id}
                        checked={field.value.includes(kind)}
                        onCheckedChange={(checked) =>
                          field.onChange(
                            checked
                              ? PRICE_SYNC_NOTIFY_TYPES.filter(
                                  (item) =>
                                    item === kind || field.value.includes(item)
                                )
                              : field.value.filter((item) => item !== kind)
                          )
                        }
                      />
                      <Label htmlFor={id} className='font-normal'>
                        {typeLabels[kind]}
                      </Label>
                    </div>
                  )
                })}
              </div>
              <FormMessage />
            </FormItem>
          )}
        />
        <PriceSyncNumberField
          form={props.form}
          name='notify.digest_minutes'
          label={t('Gather changes for (minutes)')}
          description={t(
            'Changes are mailed together at most this often; 0 mails them after each check. Alerts are mailed right away.'
          )}
        />
        <FormField
          control={props.form.control}
          name='notify.from'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Sender')}</FormLabel>
              <FormControl>
                <Input
                  {...field}
                  placeholder='Price sync <noreply@example.com>'
                />
              </FormControl>
              <FormDescription>
                {t(
                  'Empty uses the Resend sender of the console’s email settings. The address must be on a domain verified in Resend.'
                )}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
      </SettingsFormGrid>
    </div>
  )
}
