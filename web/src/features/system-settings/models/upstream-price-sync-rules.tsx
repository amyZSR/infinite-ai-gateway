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
      <SettingsCard title={t('Markup and ratio limit')} className='shadow-none'>
        <SettingsFormGrid>
          <PriceSyncNumberField
            form={props.form}
            name='default_markup'
            label={t('Default markup')}
            description={t(
              'Used when no upstream or legacy channel markup is set.'
            )}
            step='any'
            min={1}
          />
          <PriceSyncNumberField
            form={props.form}
            name='max_ratio'
            label={t('Default ratio limit')}
            description={t(
              'Groups above the limit are delisted and reported. 0 means no limit.'
            )}
            step='any'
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
