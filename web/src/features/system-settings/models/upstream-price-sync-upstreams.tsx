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
import { Plus, Trash2 } from 'lucide-react'
import { useFieldArray, type UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'

import {
  SettingsFormGrid,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { DraftNumberInput } from './draft-number-input'
import type {
  PriceSyncSettings,
  PriceSyncUpstream,
} from './lib/upstream-price-sync'

// A new upstream gets an id that stays: its token and its synced channels
// refer to it. getRandomValues works on consoles served over plain http,
// where randomUUID does not exist.
function newUpstream(): PriceSyncUpstream {
  const bytes = crypto.getRandomValues(new Uint8Array(4))
  return {
    id: `u-${Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('')}`,
    name: '',
    base_url: '',
    enabled: true,
    auto_create: false,
    user_id: 0,
    group_prefix: '',
    excluded_groups: '',
  }
}

type UpstreamPriceSyncUpstreamsProps = {
  form: UseFormReturn<PriceSyncSettings>
}

export function UpstreamPriceSyncUpstreams(
  props: UpstreamPriceSyncUpstreamsProps
) {
  const { t } = useTranslation()
  const rows = useFieldArray({ control: props.form.control, name: 'upstreams' })

  return (
    <div className='flex flex-col gap-3'>
      <div className='text-sm font-medium'>{t('Upstreams')}</div>
      <p className='text-muted-foreground text-sm'>
        {t(
          'New API instances whose groups are resold. Synced channels find their upstream by its address. With an access token (set below, after saving), the service reads the prices and group ratios your account really pays, and can create a channel for each group it can resell.'
        )}
      </p>
      {rows.fields.length === 0 && (
        <p className='text-muted-foreground text-sm'>
          {t(
            'No upstreams are listed. Synced channels are still read from their own API address, without a token.'
          )}
        </p>
      )}
      {rows.fields.map((row, index) => (
        <fieldset
          key={row.id}
          className='flex flex-col gap-4 rounded-md border p-4'
        >
          <legend className='px-1 text-sm font-medium'>
            {props.form.watch(`upstreams.${index}.name`) || t('New upstream')}
            <span className='text-muted-foreground ml-2 font-normal'>
              {props.form.watch(`upstreams.${index}.id`)}
            </span>
          </legend>
          <SettingsFormGrid>
            <FormField
              control={props.form.control}
              name={`upstreams.${index}.name`}
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Name')}</FormLabel>
                  <FormControl>
                    <Input {...field} />
                  </FormControl>
                  <FormDescription>
                    {t('Shown in reports and in the names of new channels.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={props.form.control}
              name={`upstreams.${index}.base_url`}
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Address')}</FormLabel>
                  <FormControl>
                    <Input {...field} placeholder='https://upstream.example' />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'The same as the API address of its synced channels, so they are matched to it.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={props.form.control}
              name={`upstreams.${index}.group_prefix`}
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Group prefix')}</FormLabel>
                  <FormControl>
                    <Input {...field} />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Starts the names of the groups created for this upstream. Set one when two upstreams have groups of the same name.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={props.form.control}
              name={`upstreams.${index}.excluded_groups`}
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Groups not to resell')}</FormLabel>
                  <FormControl>
                    <Input {...field} />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Upstream group names, separated by commas. No channel is created for them.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={props.form.control}
              name={`upstreams.${index}.user_id`}
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Upstream user ID')}</FormLabel>
                  <FormControl>
                    <DraftNumberInput
                      value={field.value}
                      onValueChange={field.onChange}
                      onBlur={field.onBlur}
                      min={0}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Only for instances whose access tokens need the user ID sent along; 0 sends none.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={props.form.control}
              name={`upstreams.${index}.enabled`}
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Sync this upstream')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Off, its groups take no part in the sync and its channels stay as they are.'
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
              name={`upstreams.${index}.auto_create`}
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>
                      {t('Resell new groups automatically')}
                    </FormLabel>
                    <FormDescription>
                      {t(
                        'For each upstream group your account can use and the service can price, it creates a relay key upstream and a channel here, and opens the channel once its prices and ratio are set. Needs the access token.'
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
          </SettingsFormGrid>
          <div>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => rows.remove(index)}
            >
              <Trash2 aria-hidden='true' />
              {t('Remove upstream')}
            </Button>
          </div>
        </fieldset>
      ))}
      <div>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={() => rows.append(newUpstream())}
        >
          <Plus aria-hidden='true' />
          {t('Add upstream')}
        </Button>
      </div>
    </div>
  )
}
