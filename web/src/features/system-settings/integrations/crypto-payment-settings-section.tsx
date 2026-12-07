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
import { ShieldAlert } from 'lucide-react'
import { useMemo } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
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

import { SettingsForm } from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'
import { removeTrailingSlash } from './utils'

const CRYPTO_NOTIFY_PATH = '/api/user/epay/crypto/notify'

// The server checks the same rules; these messages are its message keys.
const cryptoPaymentSchema = z.object({
  address: z
    .string()
    .refine(
      (value) => !value.trim() || /^https:\/\/[^\s?#]+$/i.test(value.trim()),
      'The crypto gateway address must be an https:// URL without query parameters'
    ),
  pid: z
    .string()
    .refine(
      (value) => /^\d*$/.test(value.trim()),
      'The crypto gateway merchant ID must be a number'
    ),
  secret: z.string(),
})

type CryptoPaymentFormValues = z.infer<typeof cryptoPaymentSchema>

type CryptoPaymentSettingsSectionProps = {
  defaultValues: {
    address: string
    pid: string
  }
}

export function CryptoPaymentSettingsSection(
  props: CryptoPaymentSettingsSectionProps
) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  // The saved secret never reaches the browser, so its field starts empty.
  const formDefaults = useMemo(
    () => ({
      address: props.defaultValues.address,
      pid: props.defaultValues.pid,
      secret: '',
    }),
    [props.defaultValues.address, props.defaultValues.pid]
  )
  const form = useForm<CryptoPaymentFormValues>({
    resolver: zodResolver(cryptoPaymentSchema),
    defaultValues: formDefaults,
  })
  useResetForm(form, formDefaults)

  const onSubmit = async (values: CryptoPaymentFormValues) => {
    const address = removeTrailingSlash(values.address)
    const pid = values.pid.trim()
    const secret = values.secret.trim()
    const updates: Array<{ key: string; value: string }> = []
    if (address !== removeTrailingSlash(formDefaults.address)) {
      updates.push({
        key: 'crypto_payment_setting.epay_address',
        value: address,
      })
    }
    if (pid !== formDefaults.pid.trim()) {
      updates.push({ key: 'crypto_payment_setting.epay_pid', value: pid })
    }
    if (secret) {
      updates.push({ key: 'crypto_payment_setting.epay_secret', value: secret })
    }
    if (updates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }

    for (const update of updates) {
      await updateOption.mutateAsync(update)
    }
    form.reset({ address, pid, secret: '' })
  }

  return (
    <SettingsSection title={t('Crypto Payment Gateway')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)} autoComplete='off'>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending || form.formState.isSubmitting}
            saveLabel='Save crypto gateway settings'
          />
          <p className='text-muted-foreground text-sm'>
            {t(
              'Take stablecoin top-ups through a second Epay-protocol gateway, such as a self-hosted EPUSDT. Pay methods whose type names a token and a network, such as usdt.tron, use this gateway; all other pay methods stay on the Epay gateway.'
            )}
          </p>

          <Alert>
            <ShieldAlert className='h-4 w-4' />
            <AlertTitle>{t('Crypto gateway safety')}</AlertTitle>
            <AlertDescription>
              {t(
                'Buyers pay to the receiving address this gateway shows. Keep its admin panel off the public internet and check its receiving addresses regularly. Its callbacks arrive at {{path}}.',
                { path: CRYPTO_NOTIFY_PATH }
              )}
            </AlertDescription>
          </Alert>

          <FormField
            control={form.control}
            name='address'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Gateway address')}</FormLabel>
                <FormControl>
                  <Input
                    type='url'
                    inputMode='url'
                    placeholder='https://pay.example.com/payments/epay/v1/order/create-transaction'
                    autoComplete='off'
                    {...field}
                    onChange={(event) => field.onChange(event.target.value)}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    "The gateway's Epay entry, without /submit.php. It must start with https://."
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <div className='grid gap-6 md:grid-cols-2 md:items-start'>
            <FormField
              control={form.control}
              name='pid'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Merchant ID')}</FormLabel>
                  <FormControl>
                    <Input
                      inputMode='numeric'
                      placeholder='1000'
                      autoComplete='off'
                      {...field}
                      onChange={(event) => field.onChange(event.target.value)}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('A number, different from the Epay merchant ID.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='secret'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Gateway secret key')}</FormLabel>
                  <FormControl>
                    <Input
                      type='password'
                      placeholder={t('Enter new key to update')}
                      autoComplete='new-password'
                      {...field}
                      onChange={(event) => field.onChange(event.target.value)}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('Leave blank unless rotating the secret')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
