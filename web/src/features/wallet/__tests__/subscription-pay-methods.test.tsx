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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SubscriptionPlansCard } from '../components/subscription-plans-card'
import type { TopupInfo } from '../types'

const plan = {
  id: 1,
  title: 'Pro',
  price_amount: 10,
  currency: 'USD',
  duration_unit: 'month',
  duration_value: 1,
  quota_reset_period: 'never',
  enabled: true,
  sort_order: 0,
  allow_balance_pay: false,
  allow_wallet_overflow: true,
  max_purchase_per_user: 0,
  total_amount: 0,
}

// The stablecoin method is listed first, so it would be the default choice
// if subscriptions offered it.
const topupInfo: TopupInfo = {
  enable_online_topup: true,
  enable_stripe_topup: false,
  pay_methods: [
    { name: 'USDT (TRC20)', type: 'usdt.tron' },
    { name: 'Alipay', type: 'alipay' },
  ],
  min_topup: 1,
  stripe_min_topup: 1,
  amount_options: [],
  discount: {},
}

afterEach(() => vi.restoreAllMocks())

describe('Subscription purchase pay methods', () => {
  it('leaves stablecoin pay methods out of the subscription checkout', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
      if (url === '/api/subscription/plans') {
        return { data: { success: true, data: [{ plan }] } }
      }
      return {
        data: {
          success: true,
          data: { subscriptions: [], all_subscriptions: [] },
        },
      }
    })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={client}>
        <SubscriptionPlansCard topupInfo={topupInfo} />
      </QueryClientProvider>
    )
    const user = userEvent.setup()

    await user.click(
      await screen.findByRole('button', { name: 'Subscribe Now' })
    )

    const payMethod = await screen.findByRole('combobox')
    expect(payMethod).toHaveValue('Alipay')
    await user.click(payMethod)
    expect(
      await screen.findByRole('option', { name: 'Alipay' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('option', { name: 'USDT (TRC20)' })
    ).not.toBeInTheDocument()
  })
})
