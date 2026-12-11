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
  DEFAULT_PRICE_SYNC_SETTINGS,
  parsePriceSyncReport,
  priceSyncOptionValues,
  type PriceSyncReport,
  type PriceSyncSettings,
} from '../lib/upstream-price-sync'
import { UpstreamPriceSyncCard } from '../upstream-price-sync-card'

const SYNCED: PriceSyncSettings = {
  ...DEFAULT_PRICE_SYNC_SETTINGS,
  enabled: true,
  upstreams: [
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
  ],
  channels: [
    {
      channel_id: 3,
      upstream_id: '',
      upstream_group: 'GPT-Plus',
      markup: 1.3,
      max_ratio: 1,
      auto_apply: true,
      auto_created: false,
    },
  ],
}

// A report as the price sync service writes it: one channel in step, one
// alert, removals that wait for confirmation, an upstream paused after a
// drop, and a group that is not resold.
const REPORT = parsePriceSyncReport(
  JSON.stringify({
    version: 2,
    checked_at: 1765000000,
    upstream_checked_at: 1765000300,
    enabled: true,
    locked: false,
    upstreams: [
      {
        id: 'main',
        name: 'Main',
        url: 'https://upstream.example',
        ok: false,
        code: 'upstream_dropped',
        groups: null,
        models: null,
        has_token: true,
        token_error: null,
        drop: { groups_from: 32, groups_to: 4, models_from: 109, models_to: 9 },
      },
    ],
    admission: [
      {
        upstream_id: 'main',
        url: 'https://upstream.example',
        group: 'Sora',
        downstream_group: 'Sora',
        models: 3,
        priceable: 0,
        cost: 1,
        target: 1.3,
        state: 'not_admitted',
        reason: 'unpriceable',
        channel_id: null,
      },
    ],
    channels: [
      {
        channel_id: 3,
        name: 'Upstream GPT-Plus',
        group: 'GPT-Plus',
        upstream_id: 'main',
        upstream_group: 'GPT-Plus',
        auto_created: false,
        locked: false,
        status: 1,
        disabled_reason: null,
        state: 'in_step',
        issue: null,
        markup: 1.3,
        ratio: { cost: 0.05, current: 0.065, target: 0.065 },
        add: [],
        remove: [],
        waiting: [],
        blocked: [],
        prices: [],
      },
    ],
    removals: [
      {
        id: 'removal-1',
        channel_id: 3,
        total: 2,
        items: [{ model: 'gpt-4.1', reason: 'vanished' }],
      },
    ],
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
    relay_keys: [],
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

// The synced channels as the console stored them; a test changes it to play
// the service adding a channel meanwhile.
let storedChannels = ''

function savedOptions(request: ReturnType<typeof vi.spyOn>) {
  return request.mock.calls.map(
    (call: unknown[]) => (call[1] as { key: string; value: unknown }).key
  )
}

function sentCommand(request: ReturnType<typeof vi.spyOn>) {
  const body = request.mock.calls[0][1] as { key: string; value: string }
  expect(body.key).toBe('upstream_price_sync.command')
  return JSON.parse(body.value)
}

beforeEach(() => {
  storedChannels = String(
    priceSyncOptionValues(SYNCED)['upstream_price_sync.channels']
  )
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/option/') {
      return {
        data: {
          success: true,
          data: [
            { key: 'upstream_price_sync.channels', value: storedChannels },
          ],
        },
      }
    }
    if (url === '/api/option/price_sync/credentials') {
      return {
        data: {
          success: true,
          data: {
            available: true,
            token: null,
            token_scopes: ['option:read'],
            upstream_tokens: {},
            recipients: ['o***@example.com'],
          },
        },
      }
    }
    return {
      data: {
        success: true,
        data: {
          items: [{ id: 3, name: 'Upstream GPT-Plus', group: 'GPT-Plus' }],
          total: 1,
        },
      },
    }
  })
})

afterEach(() => vi.restoreAllMocks())

describe('Upstream price sync settings', () => {
  it('refuses a markup that does not keep the minimum margin, without saving', async () => {
    const request = vi.spyOn(api, 'put')
    const user = renderPriceSync()

    await user.clear(screen.getByLabelText('Markup'))
    await user.type(screen.getByLabelText('Markup'), '1.01')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    expect(
      await screen.findByText('The markup must keep the minimum margin')
    ).toBeInTheDocument()
    expect(request).not.toHaveBeenCalled()
  })

  it('saves a changed markup in the synced channel list', async () => {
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
      {
        channel_id: 3,
        upstream_group: 'GPT-Plus',
        markup: 1.5,
        max_ratio: 1,
        auto_apply: true,
      },
    ])
  })

  it('saves an emptied markup as 0, which uses the default markup', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderPriceSync()

    await user.clear(screen.getByLabelText('Markup'))
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
    const body = request.mock.calls[0][1] as { value: string }
    expect(JSON.parse(body.value)[0].markup).toBe(0)
  })

  it('refuses to save the channels when the service changed them while the page was open', async () => {
    storedChannels = JSON.stringify([
      ...JSON.parse(storedChannels),
      {
        channel_id: 9,
        upstream_id: 'main',
        upstream_group: 'GLM',
        markup: 0,
        max_ratio: 0,
        auto_apply: true,
        auto_created: true,
      },
    ])
    const request = vi.spyOn(api, 'put')
    const user = renderPriceSync()

    await user.clear(screen.getByLabelText('Markup'))
    await user.type(screen.getByLabelText('Markup'), '1.5')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() =>
      expect(api.get).toHaveBeenCalledWith('/api/option/', {
        disableDuplicate: true,
      })
    )
    expect(request).not.toHaveBeenCalled()
    // The list now shows the channel the service added.
    expect(await screen.findAllByLabelText('Markup')).toHaveLength(2)
  })

  it('writes no channels when the stored list cannot be read', async () => {
    vi.mocked(api.get).mockImplementation(async () => ({
      data: { success: false, message: 'Database is busy' },
    }))
    const request = vi.spyOn(api, 'put')
    const user = renderPriceSync()

    await user.clear(screen.getByLabelText('Markup'))
    await user.type(screen.getByLabelText('Markup'), '1.5')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() =>
      expect(api.get).toHaveBeenCalledWith('/api/option/', {
        disableDuplicate: true,
      })
    )
    expect(request).not.toHaveBeenCalled()
  })

  it('keeps the edits not saved yet when a save stops halfway', async () => {
    let refresh: (settings: PriceSyncSettings) => void = () => undefined
    function Refetching() {
      const [settings, setSettings] = useState(SYNCED)
      refresh = setSettings
      return <PriceSyncFixture settings={settings} report={REPORT} />
    }
    const request = vi
      .spyOn(api, 'put')
      .mockImplementationOnce(async () => {
        // The stored settings refresh after each key saved.
        refresh({ ...SYNCED, default_markup: 1.4 })
        return { data: { success: true } }
      })
      .mockResolvedValueOnce({
        data: { success: false, message: 'The channels were not saved' },
      })
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    render(
      <QueryClientProvider client={client}>
        <Refetching />
      </QueryClientProvider>
    )
    const user = userEvent.setup()

    await user.clear(screen.getByLabelText('Default markup'))
    await user.type(screen.getByLabelText('Default markup'), '1.4')
    await user.clear(screen.getByLabelText('Markup'))
    await user.type(screen.getByLabelText('Markup'), '1.5')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(request).toHaveBeenCalledTimes(2))
    expect(savedOptions(request)).toEqual([
      'upstream_price_sync.default_markup',
      'upstream_price_sync.channels',
    ])
    expect(screen.getByLabelText('Markup')).toHaveValue(1.5)
  })

  it('refuses an upstream reached over plain http from outside the server', async () => {
    const request = vi.spyOn(api, 'put')
    const user = renderPriceSync()

    await user.click(screen.getByRole('button', { name: /^Edit$/ }))
    await user.clear(screen.getByLabelText('Address'))
    await user.type(screen.getByLabelText('Address'), 'http://upstream.example')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    expect(
      await screen.findByText('Enter an https address without a trailing slash')
    ).toBeInTheDocument()
    expect(request).not.toHaveBeenCalled()
  })

  it('saves the upstream token together with its configuration', async () => {
    const request = vi.spyOn(api, 'put').mockResolvedValue({
      data: {
        success: true,
        data: { available: true, upstream_tokens: {}, recipients: [] },
      },
    })
    const user = renderPriceSync()
    await user.click(screen.getByRole('button', { name: /^Edit$/ }))
    await user.type(
      await screen.findByLabelText('Access token of Main'),
      'upstream-test-token'
    )
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() =>
      expect(request).toHaveBeenCalledWith(
        '/api/option/price_sync/upstreams',
        expect.objectContaining({
          upstreams: [
            expect.objectContaining({
              id: 'main',
              base_url: 'https://upstream.example',
            }),
          ],
          upstream_tokens: { main: 'upstream-test-token' },
        })
      )
    )
  })

  it('edits recipients and requests a test from the email card only', async () => {
    const request = vi.spyOn(api, 'put').mockResolvedValue({
      data: {
        success: true,
        data: {
          available: true,
          upstream_tokens: {},
          recipients: ['a***@example.com', 'b***@example.com'],
        },
      },
    })
    const user = renderPriceSync()
    const card = screen
      .getByText('Email notices', { selector: '[data-slot=card-title]' })
      .closest('[data-slot=card]') as HTMLElement
    const email = within(card)
    const field = await email.findByLabelText('Recipients')
    await waitFor(() => expect(field).toBeEnabled())
    await user.type(field, 'a@example.com, b@example.com')
    expect(screen.getAllByLabelText('Recipients')).toHaveLength(1)
    expect(screen.queryByLabelText('Sender')).not.toBeInTheDocument()
    await user.click(email.getByRole('button', { name: 'Replace recipients' }))
    await waitFor(() =>
      expect(request).toHaveBeenCalledWith(
        '/api/option/price_sync/credentials',
        {
          recipients: ['a@example.com', 'b@example.com'],
        }
      )
    )
    const testEmail = email.getByRole('button', { name: 'Send a test email' })
    await waitFor(() => expect(testEmail).toBeEnabled())
    await user.click(testEmail)
    await waitFor(() =>
      expect(request).toHaveBeenCalledWith(
        '/api/option/',
        expect.objectContaining({
          key: 'upstream_price_sync.command',
          value: expect.stringContaining('test_notify'),
        })
      )
    )
  })

  it('saves a lower minimum margin before the markup it allows', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderPriceSync()

    await user.clear(screen.getByLabelText('Minimum margin'))
    await user.type(screen.getByLabelText('Minimum margin'), '0')
    await user.clear(screen.getByLabelText('Markup'))
    await user.type(screen.getByLabelText('Markup'), '1.01')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(request).toHaveBeenCalledTimes(2))
    expect(savedOptions(request)).toEqual([
      'upstream_price_sync.min_margin',
      'upstream_price_sync.channels',
    ])
  })

  it('locks a channel by turning off its automatic changes', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderPriceSync()

    await user.click(screen.getByRole('switch', { name: 'Locked' }))
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
    const body = request.mock.calls[0][1] as { value: string }
    expect(JSON.parse(body.value)[0].auto_apply).toBe(false)
  })

  it('shows that the global lock is on', () => {
    renderPriceSync({ ...SYNCED, locked: true })

    expect(screen.getByText('The global lock is on')).toBeInTheDocument()
  })
})

describe('Upstream price sync layout', () => {
  it('shows one upstream sync interval and no threshold controls', () => {
    renderPriceSync()

    const titles = [
      'Switches',
      'Markup and margin',
      'Upstream sync interval',
      'Upstreams',
      'Credentials of the service',
      'New channels',
      'Email notices',
      'Synced channels',
      'Sync report',
      'Upstream groups',
      'Channel status',
    ].map((title) =>
      screen.getByText(title, { selector: '[data-slot=card-title]' })
    )
    expect(screen.queryByText('Safety pauses')).not.toBeInTheDocument()
    expect(
      screen.queryByLabelText('Full check interval (seconds)')
    ).not.toBeInTheDocument()
    for (const [index, title] of titles.slice(1).entries()) {
      expect(
        titles[index].compareDocumentPosition(title) &
          Node.DOCUMENT_POSITION_FOLLOWING
      ).toBeTruthy()
    }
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

  it('says why an upstream group is not resold', () => {
    renderPriceSync()

    expect(
      screen.getByText('Not resold: no model can be priced here')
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

  it('does not offer threshold overrides for an older report', () => {
    renderPriceSync()
    expect(
      screen.queryByRole('button', { name: 'Confirm removals' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Accept the change' })
    ).not.toBeInTheDocument()
  })

  it('reads a report of the service from before this version without inventing counts', () => {
    const old = parsePriceSyncReport(
      JSON.stringify({
        version: 1,
        upstreams: [{ url: 'https://upstream.example', ok: true }],
        removals: [{ id: 'r', channel_id: 3, total: 2 }],
      })
    )
    renderPriceSync(SYNCED, old)

    expect(screen.getByText('- groups, - models')).toBeInTheDocument()
  })

  it('displays a valid empty upstream differently from an invalid response', () => {
    const report = parsePriceSyncReport(
      JSON.stringify({
        upstreams: [
          {
            id: 'main',
            name: 'Empty upstream',
            url: 'https://upstream.example',
            ok: true,
            groups: 0,
            models: 0,
          },
          {
            id: 'other',
            name: 'Failing upstream',
            url: 'https://other.example',
            ok: false,
            code: 'upstream_invalid',
          },
        ],
      })
    )
    renderPriceSync(SYNCED, report)
    expect(screen.getAllByText('0 groups, 0 models').length).toBeGreaterThan(0)
    expect(screen.getByText('Invalid upstream response')).toBeInTheDocument()
  })

  it('keeps Apply now unavailable while changes are turned off', () => {
    renderPriceSync({ ...SYNCED, enabled: false })

    expect(screen.getByRole('button', { name: 'Apply now' })).toBeDisabled()
  })
})
