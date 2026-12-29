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

import { getTaskRows } from '../../api'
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

function sentCommand(request: ReturnType<typeof vi.spyOn>) {
  const body = request.mock.calls[0][1] as { key: string; value: string }
  expect(body.key).toBe('upstream_price_sync.command')
  return JSON.parse(body.value)
}

beforeEach(() => {
  const storedChannels = String(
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
    if (url === '/api/option/price_sync/task_policy') {
      return { data: { success: true, data: [] } }
    }
    if (url === '/api/verify/methods') {
      return {
        data: {
          success: true,
          data: {
            scope: 'price_sync.task.approve',
            methods: [{ method: 'password', available: true }],
            oauth_providers: [],
            password_encryption_enabled: false,
          },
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
  it('saves pricing and automatic channel settings on the upstream', async () => {
    const request = vi.spyOn(api, 'put').mockResolvedValue({
      data: {
        success: true,
        data: { available: true, upstream_tokens: {}, recipients: [] },
      },
    })
    const user = renderPriceSync()
    await user.click(screen.getByRole('tab', { name: 'Sync settings' }))
    await user.click(screen.getByRole('button', { name: /^Edit$/ }))
    await user.type(screen.getByLabelText('Markup'), '1')
    await user.type(screen.getByLabelText('Ratio limit'), '0')
    await user.click(screen.getByRole('button', { name: 'New channels' }))
    await user.clear(
      screen.getByLabelText('Daily limit of each relay key (USD)')
    )
    await user.type(
      screen.getByLabelText('Daily limit of each relay key (USD)'),
      '20'
    )
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() =>
      expect(request).toHaveBeenCalledWith(
        '/api/option/price_sync/upstreams',
        expect.objectContaining({
          upstreams: [
            expect.objectContaining({
              markup: 1,
              max_ratio: 0,
              auto_channel: expect.objectContaining({
                relay_key_daily_usd: 20,
              }),
            }),
          ],
        })
      )
    )
  })

  it('sends the original bindings so the server can reject a concurrent edit', async () => {
    const request = vi.spyOn(api, 'put').mockResolvedValue({
      data: {
        success: false,
        message: 'The upstream list has changed. Refresh and try again.',
      },
    })
    const user = renderPriceSync()
    await user.click(screen.getByRole('tab', { name: 'Groups and channels' }))
    await user.click(screen.getByRole('button', { name: 'Synced channels' }))
    const lock = screen.getByRole('switch', { name: 'Locked' })
    await user.click(lock)
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() =>
      expect(request).toHaveBeenCalledWith(
        '/api/option/price_sync/upstreams',
        expect.objectContaining({
          expected_channels: [
            expect.objectContaining({ channel_id: 3, auto_apply: true }),
          ],
          channels: [
            expect.objectContaining({ channel_id: 3, auto_apply: false }),
          ],
        })
      )
    )
    expect(lock).toBeChecked()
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
        refresh({ ...SYNCED, upstream_seconds: 600 })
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
    await user.click(screen.getByRole('tab', { name: 'Sync settings' }))
    await user.clear(screen.getByLabelText('Upstream read interval (seconds)'))
    await user.type(
      screen.getByLabelText('Upstream read interval (seconds)'),
      '600'
    )
    await user.click(screen.getByRole('button', { name: /^Edit$/ }))
    await user.type(screen.getByLabelText('Markup'), '1.5')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(request).toHaveBeenCalledTimes(2))
    expect(request.mock.calls.map(([url]) => url)).toEqual([
      '/api/option/',
      '/api/option/price_sync/upstreams',
    ])
    expect(screen.getByLabelText('Markup')).toHaveValue(1.5)
  })

  it('refuses an upstream reached over plain http from outside the server', async () => {
    const request = vi.spyOn(api, 'put')
    const user = renderPriceSync()
    await user.click(screen.getByRole('tab', { name: 'Sync settings' }))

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
    await user.click(screen.getByRole('tab', { name: 'Sync settings' }))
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
    await user.click(screen.getByRole('tab', { name: 'Sync settings' }))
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

  it('saves a markup of 1 and a default ratio limit', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderPriceSync()
    await user.click(screen.getByRole('tab', { name: 'Sync settings' }))
    await user.clear(screen.getByLabelText('Default markup'))
    await user.type(screen.getByLabelText('Default markup'), '1')
    await user.clear(screen.getByLabelText('Default ratio limit'))
    await user.type(screen.getByLabelText('Default ratio limit'), '1.2')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() =>
      expect(request).toHaveBeenCalledWith(
        '/api/option/price_sync/upstreams',
        expect.objectContaining({ default_markup: 1, max_ratio: 1.2 })
      )
    )
  })

  it('locks a channel by turning off its automatic changes', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderPriceSync()
    await user.click(screen.getByRole('tab', { name: 'Groups and channels' }))
    await user.click(screen.getByRole('button', { name: 'Synced channels' }))

    await user.click(screen.getByRole('switch', { name: 'Locked' }))
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
    expect(request).toHaveBeenCalledWith(
      '/api/option/price_sync/upstreams',
      expect.objectContaining({
        channels: [expect.objectContaining({ auto_apply: false })],
      })
    )
  })

  it('shows that the global lock is on', () => {
    renderPriceSync({ ...SYNCED, locked: true })

    expect(screen.getByText('The global lock is on')).toBeInTheDocument()
  })

  it('keeps the global lock on when saving changed pricing fails', async () => {
    const request = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: false, message: 'Pricing was not saved' },
    })
    const user = renderPriceSync({ ...SYNCED, locked: true })
    await user.click(screen.getByRole('tab', { name: 'Sync settings' }))
    await user.click(screen.getByRole('switch', { name: 'Global lock' }))
    await user.clear(screen.getByLabelText('Default ratio limit'))
    await user.type(screen.getByLabelText('Default ratio limit'), '1.2')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
    expect(request).toHaveBeenCalledWith(
      '/api/option/price_sync/upstreams',
      expect.objectContaining({ max_ratio: 1.2 })
    )
  })
})

describe('Upstream price sync layout', () => {
  it('shows one upstream sync interval and no threshold controls', async () => {
    const user = renderPriceSync()
    expect(screen.getByRole('tab', { name: /Task pricing/ })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(
      screen.queryByRole('button', { name: 'Edit' })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('tab', { name: 'Sync settings' }))

    const titles = [
      'Switches',
      'Markup and ratio limit',
      'Upstream sync interval',
      'Upstreams',
      'Email notices',
    ].map((title) =>
      screen.getByText(title, { selector: '[data-slot=card-title]' })
    )
    expect(screen.queryByText('Safety pauses')).not.toBeInTheDocument()
    expect(
      screen.queryByText('Credentials of the service')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText('Channel status', {
        selector: '[data-slot=card-title]',
      })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText('Email notices: off or not set up')
    ).not.toBeInTheDocument()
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
  function renderTaskReport() {
    if (!REPORT) throw new Error('Missing fixture')
    return renderPriceSync(SYNCED, {
      ...REPORT,
      task_pricing: {
        total: 1,
        checked_at: Math.floor(Date.now() / 1000),
        batch: '0123456789abcdef',
        rows: [
          {
            group: 'demo',
            model: 'example-video',
            channel_id: 3,
            upstream_id: 'main',
            state: 'plugin_missing',
            contracts: { '': 'a'.repeat(64) },
            usage: { '': 'seconds (second)' },
            adapter: {
              plugin: 'example',
              plugin_version: '1.0.0',
              protocol: 'openai_video',
              sha256: 'a'.repeat(64),
            },
          },
        ],
      },
    })
  }
  it('rechecks a reported task without applying pricing or approving a plugin', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderTaskReport()
    await user.click(
      screen.getByRole('button', { name: 'Recheck task pricing' })
    )
    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
    expect(sentCommand(request)).toMatchObject({ action: 'recheck_task' })
  })

  it('requires settlement evidence even for a built-in adapter', async () => {
    const request = vi.spyOn(api, 'put')
    mockReviewPost()
    const user = renderTaskReport()

    expect(await screen.findByText('example-video')).toBeInTheDocument()
    const review = await screen.findByRole('button', { name: 'Match plugin' })
    await waitFor(() => expect(review).toBeEnabled())
    await user.click(review)
    expect(await screen.findByText('seconds (second)')).toBeInTheDocument()
    await user.click(
      await screen.findByRole('button', { name: 'Use built-in adapter' })
    )
    const submit = screen.getByRole('button', { name: 'Continue' })
    expect(submit).toBeDisabled()
    await user.type(
      screen.getByLabelText('Settlement test reference'),
      'sample-1'
    )
    expect(submit).toBeDisabled()
    await user.click(
      screen.getByRole('switch', { name: 'Allow automatic channel binding' })
    )
    expect(submit).toBeEnabled()
    expect(request).not.toHaveBeenCalled()
  })

  function mockReviewPost() {
    const scope = 'price_sync.task.approve'
    const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
      if (url === '/api/option/price_sync/task_compare') {
        const expr = 'tier("standard", u("seconds") * 0.1)'
        return {
          data: {
            success: true,
            data: {
              upstream: [{ branch: '', expr }],
              upstream_ratio: 1,
              local_ratio: 1.3,
              local_expr: expr,
              plugin: 'example',
              state: 'approval_required',
            },
          },
        }
      }
      if (url !== '/api/verify') throw new Error(`Unexpected POST ${url}`)
      return {
        data: {
          success: true,
          data: {
            proof_token: 'one-use-proof',
            scope,
            method: 'password',
            expires_at: Math.floor(Date.now() / 1000) + 60,
          },
        },
      }
    })
    return post
  }

  it('verifies manual task approval before submitting the policy on Continue', async () => {
    if (!REPORT) throw new Error('Missing fixture')
    const scope = 'price_sync.task.approve'
    const post = mockReviewPost()
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true, data: { revision: 1 } } })
    const user = renderPriceSync(SYNCED, {
      ...REPORT,
      task_pricing: {
        checked_at: Math.floor(Date.now() / 1000),
        batch: '0123456789abcdef',
        total: 1,
        rows: [
          {
            upstream_id: 'main',
            group: 'demo',
            model: 'example-video',
            channel_id: 3,
            state: 'approval_required',
            plugin: 'example',
            plugin_version: '1.0.0',
            protocols: ['openai_video'],
            sha256: 'b'.repeat(64),
            contracts: { '': 'c'.repeat(64) },
            price_current: true,
            review: {
              input: { channel_id: 3, rules: [{ branch: '' }] },
              price_hash: 'd'.repeat(64),
              version: 'v1',
            },
          },
        ],
      },
    })

    const approve = await screen.findByRole('button', { name: 'Approve' })
    await waitFor(() => expect(approve).toBeEnabled())
    await user.click(approve)
    await user.type(
      screen.getByLabelText('Settlement test reference'),
      'sample-1'
    )
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await user.type(
      await screen.findByLabelText('Password', { selector: 'input' }),
      'example-password'
    )
    expect(api.get).toHaveBeenCalledWith(
      '/api/verify/methods',
      expect.objectContaining({ params: { scope } })
    )
    expect(request).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Verify' }))
    await waitFor(() =>
      expect(request).toHaveBeenCalledWith(
        '/api/option/price_sync/task_policy',
        expect.objectContaining({
          model: 'example-video',
          channel_id: 3,
          batch: '0123456789abcdef',
          enabled: true,
          evidence: 'sample-1',
          bind: false,
          install: false,
        }),
        expect.objectContaining({
          headers: { 'X-Security-Proof': 'one-use-proof' },
          singleUseAuthorization: true,
        })
      )
    )
    // Saving a policy also schedules a separate read-only pricing recheck.
    await waitFor(() => expect(request).toHaveBeenCalledTimes(2))
    expect(request.mock.calls.map(([url]) => url)).toEqual([
      '/api/option/price_sync/task_policy',
      '/api/option/',
    ])
    expect(request.mock.calls[1][1]).toMatchObject({
      key: 'upstream_price_sync.command',
      value: expect.stringContaining('"recheck_task"'),
    })
    expect(request.mock.calls[1][2]?.headers ?? {}).not.toHaveProperty(
      'X-Security-Proof'
    )
    expect(
      post.mock.calls.find(([url]) => url === '/api/verify')?.[1]
    ).toMatchObject({ scope, method: 'password' })
  })

  async function openApprovalDraft() {
    if (!REPORT) throw new Error('Missing fixture')
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    const user = userEvent.setup()
    const initial: PriceSyncReport = {
      ...REPORT,
      task_pricing: {
        checked_at: Math.floor(Date.now() / 1000) - 10,
        batch: '0123456789abcdef',
        total: 1,
        rows: [
          {
            upstream_id: 'main',
            group: 'demo',
            model: 'example-video',
            channel_id: 3,
            state: 'approval_required',
            plugin: 'example',
            plugin_version: '1.0.0',
            protocols: ['openai_video'],
            sha256: 'b'.repeat(64),
            contracts: { '': 'c'.repeat(64) },
            price_current: true,
            review: {
              input: { channel_id: 3, rules: [{ branch: '' }] },
              price_hash: 'd'.repeat(64),
              version: 'v1',
            },
          },
        ],
      },
    }
    const renderReport = (report: PriceSyncReport) => (
      <QueryClientProvider client={client}>
        <PriceSyncFixture settings={SYNCED} report={report} />
      </QueryClientProvider>
    )
    const view = render(renderReport(initial))
    const task = initial.task_pricing
    if (!task) throw new Error('Missing task pricing')
    const update = (
      batch = task.batch,
      channel = 3,
      command?: string,
      ok = true
    ) => {
      view.rerender(
        renderReport({
          ...initial,
          last_command: command
            ? {
                id: command,
                action: 'recheck_task',
                done_at: task.checked_at + 5,
                ok,
              }
            : null,
          task_pricing: {
            ...task,
            batch,
            checked_at: task.checked_at + 5,
            rows: task.rows.map((item) => ({ ...item, channel_id: channel })),
          },
        })
      )
    }
    const approve = await screen.findByRole('button', { name: 'Approve' })
    await waitFor(() => expect(approve).toBeEnabled())
    await user.click(approve)
    const reference = screen.getByLabelText('Settlement test reference')
    await user.type(reference, 'case-7')
    return { user, reference, update }
  }

  it('retains a same-batch draft and checks the byte length of the reference', async () => {
    const request = vi.spyOn(api, 'put')
    mockReviewPost()
    const { user, reference, update } = await openApprovalDraft()
    const submit = screen.getByRole('button', { name: 'Continue' })
    await user.click(
      screen.getByRole('switch', { name: 'Allow automatic channel binding' })
    )
    update()
    expect(reference).toHaveValue('case-7')
    expect(
      screen.getByRole('switch', { name: 'Allow automatic channel binding' })
    ).toBeChecked()
    expect(submit).toBeEnabled()
    await user.clear(reference)
    await user.paste('测'.repeat(43))
    expect(submit).toBeDisabled()
    expect(screen.getByText(/exceeds 128 bytes/)).toBeInTheDocument()
    expect(request).not.toHaveBeenCalled()
  })

  it('never transfers an approval to a different channel', async () => {
    mockReviewPost()
    const { reference, update } = await openApprovalDraft()
    update('1111111111111111', 9)
    expect(reference).toHaveValue('case-7')
    expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
    expect(
      screen.queryByRole('button', { name: 'Load latest details for review' })
    ).not.toBeInTheDocument()
    expect(await screen.findByText(/no longer eligible/)).toBeInTheDocument()
  })

  it('does not truncate a pasted reference and accepts exactly 128 bytes', async () => {
    mockReviewPost()
    const { user, reference } = await openApprovalDraft()
    const submit = screen.getByRole('button', { name: 'Continue' })
    await user.clear(reference)
    await user.paste('z'.repeat(129))
    expect(reference).toHaveValue('z'.repeat(129))
    expect(screen.getByText(/exceeds 128 bytes/)).toBeInTheDocument()
    expect(submit).toBeDisabled()
    await user.keyboard('{End}{Backspace}')
    expect(reference).toHaveValue('z'.repeat(128))
    expect(submit).toBeEnabled()
  })

  it('blocks on a failed formula reload and permits a successful retry without resubmitting', async () => {
    const post = mockReviewPost()
    const request = vi.spyOn(api, 'put')
    const { user, reference, update } = await openApprovalDraft()
    const submit = screen.getByRole('button', { name: 'Continue' })
    await waitFor(() => expect(submit).toBeEnabled())
    post.mockRejectedValueOnce(new Error('comparison unavailable'))
    update('1111111111111111')
    await user.click(
      await screen.findByRole('button', {
        name: 'Load latest details for review',
      })
    )
    const retry = await screen.findByRole('button', { name: 'Retry' })
    expect(submit).toBeDisabled()
    expect(reference).toHaveValue('case-7')
    await user.click(retry)
    await waitFor(() => expect(submit).toBeEnabled())
    expect(request).not.toHaveBeenCalled()
    expect(
      post.mock.calls.every(
        ([url]) => url === '/api/option/price_sync/task_compare'
      )
    ).toBe(true)
  })

  it('restores the actual plugin after a same-batch conflict, even after a failed recheck', async () => {
    mockReviewPost()
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValueOnce({
        data: { success: false, code: 'TASK_PLUGIN_CHANGED' },
      })
      .mockResolvedValue({ data: { success: true } })
    const { user, reference, update } = await openApprovalDraft()
    const version = screen.getByLabelText('Version')
    await user.clear(version)
    await user.type(version, '9.9.9')
    await user.click(
      screen.getByRole('switch', { name: 'Allow automatic channel binding' })
    )
    const submit = screen.getByRole('button', { name: 'Continue' })
    await user.click(submit)
    await user.type(
      await screen.findByLabelText('Password', { selector: 'input' }),
      'example-password'
    )
    await user.click(screen.getByRole('button', { name: 'Verify' }))
    await waitFor(() => expect(request).toHaveBeenCalledTimes(2))
    const commandId = (index: number) =>
      JSON.parse((request.mock.calls[index][1] as { value: string }).value)
        .id as string
    update(undefined, 3, commandId(1), false)
    expect(await screen.findByText(/Recheck failed/)).toBeInTheDocument()
    expect(submit).toBeDisabled()
    await user.click(
      screen.getByRole('button', { name: 'Recheck task pricing' })
    )
    await waitFor(() => expect(request).toHaveBeenCalledTimes(3))
    update(undefined, 3, commandId(2))
    expect(
      await screen.findByText(/Current plugin version: 1.0.0/)
    ).toBeInTheDocument()
    await user.click(
      await screen.findByRole('button', {
        name: 'Load latest details for review',
      })
    )
    expect(screen.getByLabelText('Version')).toHaveValue('1.0.0')
    expect(reference).toHaveValue('case-7')
    expect(
      screen.getByRole('switch', { name: 'Allow automatic channel binding' })
    ).not.toBeChecked()
    await waitFor(() => expect(submit).toBeEnabled())
    expect(
      request.mock.calls.filter(
        ([url]) => url === '/api/option/price_sync/task_policy'
      )
    ).toHaveLength(1)
  })

  it('reads back a lost save response and never submits the proof twice', async () => {
    mockReviewPost()
    const request = vi
      .spyOn(api, 'put')
      .mockImplementationOnce(async (_url, data) => {
        vi.mocked(api.get).mockResolvedValueOnce({
          data: { success: true, data: [{ ...(data as object), revision: 1 }] },
        })
        throw new Error('response timeout')
      })
    const { user, reference } = await openApprovalDraft()
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await user.type(
      await screen.findByLabelText('Password', { selector: 'input' }),
      'example-password'
    )
    await user.click(screen.getByRole('button', { name: 'Verify' }))
    await waitFor(() => expect(reference).not.toBeInTheDocument())
    const writes = request.mock.calls.filter(
      ([url]) => url === '/api/option/price_sync/task_policy'
    )
    expect(writes).toHaveLength(1)
    expect(request.mock.calls[1]?.[2]?.headers ?? {}).not.toHaveProperty(
      'X-Security-Proof'
    )
    expect(
      JSON.parse((request.mock.calls[1][1] as { value: string }).value).action
    ).toBe('recheck_task')
  })

  it('keeps the draft if the server cannot confirm the timed-out save', async () => {
    mockReviewPost()
    const request = vi
      .spyOn(api, 'put')
      .mockRejectedValueOnce(new Error('timeout'))
      .mockResolvedValue({ data: { success: true, data: {} } })
    const { user, reference } = await openApprovalDraft()
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await user.type(
      await screen.findByLabelText('Password', { selector: 'input' }),
      'example-password'
    )
    await user.click(screen.getByRole('button', { name: 'Verify' }))
    expect(
      await screen.findByText(/Save could not be confirmed/)
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
    expect(reference).toHaveValue('case-7')
    expect(
      request.mock.calls.filter(
        ([url]) => url === '/api/option/price_sync/task_policy'
      )
    ).toHaveLength(1)
  })

  it('explains conflicts, rechecks once and requires a new review and proof', async () => {
    const post = mockReviewPost()

    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValueOnce({
        data: {
          success: false,
          code: 'TASK_RULE_CHANGED',
          message: 'TASK_RULE_CHANGED',
        },
      })
      .mockResolvedValue({ data: { success: true, data: { revision: 1 } } })
    const { user, reference, update } = await openApprovalDraft()
    await user.click(
      screen.getByRole('switch', { name: 'Allow automatic channel binding' })
    )
    const submit = screen.getByRole('button', { name: 'Continue' })
    await user.click(submit)
    await user.type(
      await screen.findByLabelText('Password', { selector: 'input' }),
      'example-password'
    )
    await user.click(screen.getByRole('button', { name: 'Verify' }))
    await waitFor(() => expect(request).toHaveBeenCalledTimes(2))
    expect(screen.getByText(/Check the latest formula/)).toBeInTheDocument()
    expect(screen.queryByText('TASK_RULE_CHANGED')).not.toBeInTheDocument()
    const cmd = JSON.parse(
      (request.mock.calls[1][1] as { value: string }).value
    )
    expect(cmd.action).toBe('recheck_task')
    expect(request.mock.calls[1][2]?.headers ?? {}).not.toHaveProperty(
      'X-Security-Proof'
    )
    expect(submit).toBeDisabled()
    update('1111111111111111', 3, cmd.id)
    expect(reference).toHaveValue('case-7')
    expect(submit).toBeDisabled()
    await user.click(
      await screen.findByRole('button', {
        name: 'Load latest details for review',
      })
    )
    expect(screen.getByLabelText('Settlement test reference')).toHaveValue(
      'case-7'
    )
    expect(
      screen.getByRole('switch', { name: 'Allow automatic channel binding' })
    ).not.toBeChecked()
    await waitFor(() => expect(submit).toBeEnabled())
    await user.click(submit)
    expect(
      await screen.findByLabelText('Password', { selector: 'input' })
    ).toHaveValue('')
    expect(request).toHaveBeenCalledTimes(2)
    expect(
      post.mock.calls.filter(([url]) => url === '/api/verify')
    ).toHaveLength(1)
  })

  it.each([true, false])(
    'handles batch updates without reusing changed prices (price changed %s)',
    async (priceChanged) => {
      if (!REPORT) throw new Error('Missing fixture')
      const client = new QueryClient({
        defaultOptions: { queries: { retry: false } },
      })
      const user = userEvent.setup()
      const request = vi.spyOn(api, 'put')
      const checked = Math.floor(Date.now() / 1000) - 10
      const show = (batch: string, version: string) => {
        const rows = ['first', 'second'].map((model) => ({
          upstream_id: 'main',
          model,
          group: 'demo',
          channel_id: 3,
          state: 'approval_required',
          plugin: 'example',
          plugin_version: '1.0.0',
          protocols: ['openai_video'],
          sha256: 'b'.repeat(64),
          contracts: { '': 'c'.repeat(64) },
          price_current: true,
          review: {
            input: { channel_id: 3, rules: [{ branch: '' }] },
            price_hash: (priceChanged && model === 'first' && version === 'v2'
              ? 'e'
              : 'a'
            ).repeat(64),
            version,
          },
        }))
        if (!REPORT) throw new Error('Missing fixture')
        return (
          <QueryClientProvider client={client}>
            <PriceSyncFixture
              settings={SYNCED}
              report={{
                ...REPORT,
                task_pricing: {
                  checked_at: checked,
                  batch,
                  total: rows.length,
                  rows,
                },
              }}
            />
          </QueryClientProvider>
        )
      }
      const view = render(show('aaaaaaaaaaaaaaaa', 'v1'))
      await user.click(
        await screen.findByRole('checkbox', { name: 'Select first' })
      )
      await user.click(screen.getByRole('checkbox', { name: 'Select second' }))
      await user.click(screen.getByRole('button', { name: /Batch approval/ }))
      for (const name of ['first', 'second']) {
        await user.type(
          screen.getByRole('textbox', {
            name: `Settlement test reference ${name}`,
          }),
          `test-${name}`
        )
      }
      const firstRef = screen.getByRole('textbox', {
        name: 'Settlement test reference first',
      })
      await user.clear(firstRef)
      await user.paste('x'.repeat(129))
      expect(firstRef).toHaveValue('x'.repeat(129))
      expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
      await user.clear(firstRef)
      await user.type(firstRef, 'test-first')
      view.rerender(show('bbbbbbbbbbbbbbbb', 'v2'))
      if (priceChanged) {
        expect(
          await screen.findByText(/changed for first\./)
        ).toBeInTheDocument()
        expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
        expect(
          screen.queryByRole('button', {
            name: 'Load latest details for review',
          })
        ).not.toBeInTheDocument()
        expect(firstRef).toHaveValue('test-first')
        expect(request).not.toHaveBeenCalled()
        return
      }
      expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
      await user.click(
        await screen.findByRole('button', {
          name: 'Load latest details for review',
        })
      )
      for (const name of ['first', 'second']) {
        expect(
          screen.getByRole('textbox', {
            name: `Settlement test reference ${name}`,
          })
        ).toHaveValue(`test-${name}`)
      }
      expect(screen.getByRole('button', { name: 'Continue' })).toBeEnabled()
      expect(request).not.toHaveBeenCalled()
    }
  )

  it('limits selection to compatible routes and requires evidence for every model', async () => {
    if (!REPORT) throw new Error('Missing fixture')
    const rows = ['first', 'second', 'other', 'excluded'].map(
      (model, index) => ({
        upstream_id: 'main',
        model,
        group: index > 1 ? model : 'demo',
        channel_id: [3, 3, 4, 0][index],
        state: 'approval_required',
        plugin: 'example',
        plugin_version: '1.0.0',
        protocols: ['openai_video'],
        sha256: 'b'.repeat(64),
        contracts: { '': 'c'.repeat(64) },
        price_current: true,
        inspect_only: index === 3,
        listed: index === 0,
        review: {
          input: { channel_id: [3, 3, 4, 0][index], rules: [{ branch: '' }] },
          price_hash: 'd'.repeat(64),
          version: 'v1',
        },
      })
    )
    const request = vi.spyOn(api, 'put')
    const user = renderPriceSync(SYNCED, {
      ...REPORT,
      task_pricing: {
        checked_at: Math.floor(Date.now() / 1000),
        batch: '0123456789abcdef',
        total: 4,
        rows,
      },
    })

    await user.click(
      await screen.findByRole('checkbox', { name: 'Select first' })
    )
    expect(
      screen.queryByRole('checkbox', { name: 'Select excluded' })
    ).not.toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: 'Approve' })).toHaveLength(3)
    expect(
      screen.getByRole('checkbox', { name: 'Select other' })
    ).toHaveAttribute('aria-disabled', 'true')
    expect(
      screen.getByRole('button', { name: /Batch approval/ })
    ).toBeDisabled()
    await user.click(screen.getByRole('checkbox', { name: 'Select second' }))
    await user.click(screen.getByRole('button', { name: /Batch approval/ }))
    const submit = await screen.findByRole('button', { name: 'Continue' })
    await user.type(
      screen.getByRole('textbox', { name: 'Settlement test reference first' }),
      'test-first'
    )
    expect(submit).toBeDisabled()
    await user.type(
      screen.getByRole('textbox', { name: 'Settlement test reference second' }),
      'test-second'
    )
    expect(submit).toBeEnabled()
    expect(request).not.toHaveBeenCalled()
  })

  it('distinguishes current prices from channel listings and review status', async () => {
    if (!REPORT) throw new Error('Missing fixture')
    const user = renderPriceSync(SYNCED, {
      ...REPORT,
      admission: [
        {
          ...REPORT.admission[0],
          group: 'media',
          state: 'synced',
          reason: null,
          models: 4,
          priceable: 3,
          listed: 1,
          awaiting_approval: 3,
          needs_adaptation: 1,
        },
        { ...REPORT.admission[0], group: 'future', models: 0, reason: 'empty' },
        {
          ...REPORT.admission[0],
          group: 'archived',
          state: 'excluded',
          reason: null,
          models: 7,
        },
      ],
    })
    await user.click(screen.getByRole('tab', { name: 'Groups and channels' }))
    expect(screen.getByText('3 of 4 can be priced')).toBeInTheDocument()
    expect(screen.getByText('1 listed on channel')).toBeInTheDocument()
    expect(screen.getByText('Approval required · 3')).toBeInTheDocument()
    expect(screen.getByText('Needs adaptation · 1')).toBeInTheDocument()
    expect(screen.getByText('Waiting for upstream models')).toBeInTheDocument()
    expect(screen.queryByText('0 of 7 can be priced')).not.toBeInTheDocument()
  })

  it('shows an alert in words', async () => {
    await renderPriceSync().click(
      screen.getByRole('tab', { name: 'Run history' })
    )

    expect(
      screen.getByText(
        'The special ratio 0.04 of user group vip in group GPT-Plus is below the upstream cost of 0.05',
        { exact: false }
      )
    ).toBeInTheDocument()
  })

  it('says why an upstream group is not resold', async () => {
    await renderPriceSync().click(
      screen.getByRole('tab', { name: 'Groups and channels' })
    )

    expect(
      screen.getByText('Not resold: no model can be priced here')
    ).toBeInTheDocument()
  })

  it('sends a check request and waits for the service to answer it', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderPriceSync()

    await user.click(screen.getByRole('tab', { name: 'Run history' }))
    await user.click(screen.getByRole('button', { name: 'Run full sync' }))
    expect(request).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Continue' }))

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

  it('reads a report of the service from before this version without inventing counts', async () => {
    const old = parsePriceSyncReport(
      JSON.stringify({
        version: 1,
        upstreams: [{ url: 'https://upstream.example', ok: true }],
        removals: [{ id: 'r', channel_id: 3, total: 2 }],
      })
    )
    await renderPriceSync(SYNCED, old).click(
      screen.getByRole('tab', { name: 'Groups and channels' })
    )

    expect(screen.getByText('- groups, - models')).toBeInTheDocument()
  })

  it('displays a valid empty upstream differently from an invalid response', async () => {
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
    await renderPriceSync(SYNCED, report).click(
      screen.getByRole('tab', { name: 'Groups and channels' })
    )
    expect(screen.getAllByText('0 groups, 0 models').length).toBeGreaterThan(0)
    expect(screen.getByText('Invalid upstream response')).toBeInTheDocument()
  })

  it('keeps Apply now unavailable while changes are turned off', async () => {
    await renderPriceSync({ ...SYNCED, enabled: false }).click(
      screen.getByRole('tab', { name: 'Run history' })
    )

    expect(screen.getByRole('button', { name: 'Apply now' })).toBeDisabled()
  })
})

describe('Pricing workspace', () => {
  it('sends a read-only preview and never a full check', async () => {
    if (!REPORT) throw new Error('fixture')
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderPriceSync(SYNCED, { ...REPORT, preview_supported: true })
    await user.click(screen.getByRole('button', { name: 'Preview sync' }))
    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
    expect(sentCommand(request)).toMatchObject({
      action: 'recheck_task',
      preview: true,
    })
  })
  it('keeps incomplete results read-only and filters a group from its count', async () => {
    if (!REPORT) throw new Error('fixture')
    const user = renderPriceSync(SYNCED, {
      ...REPORT,
      task_pricing: {
        total: 10,
        checked_at: 1,
        rows: [
          {
            model: 'demo-a',
            group: 'video',
            upstream_id: 'main',
            channel_id: 3,
            state: 'protocol_mismatch',
          },
          {
            model: 'demo-b',
            upstream_id: 'main',
            group: 'other',
            channel_id: 4,
            state: 'plugin_missing',
          },
        ],
      },
      admission: [
        {
          ...REPORT.admission[0],
          group: 'video',
          upstream_id: 'main',
          needs_adaptation: 1,
        },
      ],
    })
    expect(screen.getByText(/Some results are omitted/)).toBeInTheDocument()
    await user.click(screen.getByRole('tab', { name: 'Groups and channels' }))
    await user.click(
      screen.getByRole('button', { name: /Needs adaptation.*1/ })
    )
    expect(screen.getByText('demo-a')).toBeInTheDocument()
    expect(screen.queryByText('demo-b')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Check protocol' }))
    expect(
      screen.queryByRole('button', { name: 'Continue' })
    ).not.toBeInTheDocument()
  })
})

describe('Pricing workspace safeguards', () => {
  it('keeps edits on cancel and restores saved settings on discard', async () => {
    const user = renderPriceSync()
    const settings = screen.getByRole('tab', { name: 'Sync settings' })
    await user.click(settings)
    const field = screen.getByLabelText('Upstream read interval (seconds)')
    await user.clear(field)
    await user.type(field, '900')
    await user.click(screen.getByRole('tab', { name: 'Run history' }))
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(field).toHaveValue(900)
    await user.click(screen.getByRole('tab', { name: 'Run history' }))
    await user.click(screen.getByRole('button', { name: 'Discard changes' }))
    await user.click(settings)
    expect(
      screen.getByLabelText('Upstream read interval (seconds)')
    ).toHaveValue(SYNCED.upstream_seconds)
  })
  it('offers suggestions for incompatible protocols without any write action', async () => {
    if (!REPORT) throw new Error('fixture')
    const request = vi.spyOn(api, 'put')
    const user = renderPriceSync(SYNCED, {
      ...REPORT,
      task_pricing: {
        total: 1,
        checked_at: 1,
        rows: [
          {
            model: 'demo',
            state: 'protocol_mismatch',
            upstream_id: 'main',
            group: 'test',
            channel_id: 3,
          },
        ],
      },
    })
    await user.click(screen.getByRole('tab', { name: 'Automatic approval' }))
    expect(screen.getByText(/Verify the channel type/)).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Approve' })
    ).not.toBeInTheDocument()
    expect(request).not.toHaveBeenCalled()
  })
  it('disables approval when the saved configuration has changed since the batch', () => {
    const report = parsePriceSyncReport(
      JSON.stringify({
        task_pricing: {
          config_revision: 'old',
          batch: 'abc',
          checked_at: 123,
          total: 0,
          rows: [],
        },
      }),
      'current'
    )
    expect(report?.task_pricing?.stale).toBe(true)
  })
  it('displays the preview separately from the diagnostic snapshot', () => {
    if (!REPORT) throw new Error('fixture')
    renderPriceSync(SYNCED, {
      ...REPORT,
      last_command: {
        id: 'demo',
        action: 'recheck_task',
        ok: true,
        done_at: 100,
        preview: {
          total: 1,
          counts: { delete: 1 },
          changes: [{ kind: 'delete', target: 'demo', detail: '#1' }],
        },
      },
    })
    expect(
      screen.getByText('Remove group and channel · demo · #1')
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Apply now' })
    ).not.toBeInTheDocument()
  })
})

describe('Task pricing snapshots', () => {
  const firstPage = Array.from({ length: 100 }, (_, i) => ({
    model: `sample-${i}`,
  }))
  const lastPage = [{ model: 'sample-100' }]
  function page(rows: { model: string }[], batch = 'demo', total = 101) {
    return { data: { success: true, data: { batch, total, rows } } }
  }

  it('reads every row of a multi-page snapshot in order', async () => {
    const get = vi
      .mocked(api.get)
      .mockResolvedValueOnce(page(firstPage))
      .mockResolvedValueOnce(page(lastPage))
    const signal = new AbortController().signal
    expect(await getTaskRows('demo', 101, signal)).toEqual([
      ...firstPage,
      ...lastPage,
    ])
    expect(get.mock.calls.map(([, config]) => config?.params)).toEqual([
      { batch: 'demo', offset: 0 },
      { batch: 'demo', offset: 100 },
    ])
  })

  it.each([
    ['another batch', page(lastPage, 'newer')],
    ['changed row count', page(lastPage, 'demo', 102)],
    ['missing tail', page([])],
    ['unexpected extra rows', page([...lastPage, ...lastPage])],
  ] as const)('rejects a partial snapshot with %s', async (_, tail) => {
    vi.mocked(api.get)
      .mockResolvedValueOnce(page(firstPage))
      .mockResolvedValueOnce(tail)
    await expect(
      getTaskRows('demo', 101, new AbortController().signal)
    ).rejects.toThrow('TASK_SNAPSHOT_UNAVAILABLE')
  })
})
