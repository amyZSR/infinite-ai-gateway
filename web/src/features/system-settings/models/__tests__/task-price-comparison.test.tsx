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
  await user.click(screen.getByRole('button', { name: 'Task pricing' }))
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
      screen.getByRole('button', { name: /Review selected changes/ })
    ).toBeInTheDocument()
    await select(user, 'Channel', '#7 · video')
    expect(screen.queryByText('elsewhere')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /Review selected changes/ })
    ).not.toBeInTheDocument()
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
