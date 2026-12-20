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
import { useQuery } from '@tanstack/react-query'
import { Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { useFieldArray, type UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { PasswordInput } from '@/components/password-input'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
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

import { getPriceSyncCredentials } from '../api'
import {
  SettingsFormGrid,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { DraftNumberInput } from './draft-number-input'
import {
  PRICE_SYNC_CREDENTIALS_KEY,
  upstreamStateText,
  type PriceSyncReport,
  type PriceSyncSettings,
  type PriceSyncUpstream,
} from './lib/upstream-price-sync'
import { UpstreamPriceSyncTemplate } from './upstream-price-sync-template'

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
    markup: null,
    max_ratio: null,
  }
}

type UpstreamPriceSyncUpstreamsProps = {
  form: UseFormReturn<PriceSyncSettings>
  report: PriceSyncReport | null
  onTasks: (source: string) => void
  tokens: Record<string, string>
  onTokenChange: (id: string, token: string) => void
}

export function UpstreamPriceSyncUpstreams(
  props: UpstreamPriceSyncUpstreamsProps
) {
  const { t } = useTranslation()
  const rows = useFieldArray({ control: props.form.control, name: 'upstreams' })
  const [removing, setRemoving] = useState<number | null>(null)
  const credentials = useQuery({
    queryKey: PRICE_SYNC_CREDENTIALS_KEY,
    queryFn: getPriceSyncCredentials,
  })

  return (
    <div className='flex flex-col gap-3'>
      {rows.fields.length === 0 && (
        <p className='text-muted-foreground text-sm'>
          {t('No upstreams are listed.')}
        </p>
      )}
      <ul className='flex flex-col gap-2'>
        {rows.fields.map((row, index) => {
          const upstream = props.form.watch(`upstreams.${index}`)
          const secret = credentials.data?.upstream_tokens[upstream.id]
          const tokenMatches = Boolean(
            secret && secret.base_url === upstream.base_url
          )
          const latest = props.report?.upstreams.find(
            (item) => item.id === upstream.id && item.url === upstream.base_url
          )
          let tokenLabel = t('Read as public data')
          if (secret) {
            tokenLabel = tokenMatches
              ? t('Read with your account')
              : t('Token not used')
          }
          return (
            <li key={row.id}>
              <Collapsible
                defaultOpen={!upstream.name}
                className='rounded-md border'
              >
                <div className='flex flex-wrap items-center gap-2 p-3'>
                  <div className='min-w-0 flex-1'>
                    <p className='font-medium'>
                      {upstream.name || t('New upstream')}
                    </p>
                    {upstream.base_url && (
                      <p className='text-muted-foreground text-sm break-all'>
                        {upstream.base_url}
                      </p>
                    )}
                  </div>
                  <StatusBadge
                    variant={upstream.enabled ? 'success' : 'neutral'}
                    label={upstream.enabled ? t('Enabled') : t('Disabled')}
                  />
                  <StatusBadge
                    variant={tokenMatches ? 'info' : 'neutral'}
                    label={tokenLabel}
                  />
                  {upstream.enabled && latest && (
                    <StatusBadge
                      variant={latest.ok ? 'success' : 'danger'}
                      label={upstreamStateText(t, latest)}
                    />
                  )}
                  {props.report?.task_pricing && latest && (
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      onClick={() => props.onTasks(upstream.id)}
                    >
                      {t('Task pricing')}
                    </Button>
                  )}
                  <CollapsibleTrigger
                    render={
                      <Button type='button' variant='outline' size='sm' />
                    }
                  >
                    {t('Edit')}
                  </CollapsibleTrigger>
                </div>
                <CollapsibleContent className='flex flex-col gap-4 border-t p-4'>
                  <SettingsFormGrid>
                    <FormField
                      control={props.form.control}
                      name={`upstreams.${index}.markup`}
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Markup')}</FormLabel>
                          <FormControl>
                            <Input
                              {...field}
                              type='number'
                              min={1}
                              max={10}
                              step='any'
                              placeholder={t('Default')}
                              value={field.value ?? ''}
                              onChange={(event) =>
                                field.onChange(
                                  event.target.value === ''
                                    ? null
                                    : Number(event.target.value)
                                )
                              }
                            />
                          </FormControl>
                          <FormDescription>
                            {t('Leave blank to inherit the default markup.')}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                    <FormField
                      control={props.form.control}
                      name={`upstreams.${index}.max_ratio`}
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Ratio limit')}</FormLabel>
                          <FormControl>
                            <Input
                              {...field}
                              type='number'
                              min={0}
                              step='any'
                              placeholder={t('Default')}
                              value={field.value ?? ''}
                              onChange={(event) =>
                                field.onChange(
                                  event.target.value === ''
                                    ? null
                                    : Number(event.target.value)
                                )
                              }
                            />
                          </FormControl>
                          <FormDescription>
                            {t(
                              'Leave blank to inherit the default ratio limit. 0 means no limit.'
                            )}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                    <div className='flex flex-col gap-2'>
                      <Label htmlFor={`price-sync-token-${upstream.id}`}>
                        {t('Access token of {{name}}', {
                          name: upstream.name || t('New upstream'),
                        })}
                      </Label>
                      <PasswordInput
                        id={`price-sync-token-${upstream.id}`}
                        autoComplete='new-password'
                        value={props.tokens[upstream.id] ?? ''}
                        disabled={!credentials.data?.available}
                        placeholder={
                          tokenMatches && secret
                            ? t('Set: {{hint}}', { hint: secret.hint })
                            : t('Not set')
                        }
                        onChange={(event) =>
                          props.onTokenChange(upstream.id, event.target.value)
                        }
                      />
                      {secret && !tokenMatches && (
                        <p className='text-destructive text-sm'>
                          {t('Paused: token entered for another address')}
                        </p>
                      )}
                    </div>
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
                            {t(
                              'Shown in reports and in the names of new channels.'
                            )}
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
                            <Input
                              {...field}
                              placeholder='https://upstream.example'
                            />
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
                  <Collapsible
                    onOpenChange={(open) => {
                      if (
                        open &&
                        !props.form.getValues(`upstreams.${index}.auto_channel`)
                      ) {
                        props.form.setValue(`upstreams.${index}.auto_channel`, {
                          ...props.form.getValues('auto_channel'),
                        })
                      }
                    }}
                  >
                    <CollapsibleTrigger
                      render={
                        <Button type='button' variant='outline' size='sm' />
                      }
                    >
                      {t('New channels')}
                    </CollapsibleTrigger>
                    <CollapsibleContent className='pt-3'>
                      {upstream.auto_channel && (
                        <UpstreamPriceSyncTemplate
                          form={props.form}
                          index={index}
                        />
                      )}
                    </CollapsibleContent>
                  </Collapsible>
                  <div>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      onClick={() => setRemoving(index)}
                    >
                      <Trash2 aria-hidden='true' />
                      {t('Remove upstream')}
                    </Button>
                  </div>
                </CollapsibleContent>
              </Collapsible>
            </li>
          )
        })}
      </ul>
      <ConfirmDialog
        open={removing !== null}
        onOpenChange={(open) => {
          if (!open) setRemoving(null)
        }}
        destructive
        title={t('Remove upstream')}
        desc={t(
          'This removes its sync bindings and saved token. Its existing channels remain available.'
        )}
        confirmText={t('Remove upstream')}
        handleConfirm={() => {
          if (removing === null) return
          const id = props.form.getValues(`upstreams.${removing}.id`)
          props.onTokenChange(id, '')
          props.form.setValue(
            'channels',
            props.form
              .getValues('channels')
              .filter((binding) => binding.upstream_id !== id)
          )
          rows.remove(removing)
          setRemoving(null)
        }}
      />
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
