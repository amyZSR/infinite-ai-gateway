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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { CryptoPaymentSettingsSection } from '../crypto-payment-settings-section'

const savedAddress =
  'https://pay.example.com/payments/epay/v1/order/create-transaction'

function CryptoSettingsFixture(props: { address: string; pid: string }) {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  return (
    <SettingsPageProvider actionsContainer={actions}>
      <div ref={setActions} />
      <CryptoPaymentSettingsSection
        defaultValues={{ address: props.address, pid: props.pid }}
      />
    </SettingsPageProvider>
  )
}

function renderCryptoSettings(saved = { address: savedAddress, pid: '1000' }) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <CryptoSettingsFixture address={saved.address} pid={saved.pid} />
    </QueryClientProvider>
  )
  return userEvent.setup()
}

afterEach(() => vi.restoreAllMocks())

describe('Crypto payment gateway settings', () => {
  it('shows a saved gateway with an empty password field for the secret', () => {
    renderCryptoSettings()

    expect(screen.getByLabelText('Gateway address')).toHaveValue(savedAddress)
    expect(screen.getByLabelText('Merchant ID')).toHaveValue('1000')
    const secret = screen.getByLabelText('Gateway secret key')
    expect(secret).toHaveAttribute('type', 'password')
    expect(secret).toHaveValue('')
  })

  it('saves only the trimmed secret when only a new secret is typed', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderCryptoSettings()

    await user.type(screen.getByLabelText('Gateway secret key'), ' new-secret ')
    await user.click(
      screen.getByRole('button', { name: 'Save crypto gateway settings' })
    )

    await waitFor(() =>
      expect(screen.getByLabelText('Gateway secret key')).toHaveValue('')
    )
    expect(request.mock.calls.map((call) => call[1])).toEqual([
      { key: 'crypto_payment_setting.epay_secret', value: 'new-secret' },
    ])
  })

  it('saves a new gateway without the trailing slash of its address', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderCryptoSettings({ address: '', pid: '' })

    await user.type(
      screen.getByLabelText('Gateway address'),
      `${savedAddress}/`
    )
    await user.type(screen.getByLabelText('Merchant ID'), '1000')
    await user.type(screen.getByLabelText('Gateway secret key'), 'secret')
    await user.click(
      screen.getByRole('button', { name: 'Save crypto gateway settings' })
    )

    await waitFor(() => expect(request).toHaveBeenCalledTimes(3))
    expect(request.mock.calls.map((call) => call[1])).toEqual([
      { key: 'crypto_payment_setting.epay_address', value: savedAddress },
      { key: 'crypto_payment_setting.epay_pid', value: '1000' },
      { key: 'crypto_payment_setting.epay_secret', value: 'secret' },
    ])
  })

  it('refuses a plain HTTP address and a merchant ID that is not a number', async () => {
    const request = vi.spyOn(api, 'put')
    const user = renderCryptoSettings({ address: '', pid: '' })

    await user.type(
      screen.getByLabelText('Gateway address'),
      'http://pay.example.com/payments/epay/v1/order/create-transaction'
    )
    await user.type(screen.getByLabelText('Merchant ID'), 'pid-1000')
    await user.click(
      screen.getByRole('button', { name: 'Save crypto gateway settings' })
    )

    expect(
      await screen.findByText(
        'The crypto gateway address must be an https:// URL without query parameters'
      )
    ).toBeInTheDocument()
    expect(
      screen.getByText('The crypto gateway merchant ID must be a number')
    ).toBeInTheDocument()
    expect(request).not.toHaveBeenCalled()
  })
})
