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

import { SettingsCard } from '../components/settings-card'
import { SettingsFormGrid } from '../components/settings-form-layout'
import type { PriceSyncSettings } from './lib/upstream-price-sync'
import { PriceSyncNumberField } from './upstream-price-sync-number-field'

type UpstreamPriceSyncRulesProps = {
  form: UseFormReturn<PriceSyncSettings>
}

// UpstreamPriceSyncRules shows pricing defaults and the upstream schedule.
export function UpstreamPriceSyncRules(props: UpstreamPriceSyncRulesProps) {
  const { t } = useTranslation()
  return (
    <>
      <SettingsCard title={t('Markup and margin')} className='shadow-none'>
        <SettingsFormGrid>
          <PriceSyncNumberField
            form={props.form}
            name='default_markup'
            label={t('Default markup')}
            description={t(
              'For synced channels that set no markup, including the channels the service creates.'
            )}
            step='0.01'
            min={1}
          />
          <PriceSyncNumberField
            form={props.form}
            name='min_margin'
            label={t('Minimum margin')}
            description={t(
              'Every markup must be at least 1 plus this, so 0.05 keeps 5% above the upstream cost. Markups that would not keep it cannot be saved.'
            )}
            step='0.01'
          />
        </SettingsFormGrid>
      </SettingsCard>
      <SettingsCard title={t('Upstream sync interval')} className='shadow-none'>
        <SettingsFormGrid>
          <PriceSyncNumberField
            form={props.form}
            name='upstream_seconds'
            label={t('Upstream read interval (seconds)')}
            description={t(
              'How often the upstream prices are read. 60 to 86400.'
            )}
            min={60}
          />
        </SettingsFormGrid>
      </SettingsCard>
    </>
  )
}
