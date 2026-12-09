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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api, type ApiRequestConfig } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import type { PriceSyncCredentials } from '../lib/upstream-price-sync'
import { UpstreamPriceSyncCredentials } from '../upstream-price-sync-credentials'

const SCOPES = ['channel:read', 'option:read']
const NOW = Math.floor(Date.now() / 1000)

let credentials: PriceSyncCredentials

function renderCredentials() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <UpstreamPriceSyncCredentials
        upstreams={[
          {
            id: 'main',
            name: 'Main',
            base_url: 'https://upstream.example',
            enabled: true,
            auto_create: true,
            user_id: 0,
            group_prefix: '',
            excluded_groups: '',
          },
        ]}
      />
    </QueryClientProvider>
  )
  return userEvent.setup()
}

beforeEach(() => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  vi.stubGlobal('localStorage', {
    getItem: () => null,
    setItem: () => undefined,
    removeItem: () => undefined,
  })
  credentials = {
    available: true,
    token: null,
    token_scopes: SCOPES,
    upstream_tokens: { main: '…6789' },
    resend_key: '',
    recipients: ['o***@example.com'],
  }
  vi.spyOn(api, 'get').mockImplementation(
    async (url, config?: ApiRequestConfig) => {
      if (url === '/api/option/price_sync/credentials') {
        return { data: { success: true, data: credentials } }
      }
      if (url === '/api/verify/methods') {
        return {
          data: {
            success: true,
            data: {
              scope: config?.params?.scope,
              methods: [{ method: 'password', available: true }],
              oauth_providers: [],
              password_encryption_enabled: false,
            },
          },
        }
      }
      throw new Error(`Unexpected GET ${url}`)
    }
  )
})

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('Price sync credentials', () => {
  it('shows saved credentials by their last characters and masked recipients', async () => {
    renderCredentials()

    expect(await screen.findByPlaceholderText('Set: …6789')).toBeInTheDocument()
    expect(screen.getByText('o***@example.com')).toBeInTheDocument()
    expect(screen.getByText('No token yet')).toBeInTheDocument()
  })

  it('sends a new upstream token and clears the field', async () => {
    const request = vi.spyOn(api, 'put').mockResolvedValue({
      data: {
        success: true,
        data: { ...credentials, upstream_tokens: { main: '…4321' } },
      },
    })
    const user = renderCredentials()
    const field = await screen.findByLabelText('Access token of Main')

    await user.type(field, 'nap_newUpstreamToken4321')
    await user.click(screen.getAllByRole('button', { name: 'Save' })[0])

    await waitFor(() =>
      expect(request).toHaveBeenCalledWith(
        '/api/option/price_sync/credentials',
        {
          upstream_tokens: { main: 'nap_newUpstreamToken4321' },
        }
      )
    )
    expect(field).toHaveValue('')
  })

  it('generates the service token with a proof for its exact grant, and shows only its hint', async () => {
    const post = vi.spyOn(api, 'post').mockImplementation(async (url, data) => {
      if (url === '/api/verify') {
        return {
          data: {
            success: true,
            data: {
              proof_token: 'one-use-proof',
              scope: (data as { scope: string }).scope,
              method: 'password',
              expires_at: NOW + 60,
            },
          },
        }
      }
      if (url === '/api/option/price_sync/token') {
        return {
          data: {
            success: true,
            data: {
              ...credentials,
              token: {
                id: 5,
                hint: '…Zx9q',
                created_at: NOW,
                expires_at: NOW + 30 * 86400,
                active: true,
              },
            },
          },
        }
      }
      throw new Error(`Unexpected POST ${url}`)
    })
    const user = renderCredentials()

    await user.click(
      await screen.findByRole('button', { name: 'Generate new token' })
    )
    await user.type(
      await screen.findByLabelText('Password', { selector: 'input' }),
      'current-password'
    )
    await user.click(screen.getByRole('button', { name: 'Verify' }))

    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/option/price_sync/token',
        {},
        expect.objectContaining({
          headers: { 'X-Security-Proof': 'one-use-proof' },
          singleUseAuthorization: true,
        })
      )
    )
    expect(
      post.mock.calls.find(([url]) => url === '/api/verify')?.[1]
    ).toMatchObject({
      scope: 'access_token.generate',
      context: { scopes: SCOPES, expires_at: 0 },
    })
    expect(await screen.findByText('Handed over')).toBeInTheDocument()
  })

  it('tells that the server has no credentials directory', async () => {
    credentials = { ...credentials, available: false }
    renderCredentials()

    expect(
      await screen.findByText(
        'This server has no directory for the price sync credentials. Set PRICE_SYNC_CREDENTIALS_DIR for new-api, as the deploy kit does.'
      )
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Generate new token' })
    ).toBeDisabled()
  })
})
