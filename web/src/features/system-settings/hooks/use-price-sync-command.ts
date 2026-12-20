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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { updateSystemOption } from '../api'
import {
  PRICE_SYNC_KEYS,
  type PriceSyncAction,
  type PriceSyncReport,
} from '../models/lib/upstream-price-sync'

// While the service works on a request, the page reloads the report this
// often, for at most this long.
const POLL_MS = 5000
const WAIT_LIMIT_MS = 2 * 60 * 1000

type CommandRequest = {
  action: PriceSyncAction
  preview?: boolean
}

export function usePriceSyncCommand(report: PriceSyncReport | null) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [sent, setSent] = useState<{ id: string; at: number } | null>(null)
  const [timedOut, setTimedOut] = useState(false)
  const lastCommand = report?.last_command ?? null
  const waiting = sent !== null && lastCommand?.id !== sent.id && !timedOut

  useEffect(() => {
    if (!waiting || sent === null) return
    const timer = window.setInterval(() => {
      if (Date.now() - sent.at > WAIT_LIMIT_MS) {
        setTimedOut(true)
        return
      }
      void queryClient.invalidateQueries({ queryKey: ['system-options'] })
    }, POLL_MS)
    return () => window.clearInterval(timer)
  }, [waiting, sent, queryClient])

  const send = useMutation({
    mutationFn: async (request: CommandRequest) => {
      const command = {
        ...request,
        id: crypto.randomUUID(),
        requested_at: Math.floor(Date.now() / 1000),
      }
      requireServerSuccess(
        await updateSystemOption({
          key: PRICE_SYNC_KEYS.command,
          value: JSON.stringify(command),
        })
      )
      return command
    },
    onSuccess: (command) => {
      setSent({ id: command.id, at: Date.now() })
      setTimedOut(false)
      toast.success(t('Sent to the price sync service'))
    },
    onError: (error) => {
      handleServerError(error, t('Failed to send the request'))
    },
  })

  return {
    send,
    waiting,
    timedOut,
    lastCommand,
    busy: waiting || send.isPending,
  }
}
