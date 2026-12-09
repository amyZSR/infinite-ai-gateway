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

import { JsonCodeEditor } from '@/components/json-code-editor'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { CHANNEL_TYPE_OPTIONS } from '@/features/channels/constants'

import { SettingsFormGrid } from '../components/settings-form-layout'
import type { PriceSyncSettings } from './lib/upstream-price-sync'
import { PriceSyncNumberField } from './upstream-price-sync-number-field'

const groupTypesExample = JSON.stringify({ Midjourney: 5 }, null, 2)

type UpstreamPriceSyncTemplateProps = {
  form: UseFormReturn<PriceSyncSettings>
}

// UpstreamPriceSyncTemplate sets up the channels the service creates and the
// relay keys it creates for them upstream.
export function UpstreamPriceSyncTemplate(
  props: UpstreamPriceSyncTemplateProps
) {
  const { t } = useTranslation()
  const typeItems = CHANNEL_TYPE_OPTIONS.map((option) => ({
    value: String(option.value),
    label: `${option.label} (${option.value})`,
  }))

  return (
    <div className='flex flex-col gap-3'>
      <div className='text-sm font-medium'>{t('New channels')}</div>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Channels created for upstream groups are named after the upstream and the group, serve a group of the same name, and are listed in the synced channels below, where they can be locked or given their own markup.'
        )}
      </p>
      <SettingsFormGrid>
        <FormField
          control={props.form.control}
          name='auto_channel.type'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Channel type')}</FormLabel>
              <Select
                items={typeItems}
                value={String(field.value)}
                onValueChange={(value) => field.onChange(Number(value))}
              >
                <FormControl>
                  <SelectTrigger aria-label={t('Channel type')}>
                    <SelectValue />
                  </SelectTrigger>
                </FormControl>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {typeItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
              <FormDescription>
                {t('New API (60) fits another New API instance.')}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
        <PriceSyncNumberField
          form={props.form}
          name='auto_channel.relay_key_daily_usd'
          label={t('Daily limit of each relay key (USD)')}
          description={t(
            'What each relay key may spend upstream per day; the service sets it back every day and alerts when little is left. A leaked key can spend no more. 0 leaves the keys unlimited.'
          )}
          step='1'
        />
        <PriceSyncNumberField
          form={props.form}
          name='auto_channel.priority'
          label={t('Priority')}
          description={t('The priority of new channels.')}
        />
        <PriceSyncNumberField
          form={props.form}
          name='auto_channel.weight'
          label={t('Weight')}
          description={t('The weight of new channels, 0 to 10000.')}
        />
        <FormField
          control={props.form.control}
          name='auto_channel.token_prefix'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Relay key name prefix')}</FormLabel>
              <FormControl>
                <Input {...field} />
              </FormControl>
              <FormDescription>
                {t(
                  'Relay keys are named this prefix and the upstream group. The service reuses a key of that name, so changing the prefix makes new keys.'
                )}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={props.form.control}
          name='auto_channel.group_types'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Channel type by upstream group')}</FormLabel>
              <FormControl>
                <JsonCodeEditor
                  value={field.value}
                  onChange={(value) => field.onChange(value)}
                  name={field.name}
                  onBlur={field.onBlur}
                  textareaRef={field.ref}
                  placeholder={`${t('Example:')}\n${groupTypesExample}`}
                  heightClassName='h-28 min-h-28 max-h-28'
                />
              </FormControl>
              <FormDescription>
                {t(
                  'Optional: upstream groups whose channels need another type, such as Midjourney groups (5).'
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
