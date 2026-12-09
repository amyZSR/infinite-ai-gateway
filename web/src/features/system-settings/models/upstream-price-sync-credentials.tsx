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
import { PasswordInput } from '@/components/password-input'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'

import {
  generatePriceSyncToken,
  getPriceSyncCredentials,
  updatePriceSyncCredentials,
} from '../api'
import {
  splitList,
  type PriceSyncCredentialsUpdate,
  type PriceSyncUpstream,
} from './lib/upstream-price-sync'

const CREDENTIALS_KEY = ['upstream-price-sync', 'credentials']

type SecretRowProps = {
  id: string
  label: string
  hint: string
  description: string
  warning?: string
  pending: boolean
  // Resolves whether the server saved it.
  onSave: (value: string) => Promise<boolean>
}

// SecretRow sets or clears one write-only secret: the console sees only its
// last characters. What was typed stays until the server has saved it.
function SecretRow(props: SecretRowProps) {
  const { t } = useTranslation()
  const [value, setValue] = useState('')
  const [clearing, setClearing] = useState(false)
  return (
    <div className='flex flex-col gap-1.5'>
      <Label htmlFor={props.id}>{props.label}</Label>
      {props.warning && (
        <Alert variant='destructive'>
          <AlertDescription>{props.warning}</AlertDescription>
        </Alert>
      )}
      <div className='flex flex-wrap items-center gap-2'>
        <PasswordInput
          id={props.id}
          autoComplete='new-password'
          className='w-full max-w-sm'
          value={value}
          placeholder={
            props.hint ? t('Set: {{hint}}', { hint: props.hint }) : t('Not set')
          }
          onChange={(event) => setValue(event.target.value)}
        />
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={props.pending || value.trim() === ''}
          onClick={async () => {
            if (await props.onSave(value.trim())) setValue('')
          }}
        >
          {t('Save')}
        </Button>
        {props.hint && (
          <Button
            type='button'
            variant='ghost'
            size='sm'
            disabled={props.pending}
            onClick={() => setClearing(true)}
          >
            {t('Clear')}
          </Button>
        )}
      </div>
      <p className='text-muted-foreground text-sm'>{props.description}</p>
      <ConfirmDialog
        open={clearing}
        onOpenChange={setClearing}
        destructive
        title={t('Clear {{label}}?', { label: props.label })}
        desc={t(
          'The service stops using it at its next round. To use it again, enter it again.'
        )}
        confirmText={t('Clear')}
        isLoading={props.pending}
        handleConfirm={async () => {
          if (await props.onSave('')) setClearing(false)
        }}
      />
    </div>
  )
}

type UpstreamPriceSyncCredentialsProps = {
  upstreams: PriceSyncUpstream[]
}

// UpstreamPriceSyncCredentials hands the service its credentials. They go to
// a file only the service reads; no response carries them back, and what is
// typed here stays out of the query caches.
export function UpstreamPriceSyncCredentials(
  props: UpstreamPriceSyncCredentialsProps
) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const verification = useSecureVerification()
  const [recipients, setRecipients] = useState('')
  const [clearingRecipients, setClearingRecipients] = useState(false)
  const [saving, setSaving] = useState(false)
  const [generating, setGenerating] = useState(false)
  const credentials = useQuery({
    queryKey: CREDENTIALS_KEY,
    queryFn: getPriceSyncCredentials,
  })

  const save = async (request: PriceSyncCredentialsUpdate) => {
    setSaving(true)
    try {
      const status = await updatePriceSyncCredentials(request)
      queryClient.setQueryData(CREDENTIALS_KEY, status)
      toast.success(t('Saved for the price sync service'))
      return true
    } catch (error) {
      handleServerError(error, t('Failed to save'))
      return false
    } finally {
      setSaving(false)
    }
  }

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
      queryClient.setQueryData(CREDENTIALS_KEY, status)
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
  // Tokens of upstreams no longer in the saved list still let anyone with the
  // file create keys upstream: they can only be cleared.
  const listed = new Set(props.upstreams.map((upstream) => upstream.id))
  const orphaned = Object.keys(status?.upstream_tokens ?? {}).filter(
    (id) => !listed.has(id)
  )

  return (
    <div className='flex flex-col gap-4 border-t pt-4'>
      <div className='text-sm font-medium'>
        {t('Credentials of the service')}
      </div>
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

      {props.upstreams.map((upstream) => {
        const saved = status?.upstream_tokens[upstream.id]
        return (
          <SecretRow
            key={upstream.id}
            id={`price-sync-upstream-token-${upstream.id}`}
            label={t('Access token of {{name}}', { name: upstream.name })}
            hint={saved?.hint ?? ''}
            warning={
              saved && saved.base_url !== upstream.base_url
                ? t(
                    'This token was entered for {{saved}}, and the upstream’s address is now {{current}}. The service does not send it to the new address: if the address is right, enter the token again.',
                    { saved: saved.base_url, current: upstream.base_url }
                  )
                : undefined
            }
            description={t(
              'Made in the upstream console with these permissions: view your profile, and view, create and reveal API keys. The service reads your account’s groups and ratios with it and creates relay keys. It is sent only to {{url}}, the address saved for this upstream; save the upstream before entering its token.',
              { url: upstream.base_url }
            )}
            pending={saving || unavailable}
            onSave={(value) =>
              save({ upstream_tokens: { [upstream.id]: value } })
            }
          />
        )
      })}

      {orphaned.length > 0 && (
        <div className='flex flex-col gap-1.5'>
          <div className='text-sm'>{t('Tokens of removed upstreams')}</div>
          {orphaned.map((id) => (
            <SecretRow
              key={id}
              id={`price-sync-orphaned-token-${id}`}
              label={t('Upstream {{id}}', { id })}
              hint={status?.upstream_tokens[id]?.hint ?? ''}
              description={t(
                'This upstream is no longer listed, but its token is still kept for the service. Clear it.'
              )}
              pending={saving || unavailable}
              onSave={(value) => save({ upstream_tokens: { [id]: value } })}
            />
          ))}
        </div>
      )}

      <SecretRow
        id='price-sync-resend-key'
        label={t('Sending key for email notices')}
        hint={status?.resend_key ?? ''}
        description={t(
          'A Resend API key with sending access only, made for this service.'
        )}
        pending={saving || unavailable}
        onSave={(value) => save({ resend_key: value })}
      />

      <div className='flex flex-col gap-1.5'>
        <Label htmlFor='price-sync-recipients'>{t('Recipients')}</Label>
        {status && status.recipients.length > 0 && (
          <p className='text-sm'>{status.recipients.join(', ')}</p>
        )}
        <div className='flex flex-wrap items-center gap-2'>
          <Input
            id='price-sync-recipients'
            className='max-w-sm'
            value={recipients}
            placeholder='ops@example.com, owner@example.com'
            onChange={(event) => setRecipients(event.target.value)}
          />
          <Button
            type='button'
            variant='outline'
            size='sm'
            disabled={
              saving || unavailable || splitList(recipients).length === 0
            }
            onClick={async () => {
              if (await save({ recipients: splitList(recipients) })) {
                setRecipients('')
              }
            }}
          >
            {t('Replace recipients')}
          </Button>
          {status && status.recipients.length > 0 && (
            <Button
              type='button'
              variant='ghost'
              size='sm'
              disabled={saving || unavailable}
              onClick={() => setClearingRecipients(true)}
            >
              {t('Clear')}
            </Button>
          )}
        </div>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Up to 20 addresses, separated by commas. They are shown masked; to change them, enter the whole list again.'
          )}
        </p>
      </div>
      <ConfirmDialog
        open={clearingRecipients}
        onOpenChange={setClearingRecipients}
        destructive
        title={t('Remove all recipients?')}
        desc={t('The service sends no more email notices until you add one.')}
        confirmText={t('Clear')}
        isLoading={saving}
        handleConfirm={async () => {
          if (await save({ recipients: [] })) setClearingRecipients(false)
        }}
      />
      <SecureVerificationDialog {...verification.dialogProps} />
    </div>
  )
}
