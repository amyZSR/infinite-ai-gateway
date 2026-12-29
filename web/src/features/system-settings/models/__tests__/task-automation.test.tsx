import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { TaskAutomation } from '../task-automation'
import { TaskFormulaComparison } from '../task-price-comparison'

const verify = vi.hoisted(() => vi.fn())
vi.mock('@/features/auth/secure-verification', () => ({
  useSecureVerification: () => ({
    requestVerification: verify,
    dialogProps: {},
  }),
  SecureVerificationDialog: () => null,
}))

const row = {
  upstream_id: 'example',
  channel_id: 12,
  group: 'demo',
  model: 'example-video',
  state: 'approval_required',
}
const grant = {
  ...row,
  scope: 'example',
  revision: 0,
  plugin: 'example',
  status: 'active',
  decision: 'no_evidence',
  expires: 2000000000,
  max_change: 0,
}
const response = (data: unknown) => ({ data: { success: true, data } })
async function open(locked = false, listed = false) {
  const user = userEvent.setup()
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  vi.spyOn(api, 'get').mockResolvedValue(
    response({ grants: locked ? [{ ...grant, revision: 2 }] : [], events: [] })
  )
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue(
      response({ grant, reason: 'no_evidence', stamp: 'simulation' })
    )
  const put = vi.spyOn(api, 'put').mockResolvedValue(response({ revision: 1 }))
  render(
    <QueryClientProvider client={client}>
      <TaskAutomation
        rows={[
          { ...row, listed },
          { ...row, model: 'excluded', inspect_only: true },
        ]}
        readOnly={locked}
        snapshot={{
          follow_version: 1,
          batch: 'example',
          checked_at: 123,
          total: 2,
          rows: [],
        }}
      />
    </QueryClientProvider>
  )
  await user.click(
    screen.getByRole('button', { name: 'Manage authorizations' })
  )
  return { user, post, put }
}

afterEach(() => {
  vi.restoreAllMocks()
  verify.mockReset()
})

it('starts closed, excludes diagnostic rows and invalidates the simulation on any permission change', async () => {
  const { user, post, put } = await open()
  expect(screen.queryByText(/excluded/)).toBeNull()
  expect(post).not.toHaveBeenCalled()
  for (const toggle of screen.getAllByRole('switch')) {
    expect(toggle).not.toBeChecked()
  }
  await user.selectOptions(
    screen.getByRole('combobox'),
    screen.getByRole('option', { name: /example-video/ })
  )
  await user.click(screen.getByRole('button', { name: 'Simulate' }))
  expect(post.mock.calls[0]?.[1]).toMatchObject({
    action: 'simulate',
    install: false,
    bind: false,
    first_sale: false,
    restore: false,
    max_change: 0,
  })
  expect(await screen.findByText(/Awaiting verified/)).toBeVisible()
  expect(put).not.toHaveBeenCalled()
  await user.click(screen.getByRole('switch', { name: 'First listing' }))
  expect(
    screen.queryByRole('button', { name: 'Authorize this model' })
  ).toBeNull()
  await user.click(screen.getByRole('switch', { name: 'Restore sale' }))
  expect(
    screen.getByRole('switch', { name: 'First listing' })
  ).not.toBeChecked()
  await user.click(screen.getByRole('button', { name: 'Simulate' }))
  verify.mockResolvedValue({ proof_token: 'example' })
  await user.click(
    await screen.findByRole('button', { name: 'Authorize this model' })
  )
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  expect(verify).toHaveBeenCalledWith({
    scope: 'price_sync.task.grant',
    context: { action: 'activate', target: 'simulation', revision: 0 },
  })
  expect(put.mock.calls[0]?.[1]).toMatchObject({
    stamp: 'simulation',
    action: 'activate',
    restore: true,
    first_sale: false,
  })
  expect(put.mock.calls[0]?.[2]).toMatchObject({
    headers: { 'X-Security-Proof': 'example' },
  })
})

it('allows stopping a grant on a stale page and respects cancelled verification', async () => {
  const { user, post, put } = await open(true)
  expect(screen.getByRole('button', { name: 'Simulate' })).toBeDisabled()
  verify
    .mockResolvedValueOnce(null)
    .mockResolvedValueOnce({ proof_token: 'example' })
  await user.click(await screen.findByRole('button', { name: 'Pause' }))
  expect(put).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Revoke' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  expect(put.mock.calls[0]?.[1]).toEqual({
    action: 'revoke',
    scope: 'example',
    revision: 2,
  })
  expect(post).not.toHaveBeenCalled()
})

it('requires a second simulation pinned to the installed digest before authorization', async () => {
  const { user, post, put } = await open()
  const sha256 = 'a'.repeat(64)
  const installed = {
    ...grant,
    source: 'installed',
    sha256,
    plugin_version: '1.0.0',
  }
  post.mockResolvedValueOnce(
    response({
      grant: installed,
      reason: 'installed_review',
      listed: true,
      bound: true,
    })
  )
  await user.selectOptions(
    screen.getByRole('combobox'),
    screen.getByRole('option', { name: /example-video/ })
  )
  await user.click(screen.getByRole('button', { name: 'Simulate' }))
  expect(post.mock.calls[0]?.[1]).not.toHaveProperty('trust_installed')
  expect(await screen.findByText(`SHA256 ${sha256}`)).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Authorize this model' })
  ).toBeNull()
  await user.click(
    screen.getByRole('button', { name: 'Simulate with this installed version' })
  )
  expect(post.mock.calls[1]?.[1]).toMatchObject({
    trust_installed: sha256,
    action: 'simulate',
    bind: false,
    install: false,
  })
  expect(put).not.toHaveBeenCalled()
  expect(verify).not.toHaveBeenCalled()
  expect(
    await screen.findByRole('button', { name: 'Authorize this model' })
  ).toBeVisible()
})

it('limits continuous pricing to an existing listing and clears an old preview when a permission changes', async () => {
  const { user, post, put } = await open(false, true)
  await user.selectOptions(
    screen.getByRole('combobox'),
    screen.getByRole('option', { name: /example-video/ })
  )
  expect(screen.queryByRole('switch', { name: 'First listing' })).toBeNull()
  expect(screen.getByText(/0% blocks/)).toBeVisible()
  await user.click(screen.getByRole('switch', { name: 'Until revoked' }))
  await user.click(screen.getByRole('button', { name: 'Simulate' }))
  expect(
    await screen.findByRole('button', { name: 'Authorize this model' })
  ).toBeVisible()
  await user.click(
    screen.getByRole('switch', { name: 'Follow group ratio changes' })
  )
  expect(
    screen.queryByRole('button', { name: 'Authorize this model' })
  ).toBeNull()
  await user.click(screen.getByRole('button', { name: 'Simulate' }))
  expect(post.mock.calls.at(-1)?.[1]).toMatchObject({
    until_revoked: true,
    follow_ratio: true,
    expires: 0,
    install: false,
    bind: false,
    first_sale: false,
    restore: false,
  })
  expect(put).not.toHaveBeenCalled()
})
it('shows a settlement conflict after simulation without reusing the proof', async () => {
  const { user, put } = await open(false, true)
  await user.selectOptions(
    screen.getByRole('combobox'),
    screen.getByRole('option', { name: /example-video/ })
  )
  await user.click(screen.getByRole('button', { name: 'Simulate' }))
  verify.mockResolvedValue({ proof_token: 'example' })
  put.mockResolvedValueOnce({
    data: { success: false, code: 'TASK_GRANT_SETTLEMENT_MISMATCH' },
  })
  await user.click(
    await screen.findByRole('button', { name: 'Authorize this model' })
  )
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Settlement mismatch. Review manually.'
  )
  expect(put).toHaveBeenCalledTimes(1)
  expect(
    screen.queryByRole('button', { name: 'Authorize this model' })
  ).toBeNull()
})

it('quotes a tier using only the selected model and usage, and drops the quote on edit', async () => {
  const user = userEvent.setup()
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const data = {
    key: {
      upstream_id: 'example',
      channel_id: 12,
      group: 'demo',
      model: row.model,
    },
    fields: {
      resolution: { type: 'enum', enum: ['720P', '1080P'] },
      seconds: { type: 'number', unit: 'second' },
    },
    state: 'approval_required',
    upstream_ratio: 1,
    local_ratio: 1.3,
    target_ratio: 1.3,
    local_expr: 'sample',
    upstream: [{ branch: '', expr: 'sample' }],
  }
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce(response(data))
    .mockResolvedValueOnce(
      response({
        ...data,
        example: {
          tier: '720P',
          base: 3,
          upstream: 3,
          current: 3.9,
          projected: 3.9,
        },
      })
    )
  render(
    <QueryClientProvider client={client}>
      <TaskFormulaComparison row={row} />
    </QueryClientProvider>
  )
  const calculate = await screen.findByRole('button', { name: 'Calculate' })
  expect(calculate).toBeDisabled()
  await user.selectOptions(screen.getByRole('combobox'), '720P')
  await user.type(screen.getByRole('spinbutton'), '5')
  await user.click(calculate)
  expect(await screen.findByText('Projected price')).toBeVisible()
  expect(post.mock.calls[1]?.[1]).toEqual({
    ...data.key,
    usage: { resolution: '720P', seconds: 5 },
  })
  await user.clear(screen.getByRole('spinbutton'))
  expect(screen.queryByText('Projected price')).toBeNull()
})
