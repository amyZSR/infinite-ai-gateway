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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { getPriceSyncCredentials, updatePriceSyncCredentials } from '../api'
import type { usePriceSyncCommand } from '../hooks/use-price-sync-command'
import {
  PRICE_SYNC_CREDENTIALS_KEY,
  priceSyncCommandResultText,
  splitList,
  type PriceSyncReport,
} from './lib/upstream-price-sync'

type UpstreamPriceSyncNotifyProps = {
  report: PriceSyncReport | null
  onDraft?: (value: boolean) => void
  commands: ReturnType<typeof usePriceSyncCommand>
}

export function UpstreamPriceSyncNotify(props: UpstreamPriceSyncNotifyProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [recipients, setRecipients] = useState('')
  const [clearing, setClearing] = useState(false)
  const [saving, setSaving] = useState(false)
  const credentials = useQuery({
    queryKey: PRICE_SYNC_CREDENTIALS_KEY,
    queryFn: getPriceSyncCredentials,
  })
  const saved = credentials.data?.recipients ?? []
  const addresses = splitList(recipients)
  const unavailable = !credentials.data?.available
  const sendStatus = props.report?.notify
  const last = props.commands.lastCommand
  const test = last?.action === 'test_notify' ? last : null

  const save = async (addresses: string[]) => {
    setSaving(true)
    try {
      const status = await updatePriceSyncCredentials({ recipients: addresses })
      queryClient.setQueryData(PRICE_SYNC_CREDENTIALS_KEY, status)
      setRecipients('')
      props.onDraft?.(false)
      setClearing(false)
      toast.success(t('Saved for the price sync service'))
    } catch (error) {
      handleServerError(error, t('Failed to save'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className='flex flex-col gap-3'>
      <div className='flex flex-col gap-1.5'>
        <Label htmlFor='price-sync-recipients'>{t('Recipients')}</Label>
        <p className='text-muted-foreground text-sm'>
          {t('Uses the system email settings. Separate addresses with commas.')}
        </p>
        {saved.length > 0 && <p className='text-sm'>{saved.join(', ')}</p>}
        <div className='flex flex-wrap items-center gap-2'>
          <Input
            id='price-sync-recipients'
            className='w-full max-w-sm'
            value={recipients}
            onChange={(event) => {
              setRecipients(event.target.value)
              props.onDraft?.(!!event.target.value.trim())
            }}
            disabled={saving || unavailable}
            placeholder='ops@example.com, billing@example.com'
          />
          <Button
            type='button'
            variant='outline'
            size='sm'
            disabled={saving || unavailable || addresses.length === 0}
            onClick={() => void save(addresses)}
          >
            {t('Replace recipients')}
          </Button>
          {saved.length > 0 && (
            <Button
              type='button'
              variant='ghost'
              size='sm'
              disabled={saving}
              onClick={() => setClearing(true)}
            >
              {t('Clear')}
            </Button>
          )}
        </div>
      </div>
      <div>
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={
            props.commands.busy || saving || unavailable || saved.length === 0
          }
          onClick={() => props.commands.send.mutate({ action: 'test_notify' })}
        >
          {t('Send a test email')}
        </Button>
      </div>
      {sendStatus && sendStatus.last_sent_at > 0 && (
        <p className='text-muted-foreground text-sm'>
          {t('Last sent: {{time}}', {
            time: formatTimestampToDate(sendStatus.last_sent_at),
          })}
        </p>
      )}
      {sendStatus?.last_error && (
        <p className='text-destructive text-sm'>{sendStatus.last_error}</p>
      )}
      {test && !props.commands.waiting && (
        <p className='text-muted-foreground text-sm'>
          {t('Last request ({{time}}): {{result}}', {
            time: formatTimestampToDate(test.done_at),
            result: priceSyncCommandResultText(t, test),
          })}
        </p>
      )}
      <ConfirmDialog
        open={clearing}
        onOpenChange={setClearing}
        destructive
        title={t('Remove all recipients?')}
        desc={t('No notification emails are sent without recipients.')}
        confirmText={t('Clear')}
        isLoading={saving}
        handleConfirm={() => save([])}
      />
    </div>
  )
}
