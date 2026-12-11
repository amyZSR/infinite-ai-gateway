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

import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'

import { generatePriceSyncToken, getPriceSyncCredentials } from '../api'
import { PRICE_SYNC_CREDENTIALS_KEY } from './lib/upstream-price-sync'

export function UpstreamPriceSyncCredentials() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const verification = useSecureVerification()
  const [generating, setGenerating] = useState(false)
  const credentials = useQuery({
    queryKey: PRICE_SYNC_CREDENTIALS_KEY,
    queryFn: getPriceSyncCredentials,
  })

  const generate = async () => {
    setGenerating(true)
    try {
      const proof = await verification.requestVerification({
        scope: 'price_sync.token.generate',
      })
      if (!proof) return
      const status = await generatePriceSyncToken(
        proof.proof_token,
        new AbortController().signal
      )
      queryClient.setQueryData(PRICE_SYNC_CREDENTIALS_KEY, status)
      toast.success(t('A new token was handed to the price sync service'))
    } catch (error) {
      const failure = AuthOperationError.from(error)
      if (failure.code !== 'AUTH_CANCELLED') handleServerError(failure)
    } finally {
      setGenerating(false)
    }
  }

  const status = credentials.data
  const unavailable = !status?.available
  const token = status?.token ?? null
  let tokenState = <StatusBadge variant='warning' label={t('No token yet')} />
  if (token?.active) {
    tokenState = <StatusBadge variant='success' label={t('Handed over')} />
  } else if (token) {
    tokenState = (
      <StatusBadge variant='danger' label={t('Revoked or expired')} />
    )
  }
  return (
    <div className='flex flex-col gap-4'>
      {status && !status.available && (
        <Alert variant='destructive'>
          <AlertDescription>
            {t(
              'This server has no directory for the price sync credentials. Set PRICE_SYNC_CREDENTIALS_DIR for new-api, as the deploy kit does.'
            )}
          </AlertDescription>
        </Alert>
      )}

      <div className='flex flex-col gap-2'>
        <div className='flex flex-wrap items-center gap-2 text-sm'>
          <span>{t('Access token of the service')}</span>
          {tokenState}
          {token && (
            <span className='text-muted-foreground'>
              {t('{{hint}}, made {{created}}, valid until {{expires}}', {
                hint: token.hint,
                created: formatTimestampToDate(token.created_at),
                expires: formatTimestampToDate(token.expires_at),
              })}
            </span>
          )}
        </div>
        <p className='text-muted-foreground text-sm'>
          {t(
            'The console makes the token and hands it to the service; it is never shown. It works only from inside the server, lives 30 days and is replaced automatically after 20. Make a new one when the service reports that its token is refused; the old one stops working at once.'
          )}
        </p>
        <div>
          <Button
            type='button'
            variant='outline'
            size='sm'
            disabled={unavailable || generating}
            onClick={() => void generate()}
          >
            {t('Generate new token')}
          </Button>
        </div>
      </div>

      <SecureVerificationDialog {...verification.dialogProps} />
    </div>
  )
}
