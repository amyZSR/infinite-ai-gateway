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
import { useQuery } from '@tanstack/react-query'
import { Plus, Trash2 } from 'lucide-react'
import { useFieldArray, useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Form,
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
import { Switch } from '@/components/ui/switch'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { getChannels } from '@/features/channels/api'

import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'
import { DraftNumberInput } from './draft-number-input'
import {
  PRICE_SYNC_KEYS,
  priceSyncSettingsSchema,
  type PriceSyncReport,
  type PriceSyncSettings,
} from './lib/upstream-price-sync'
import { UpstreamPriceSyncReport } from './upstream-price-sync-report'

// The upstream is another New API instance, which publishes the prices of
// its groups.
const NEW_API_CHANNEL_TYPE = 60

const NEW_CHANNEL = {
  channel_id: 0,
  upstream_group: '',
  markup: 1.3,
  max_ratio: 0,
  auto_apply: false,
}

type UpstreamPriceSyncCardProps = {
  defaultValues: PriceSyncSettings
  report: PriceSyncReport | null
}

export function UpstreamPriceSyncCard(props: UpstreamPriceSyncCardProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const form = useForm<PriceSyncSettings>({
    resolver: zodResolver(priceSyncSettingsSchema),
    defaultValues: props.defaultValues,
  })
  useResetForm(form, props.defaultValues)
  const rows = useFieldArray({ control: form.control, name: 'channels' })
  const channelList = useQuery({
    queryKey: ['upstream-price-sync', 'channels'],
    queryFn: async () => {
      const response = await getChannels({
        type: NEW_API_CHANNEL_TYPE,
        page_size: 100,
        id_sort: true,
      })
      return response.data?.items ?? []
    },
  })
  const channels = channelList.data ?? []

  const onSubmit = async (values: PriceSyncSettings) => {
    const updates = []
    if (values.enabled !== props.defaultValues.enabled) {
      updates.push({ key: PRICE_SYNC_KEYS.enabled, value: values.enabled })
    }
    const saved = JSON.stringify(values.channels)
    if (saved !== JSON.stringify(props.defaultValues.channels)) {
      updates.push({ key: PRICE_SYNC_KEYS.channels, value: saved })
    }
    if (updates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }
    for (const update of updates) {
      await updateOption.mutateAsync(update)
    }
  }

  // A channel with an empty upstream group starts from its own group: each
  // group is resold under the same name unless set otherwise.
  const selectChannel = (index: number, id: number) => {
    form.setValue(`channels.${index}.channel_id`, id, { shouldDirty: true })
    const group = channels.find((channel) => channel.id === id)?.group ?? ''
    if (form.getValues(`channels.${index}.upstream_group`) === '' && group) {
      form.setValue(`channels.${index}.upstream_group`, group.split(',')[0], {
        shouldDirty: true,
      })
    }
  }

  return (
    <SettingsSection title={t('Upstream Price Sync')}>
      <p className='text-muted-foreground text-sm'>
        {t(
          'The price sync service of the deploy kit keeps the group ratio, the model prices and the model list of each channel below in step with the upstream New API it resells. The group ratio is the upstream ratio times the markup, rounded up at the fourth decimal.'
        )}
      </p>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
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
                      'Off, the service only checks and reports what it would change. On, it applies the changes of channels set to apply automatically, and of the others when you click Apply now. Models whose upstream price cannot be copied leave synced channels whenever this is on.'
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

          <div className='flex flex-col gap-2'>
            <div className='text-sm font-medium'>{t('Synced channels')}</div>
            <p className='text-muted-foreground text-sm'>
              {t(
                "Each channel's key is a token of one upstream group, and the channel's own group gets the ratio. A ratio limit only raises an alert: the ratio still follows upstream raises. 0 means no limit."
              )}
            </p>
            {rows.fields.length === 0 ? (
              <p className='text-muted-foreground text-sm'>
                {t('No channels are synced yet.')}
              </p>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t('Channel')}</TableHead>
                    <TableHead>{t('Upstream group')}</TableHead>
                    <TableHead>{t('Markup')}</TableHead>
                    <TableHead>{t('Ratio limit')}</TableHead>
                    <TableHead>{t('Apply automatically')}</TableHead>
                    <TableHead>
                      <span className='sr-only'>{t('Actions')}</span>
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {rows.fields.map((row, index) => (
                    <TableRow key={row.id}>
                      <TableCell className='min-w-48 align-top'>
                        <FormField
                          control={form.control}
                          name={`channels.${index}.channel_id`}
                          render={({ field }) => {
                            const items = channels.map((channel) => ({
                              value: String(channel.id),
                              label: `#${channel.id} ${channel.name}`,
                            }))
                            if (
                              field.value > 0 &&
                              !items.some(
                                (item) => item.value === String(field.value)
                              )
                            ) {
                              items.push({
                                value: String(field.value),
                                label: `#${field.value}`,
                              })
                            }
                            return (
                              <FormItem>
                                <Select
                                  items={items}
                                  value={
                                    field.value > 0 ? String(field.value) : ''
                                  }
                                  onValueChange={(value) =>
                                    selectChannel(index, Number(value))
                                  }
                                >
                                  <FormControl>
                                    <SelectTrigger aria-label={t('Channel')}>
                                      <SelectValue
                                        placeholder={t('Select a channel')}
                                      />
                                    </SelectTrigger>
                                  </FormControl>
                                  <SelectContent alignItemWithTrigger={false}>
                                    <SelectGroup>
                                      {items.map((item) => (
                                        <SelectItem
                                          key={item.value}
                                          value={item.value}
                                        >
                                          {item.label}
                                        </SelectItem>
                                      ))}
                                    </SelectGroup>
                                  </SelectContent>
                                </Select>
                                <FormMessage />
                              </FormItem>
                            )
                          }}
                        />
                      </TableCell>
                      <TableCell className='min-w-40 align-top'>
                        <FormField
                          control={form.control}
                          name={`channels.${index}.upstream_group`}
                          render={({ field }) => (
                            <FormItem>
                              <FormControl>
                                <Input
                                  {...field}
                                  aria-label={t('Upstream group')}
                                />
                              </FormControl>
                              <FormMessage />
                            </FormItem>
                          )}
                        />
                      </TableCell>
                      <TableCell className='w-28 align-top'>
                        <FormField
                          control={form.control}
                          name={`channels.${index}.markup`}
                          render={({ field }) => (
                            <FormItem>
                              <FormControl>
                                <DraftNumberInput
                                  aria-label={t('Markup')}
                                  value={field.value}
                                  onValueChange={field.onChange}
                                  onBlur={field.onBlur}
                                  step='0.01'
                                  min={1}
                                />
                              </FormControl>
                              <FormMessage />
                            </FormItem>
                          )}
                        />
                      </TableCell>
                      <TableCell className='w-28 align-top'>
                        <FormField
                          control={form.control}
                          name={`channels.${index}.max_ratio`}
                          render={({ field }) => (
                            <FormItem>
                              <FormControl>
                                <DraftNumberInput
                                  aria-label={t('Ratio limit')}
                                  value={field.value}
                                  onValueChange={field.onChange}
                                  onBlur={field.onBlur}
                                  step='0.01'
                                  min={0}
                                />
                              </FormControl>
                              <FormMessage />
                            </FormItem>
                          )}
                        />
                      </TableCell>
                      <TableCell className='align-top'>
                        <FormField
                          control={form.control}
                          name={`channels.${index}.auto_apply`}
                          render={({ field }) => (
                            <FormItem>
                              <FormControl>
                                <Switch
                                  aria-label={t('Apply automatically')}
                                  checked={field.value}
                                  onCheckedChange={field.onChange}
                                />
                              </FormControl>
                            </FormItem>
                          )}
                        />
                      </TableCell>
                      <TableCell className='align-top'>
                        <Button
                          type='button'
                          variant='ghost'
                          size='icon'
                          aria-label={t('Remove channel')}
                          onClick={() => rows.remove(index)}
                        >
                          <Trash2 aria-hidden='true' />
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
            <div>
              <Button
                type='button'
                variant='outline'
                size='sm'
                onClick={() => rows.append({ ...NEW_CHANNEL })}
              >
                <Plus aria-hidden='true' />
                {t('Add channel')}
              </Button>
            </div>
          </div>
        </SettingsForm>
      </Form>
      <UpstreamPriceSyncReport
        report={props.report}
        enabled={props.defaultValues.enabled}
      />
    </SettingsSection>
  )
}
