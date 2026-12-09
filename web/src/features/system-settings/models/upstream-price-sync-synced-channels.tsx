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
import { useFieldArray, type UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormField,
  FormItem,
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

import { DraftNumberInput } from './draft-number-input'
import type {
  PriceSyncChannel,
  PriceSyncSettings,
} from './lib/upstream-price-sync'

const NEW_CHANNEL: PriceSyncChannel = {
  channel_id: 0,
  upstream_id: '',
  upstream_group: '',
  markup: 0,
  max_ratio: 0,
  auto_apply: false,
  auto_created: false,
}

// The select's value for "find the upstream by the channel's address".
const BY_ADDRESS = '_address'

type UpstreamPriceSyncSyncedChannelsProps = {
  form: UseFormReturn<PriceSyncSettings>
}

export function UpstreamPriceSyncSyncedChannels(
  props: UpstreamPriceSyncSyncedChannelsProps
) {
  const { t } = useTranslation()
  const form = props.form
  const rows = useFieldArray({ control: form.control, name: 'channels' })
  const upstreams = form.watch('upstreams')
  const channelList = useQuery({
    queryKey: ['upstream-price-sync', 'channels'],
    queryFn: async () => {
      const response = await getChannels({ page_size: 100, id_sort: true })
      return response.data?.items ?? []
    },
  })
  const channels = channelList.data ?? []
  const upstreamItems = [
    { value: BY_ADDRESS, label: t('By its API address') },
    ...upstreams
      .filter((upstream) => upstream.name !== '')
      .map((upstream) => ({ value: upstream.id, label: upstream.name })),
  ]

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
    <div className='flex flex-col gap-2'>
      <div className='text-sm font-medium'>{t('Synced channels')}</div>
      <p className='text-muted-foreground text-sm'>
        {t(
          "Each channel's key is a token of one upstream group, and the channel's own group gets the ratio. An empty markup uses the default markup. A locked channel keeps its models and ratio until you click Apply now; models whose upstream price cannot be copied still leave it. A ratio limit only raises an alert, 0 means no limit."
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
              <TableHead>{t('Upstream')}</TableHead>
              <TableHead>{t('Upstream group')}</TableHead>
              <TableHead>{t('Markup')}</TableHead>
              <TableHead>{t('Ratio limit')}</TableHead>
              <TableHead>{t('Locked')}</TableHead>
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
                            value={field.value > 0 ? String(field.value) : ''}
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
                          {form.watch(`channels.${index}.auto_created`) && (
                            <Badge variant='secondary' className='mt-1'>
                              {t('Created by the service')}
                            </Badge>
                          )}
                          <FormMessage />
                        </FormItem>
                      )
                    }}
                  />
                </TableCell>
                <TableCell className='min-w-36 align-top'>
                  <FormField
                    control={form.control}
                    name={`channels.${index}.upstream_id`}
                    render={({ field }) => (
                      <FormItem>
                        <Select
                          items={upstreamItems}
                          value={field.value || BY_ADDRESS}
                          onValueChange={(value) =>
                            field.onChange(value === BY_ADDRESS ? '' : value)
                          }
                        >
                          <FormControl>
                            <SelectTrigger aria-label={t('Upstream')}>
                              <SelectValue />
                            </SelectTrigger>
                          </FormControl>
                          <SelectContent alignItemWithTrigger={false}>
                            <SelectGroup>
                              {upstreamItems.map((item) => (
                                <SelectItem key={item.value} value={item.value}>
                                  {item.label}
                                </SelectItem>
                              ))}
                            </SelectGroup>
                          </SelectContent>
                        </Select>
                      </FormItem>
                    )}
                  />
                </TableCell>
                <TableCell className='min-w-40 align-top'>
                  <FormField
                    control={form.control}
                    name={`channels.${index}.upstream_group`}
                    render={({ field }) => (
                      <FormItem>
                        <FormControl>
                          <Input {...field} aria-label={t('Upstream group')} />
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
                            value={field.value === 0 ? '' : field.value}
                            onValueChange={field.onChange}
                            onBlur={field.onBlur}
                            placeholder={t('Default')}
                            step='0.01'
                            min={0}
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
                            aria-label={t('Locked')}
                            checked={!field.value}
                            onCheckedChange={(locked) =>
                              field.onChange(!locked)
                            }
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
  )
}
