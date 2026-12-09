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

import {
  FormControl,
  FormDescription,
  FormField,
  FormLabel,
} from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'

import { SettingsCard } from '../components/settings-card'
import {
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import type { PriceSyncSettings } from './lib/upstream-price-sync'

type SwitchName = 'enabled' | 'locked' | 'sync_metadata'

type UpstreamPriceSyncSwitchesProps = {
  form: UseFormReturn<PriceSyncSettings>
}

// UpstreamPriceSyncSwitches holds what the service may do: change things at
// all, change them by itself, and copy model details.
export function UpstreamPriceSyncSwitches(
  props: UpstreamPriceSyncSwitchesProps
) {
  const { t } = useTranslation()
  const switches: Array<{
    name: SwitchName
    label: string
    description: string
  }> = [
    {
      name: 'enabled',
      label: t('Allow changes'),
      description: t(
        'Off, the service only checks and reports what it would change. On, it applies the changes of channels that are not locked, and of the others when you click Apply now. Models whose upstream price cannot be copied leave synced channels whenever this is on.'
      ),
    },
    {
      name: 'locked',
      label: t('Global lock'),
      description: t(
        'Locks every channel at once: the service keeps reading the upstreams and lists the changes it would make, and makes them once the lock is off. Apply now still writes.'
      ),
    },
    {
      name: 'sync_metadata',
      label: t('Sync model details'),
      description: t(
        'Copies the description, icon, tags and vendor of the models in unlocked synced channels from the upstream to Models. Details the upstream leaves empty stay as they are.'
      ),
    },
  ]

  return (
    <SettingsCard title={t('Switches')} className='shadow-none'>
      <div className='flex flex-col gap-4'>
        {switches.map((item) => (
          <FormField
            key={item.name}
            control={props.form.control}
            name={item.name}
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{item.label}</FormLabel>
                  <FormDescription>{item.description}</FormDescription>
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
        ))}
      </div>
    </SettingsCard>
  )
}
