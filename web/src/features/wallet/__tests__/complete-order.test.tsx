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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { BillingHistoryDialog } from '../components/dialogs/billing-history-dialog'
import type { TopupRecord } from '../types'

afterEach(() => {
  useAuthStore.setState(useAuthStore.getInitialState(), true)
})

function topupRecord(overrides: Partial<TopupRecord>): TopupRecord {
  return {
    id: 1,
    user_id: 7,
    amount: 10,
    money: 10,
    trade_no: 'USR7NOorder',
    payment_method: 'usdt.tron',
    payment_provider: 'epay_crypto',
    create_time: 1765000000,
    status: 'pending',
    ...overrides,
  }
}

async function renderBillingHistoryAsAdmin(record: TopupRecord) {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'admin', role: ROLE.ADMIN })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { total: 1, items: [record] } },
  })
  render(<BillingHistoryDialog open onOpenChange={vi.fn()} />)
  await screen.findByText(record.trade_no)
}

test.each([
  ['a pending crypto order', topupRecord({})],
  [
    'a pending Epay order',
    topupRecord({ payment_method: 'alipay', payment_provider: 'epay' }),
  ],
  ['an expired crypto order', topupRecord({ status: 'expired' })],
])('an admin viewing %s sees Complete Order', async (_name, record) => {
  await renderBillingHistoryAsAdmin(record)

  expect(screen.getByRole('button', { name: 'Complete Order' })).toBeVisible()
})

test.each([
  [
    'an expired Epay order',
    topupRecord({
      status: 'expired',
      payment_method: 'alipay',
      payment_provider: 'epay',
    }),
  ],
  [
    'an expired order from a server that sends no provider',
    topupRecord({ status: 'expired', payment_provider: undefined }),
  ],
  ['a paid crypto order', topupRecord({ status: 'success' })],
])('an admin viewing %s sees no Complete Order', async (_name, record) => {
  await renderBillingHistoryAsAdmin(record)

  expect(
    screen.queryByRole('button', { name: 'Complete Order' })
  ).not.toBeInTheDocument()
})

test('confirming Complete Order on an expired crypto order completes that order', async () => {
  const user = userEvent.setup()
  await renderBillingHistoryAsAdmin(
    topupRecord({ status: 'expired', trade_no: 'USR7NOlate' })
  )
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })

  await user.click(screen.getByRole('button', { name: 'Complete Order' }))
  await user.click(await screen.findByRole('button', { name: 'Confirm' }))

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/user/topup/complete', {
      trade_no: 'USR7NOlate',
    })
  )
})
