import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, it, expect, vi } from 'vitest'

import { api } from '@/lib/api'

import type { TaskPriceRow } from '../lib/upstream-price-sync'
import { TaskPricePanel } from '../task-price-panel'

afterEach(() => vi.restoreAllMocks())

function task(
  model: string,
  overrides: Partial<TaskPriceRow> = {}
): TaskPriceRow {
  return {
    model,
    upstream_id: 'demo',
    group: 'video',
    channel_id: 7,
    state: 'approval_required',
    plugin: 'video-driver',
    billing_kinds: ['usage'],
    plugin_version: '1.0.0',
    protocols: ['video'],
    sha256: 'b'.repeat(64),
    contracts: { '': 'a'.repeat(64) },
    price_current: true,
    review: {
      input: { channel_id: 7, rules: [{ branch: '' }] },
      version: 'v1',
      price_hash: 'c'.repeat(64),
    },
    ...overrides,
  }
}
async function show(rows: TaskPriceRow[]) {
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
  const user = userEvent.setup()
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <TaskPricePanel source='demo' rows={rows} />
    </QueryClientProvider>
  )
  await user.click(screen.getByRole('button', { name: /^All \(/ }))
  return user
}
async function select(
  user: ReturnType<typeof userEvent.setup>,
  name: string,
  value: string
) {
  await user.click(screen.getByRole('combobox', { name }))
  const options = await screen.findByRole('listbox')
  await user.click(within(options).getByRole('option', { name: value }))
}
describe('task price comparison', () => {
  it('combines the three filters, includes mixed branches and drops hidden approvals', async () => {
    const user = await show([
      task('clip'),
      task('fixed', { billing_kinds: ['per_call'] }),
      task('mixed', {
        billing_kinds: ['multiple', 'usage', 'per_call'],
        state: 'branch_ambiguous',
      }),
      task('elsewhere', { channel_id: 9, group: 'other' }),
      task('alternate', { plugin: 'other-driver' }),
      task('excluded', {
        plugin: undefined,
        channel_id: 0,
        inspect_only: true,
        billing_kinds: undefined,
      }),
    ])
    await user.click(
      await screen.findByRole('checkbox', { name: 'Select clip' })
    )
    expect(
      screen.getByRole('button', { name: /Batch approval/ })
    ).toBeInTheDocument()
    await select(user, 'Channel', '#7 · video')
    expect(screen.queryByText('elsewhere')).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /Batch approval/ })
    ).toBeDisabled()
    await select(user, 'Plugin', 'video-driver')
    expect(screen.queryByText('alternate')).not.toBeInTheDocument()
    await select(user, 'Task billing type', 'Per request')
    expect(screen.queryByText('clip')).not.toBeInTheDocument()
    expect(screen.getByText('fixed')).toBeInTheDocument()
    expect(screen.getByText('mixed')).toBeInTheDocument()
    await select(user, 'Task billing type', 'Multiple pricing branches')
    expect(screen.queryByText('fixed')).not.toBeInTheDocument()
    expect(screen.getByText('mixed')).toBeInTheDocument()
    await select(user, 'Plugin', 'No matching plugin')
    expect(screen.getByText('No results')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Clear filters' }))
    expect(screen.getByText('elsewhere')).toBeInTheDocument()
    await select(user, 'Task billing type', 'Unknown')
    expect(screen.getByText('excluded')).toBeInTheDocument()
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
  })
  it('requests only the selected identity and renders complete literal expressions without approving anything', async () => {
    const expr = 'tier("a", u("seconds") * 0.02)'
    const second = 'tier("<img src=x>", u("seconds") * 0.04)'
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          upstream: [
            { branch: 'standard', expr },
            { branch: 'fast', expr: second },
          ],
          upstream_ratio: 0.00015,
          local_ratio: 1.3,
          local_expr: expr,
          plugin: 'video-driver',
          override: true,
          state: 'branch_ambiguous',
        },
      },
    })
    const put = vi.spyOn(api, 'put')
    const user = await show([task('clip')])
    expect(post).not.toHaveBeenCalled()
    const button = screen.getByRole('button', {
      name: 'Compare formulas · clip',
    })
    button.focus()
    await user.keyboard('{Enter}')
    expect(await screen.findByText(second)).toBeInTheDocument()
    expect(screen.getAllByText(expr)).toHaveLength(2)
    expect(screen.getByText('Identical formula text')).toBeInTheDocument()
    expect(screen.getByText('Different formula text')).toBeInTheDocument()
    expect(screen.getByText(/Plugin override/)).toBeInTheDocument()
    expect(screen.getByText(/0\.00015/)).toBeInTheDocument()
    expect(screen.queryByRole('img')).not.toBeInTheDocument()
    expect(post).toHaveBeenCalledWith(
      '/api/option/price_sync/task_compare',
      { model: 'clip', upstream_id: 'demo', channel_id: 7, group: 'video' },
      expect.objectContaining({ signal: expect.anything() })
    )
    expect(button).toHaveAttribute('aria-expanded', 'true')
    await user.click(button)
    expect(screen.queryByText(second)).not.toBeInTheDocument()
    expect(put).not.toHaveBeenCalled()
  })
  it('allows diagnostics without a channel, offers retry and hides a stale price on refresh failure', async () => {
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValueOnce({ data: { success: false } })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            upstream: [{ branch: '', expr: 'tier("flat", 2)' }],
            upstream_ratio: 1,
            local_expr: 'tier("flat", 3)',
            state: 'plugin_missing',
            override: false,
          },
        },
      })
      .mockRejectedValueOnce(new Error('offline'))
    const user = await show([
      task('excluded', { channel_id: 0, inspect_only: true }),
    ])
    await user.click(
      screen.getByRole('button', { name: 'Compare formulas · excluded' })
    )
    await user.click(await screen.findByRole('button', { name: 'Retry' }))
    expect(await screen.findByText(/Model default/)).toBeInTheDocument()
    expect(screen.getByText('tier("flat", 3)')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Refresh' }))
    await waitFor(() => expect(screen.getByRole('alert')).toBeInTheDocument())
    expect(screen.queryByText('tier("flat", 3)')).not.toBeInTheDocument()
    expect(post).toHaveBeenCalledTimes(3)
    expect(
      screen.queryByRole('button', { name: 'Review' })
    ).not.toBeInTheDocument()
  })
})

describe('Task pricing queue', () => {
  it('counts each model once, paginates, and clears approvals when searching', async () => {
    const user = await show([
      ...Array.from({ length: 19 }, (_, index) =>
        task(`clip-${index}`, { listed: index < 5 })
      ),
      ...['protocol_mismatch', 'branch_ambiguous', 'plugin_missing'].map(
        (state) => task(state, { state, review: undefined })
      ),
      ...['a', 'b', 'c'].map((key) =>
        task(`archive-${key}`, { inspect_only: true })
      ),
    ])
    const button = (name: string) => screen.getByRole('button', { name })
    expect(button('All (25)')).toHaveAttribute('aria-pressed', 'true')
    expect(button('Approval required (19)')).toBeInTheDocument()
    expect(button('Needs adaptation (3)')).toBeInTheDocument()
    expect(button('Managed (0)')).toBeInTheDocument()
    await user.click(button('Diagnostics only (3)'))
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Approve' })
    ).not.toBeInTheDocument()
    await user.click(button('Approval required (19)'))
    await user.click(
      await screen.findByRole('checkbox', { name: 'Select clip-0' })
    )
    await user.click(button('Go to next page'))
    await user.click(screen.getByRole('checkbox', { name: 'Select clip-18' }))
    expect(button('Batch approval (2/20)')).toBeEnabled()
    await user.type(screen.getByRole('searchbox'), 'clip-17')
    expect(screen.getByText('clip-17')).toBeInTheDocument()
    expect(button('Batch approval (0/20)')).toBeDisabled()
  })
  it('requires two models and stops at twenty across pages', async () => {
    const user = await show(
      Array.from({ length: 21 }, (_, i) => task(`item-${i}`, {}))
    )
    const button = (name: string) => screen.getByRole('button', { name })
    for (let i = 0; i < 20; i++) {
      if (i === 10) await user.click(button('Go to next page'))
      await user.click(
        await screen.findByRole('checkbox', { name: `Select item-${i}` })
      )
      if (i === 0) expect(button('Batch approval (1/20)')).toBeDisabled()
      if (i === 1) expect(button('Batch approval (2/20)')).toBeEnabled()
    }
    await user.click(button('Go to next page'))
    expect(button('Batch approval (20/20)')).toBeEnabled()
    const extra = screen.getByRole('checkbox', { name: 'Select item-20' })
    expect(extra).toHaveAttribute('aria-disabled', 'true')
    await user.click(extra)
    expect(extra).not.toBeChecked()
    expect(button('Batch approval (20/20)')).toBeEnabled()
  }, 15000)

  it('keeps model selection scoped to its upstream, even with identical names', async () => {
    const other = task('same', { upstream_id: 'other' })
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: [] },
    })
    const user = userEvent.setup()
    render(
      <QueryClientProvider client={new QueryClient()}>
        <TaskPricePanel source='' rows={[task('same'), other]} />
      </QueryClientProvider>
    )
    const checks = await screen.findAllByRole('checkbox')
    expect(checks).toHaveLength(2)
    await user.click(checks[0])
    expect(checks[1]).toHaveAttribute('aria-disabled', 'true')
  })
})
