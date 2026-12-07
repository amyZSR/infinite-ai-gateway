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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import {
  parsePriceSyncReport,
  type PriceSyncReport,
  type PriceSyncSettings,
} from '../lib/upstream-price-sync'
import { UpstreamPriceSyncCard } from '../upstream-price-sync-card'

const SYNCED: PriceSyncSettings = {
  enabled: true,
  channels: [
    {
      channel_id: 3,
      upstream_group: 'GPT-Plus',
      markup: 1.3,
      max_ratio: 1,
      auto_apply: true,
    },
  ],
}

// A report as the price sync service writes it: one channel in step, one
// alert, and removals that wait for confirmation.
const REPORT = parsePriceSyncReport(
  JSON.stringify({
    version: 1,
    checked_at: 1765000000,
    upstream_checked_at: 1765000300,
    enabled: true,
    channels: [
      {
        channel_id: 3,
        name: 'Upstream GPT-Plus',
        group: 'GPT-Plus',
        upstream_group: 'GPT-Plus',
        state: 'in_step',
        issue: null,
        ratio: { cost: 0.05, current: 0.065, target: 0.065 },
        add: [],
        remove: [],
        waiting: [],
        blocked: [],
        prices: [],
      },
    ],
    removal: {
      id: 'removal-1',
      items: [{ channel_id: 3, model: 'gpt-4.1', reason: 'vanished' }],
    },
    alerts: [
      {
        key: 'special_ratio_below_cost:vip',
        code: 'special_ratio_below_cost',
        params: {
          user_group: 'vip',
          group: 'GPT-Plus',
          ratio: 0.04,
          cost: 0.05,
        },
        since: 1765000000,
        acknowledged: false,
      },
    ],
    history: [],
  })
)

function PriceSyncFixture(props: {
  settings: PriceSyncSettings
  report: PriceSyncReport | null
}) {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  return (
    <SettingsPageProvider actionsContainer={actions}>
      <div ref={setActions} />
      <UpstreamPriceSyncCard
        defaultValues={props.settings}
        report={props.report}
      />
    </SettingsPageProvider>
  )
}

function renderPriceSync(
  settings: PriceSyncSettings = SYNCED,
  report: PriceSyncReport | null = REPORT
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <PriceSyncFixture settings={settings} report={report} />
    </QueryClientProvider>
  )
  return userEvent.setup()
}

function sentCommand(request: ReturnType<typeof vi.spyOn>) {
  const body = request.mock.calls[0][1] as { key: string; value: string }
  expect(body.key).toBe('upstream_price_sync.command')
  return JSON.parse(body.value)
}

beforeEach(() => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        items: [{ id: 3, name: 'Upstream GPT-Plus', group: 'GPT-Plus' }],
        total: 1,
      },
    },
  })
})

afterEach(() => vi.restoreAllMocks())

describe('Upstream price sync settings', () => {
  it('refuses a markup below 1 without saving', async () => {
    const request = vi.spyOn(api, 'put')
    const user = renderPriceSync()

    await user.clear(screen.getByLabelText('Markup'))
    await user.type(screen.getByLabelText('Markup'), '0.9')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    expect(
      await screen.findByText('The markup must be from 1 to 10')
    ).toBeInTheDocument()
    expect(request).not.toHaveBeenCalled()
  })

  it('saves the synced channels as a JSON list', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderPriceSync()

    await user.clear(screen.getByLabelText('Markup'))
    await user.type(screen.getByLabelText('Markup'), '1.5')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
    const body = request.mock.calls[0][1] as { key: string; value: string }
    expect(body.key).toBe('upstream_price_sync.channels')
    expect(JSON.parse(body.value)).toEqual([
      { ...SYNCED.channels[0], markup: 1.5 },
    ])
  })
})

describe('Upstream price sync report', () => {
  it('shows an alert in words', () => {
    renderPriceSync()

    expect(
      screen.getByText(
        'The special ratio 0.04 of user group vip in group GPT-Plus is below the upstream cost of 0.05',
        { exact: false }
      )
    ).toBeInTheDocument()
  })

  it('sends a check request and waits for the service to answer it', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderPriceSync()

    await user.click(screen.getByRole('button', { name: 'Check now' }))

    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
    expect(sentCommand(request)).toMatchObject({ action: 'check' })
    expect(
      await screen.findByText('Waiting for the price sync service…')
    ).toBeInTheDocument()
  })

  it('confirms the removals it lists, by the id of that list', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderPriceSync()

    await user.click(screen.getByRole('button', { name: 'Confirm removals' }))
    const dialog = await screen.findByRole('alertdialog')
    await user.click(
      within(dialog).getByRole('button', { name: 'Confirm removals' })
    )

    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
    expect(sentCommand(request)).toMatchObject({
      action: 'confirm_removals',
      removal_id: 'removal-1',
    })
  })

  it('keeps Apply now unavailable while changes are turned off', () => {
    renderPriceSync({ ...SYNCED, enabled: false })

    expect(screen.getByRole('button', { name: 'Apply now' })).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Confirm removals' })
    ).toBeDisabled()
  })
})
