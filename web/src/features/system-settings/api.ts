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
import { api, type ApiRequestConfig } from '@/lib/api'
import {
  AuthOperationError,
  authRequestOptions,
  authResult,
} from '@/lib/secure-verification'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  PriceSyncCredentials,
  TaskPolicy,
  TaskPriceRow,
  PriceSyncCredentialsUpdate,
  packPriceSyncChannels,
  packPriceSyncUpstreams,
} from './models/lib/upstream-price-sync'
import type {
  ConfirmPaymentComplianceResponse,
  FetchUpstreamRatiosRequest,
  LogCleanupTask,
  SystemOptionsResponse,
  SystemTaskListResponse,
  SystemTaskFilters,
  SystemTaskResponse,
  UpdateOptionRequest,
  UpdateOptionResponse,
  UpdatePasskeyDomainsRequest,
  UpdatePasskeyDomainsResponse,
  UpstreamChannelsResponse,
  UpstreamRatiosResponse,
} from './types'

export async function getSystemOptions(config?: ApiRequestConfig) {
  const res = await api.get<SystemOptionsResponse>('/api/option/', config)
  return res.data
}

export async function updateSystemOption(request: UpdateOptionRequest) {
  const res = await api.put<UpdateOptionResponse>('/api/option/', request)
  return res.data
}

type PriceSyncCredentialsResponse = {
  success: boolean
  message?: string
  data?: PriceSyncCredentials
}

// The price sync service's credentials: the console sends them and sees
// their last characters only.

export type TaskGrantOptions = {
  install: boolean
  bind: boolean
  first_sale: boolean
  restore: boolean
}
export type TaskGrant = TaskGrantOptions & {
  until_revoked?: boolean
  follow_ratio?: boolean
  scope: string
  upstream_id: string
  channel_id: number
  model: string
  group: string
  revision: number
  actor: number
  expires: number
  max_change: number
  status: string
  decision: string
  plugin: string
  plugin_version: string
  sha256: string
  source: string
  protocol: string
  branch: string
  evidence_id?: string
  initially_listed: boolean
  initially_bound: boolean
}
type GrantHistory = {
  grants: TaskGrant[]
  events: {
    id: number
    scope: string
    revision: number
    actor: number
    at: number
    result: string
    evidence_id?: string
  }[]
}
export type GrantSimulation = {
  grant: TaskGrant
  stamp?: string
  reason: string
  replay: boolean
  listed: boolean
  bound: boolean
  history: boolean
  price_changed: boolean
}
const grantPath = '/api/option/price_sync/task_grants'
export async function getTaskGrants() {
  const r = await api.get<{
    success: boolean
    message?: string
    data?: GrantHistory
  }>(grantPath)
  return requireServerSuccess(r.data).data ?? { grants: [], events: [] }
}
export async function previewTaskGrant(request: Record<string, unknown>) {
  const r = await api.post<{
    success: boolean
    message?: string
    data?: GrantSimulation
  }>(grantPath, request)
  return requireServerSuccess(r.data).data
}
export async function saveTaskGrant(
  request: Record<string, unknown>,
  proofToken: string
) {
  return authResult<{ revision: number }>(
    api.put(grantPath, request, {
      ...authRequestOptions,
      headers: { 'X-Security-Proof': proofToken },
      singleUseAuthorization: true,
    }),
    'Failed to update settings'
  )
}

export async function getTaskPolicies() {
  const res = await api.get<{
    success: boolean
    message?: string
    data?: TaskPolicy[]
  }>('/api/option/price_sync/task_policy')
  return requireServerSuccess(res.data).data ?? []
}

export async function getTaskRows(
  batch: string,
  total: number,
  signal: AbortSignal
) {
  const rows: TaskPriceRow[] = []
  while (rows.length < total) {
    const res = await api.get<{
      success: boolean
      message?: string
      data?: { batch: string; total: number; rows: TaskPriceRow[] }
    }>('/api/option/price_sync/task_rows', {
      params: { batch, offset: rows.length },
      signal,
    })
    const page = requireServerSuccess(res.data).data
    if (
      !page ||
      page.batch !== batch ||
      page.total !== total ||
      !Array.isArray(page.rows) ||
      !page.rows.length ||
      page.rows.length > 100 ||
      rows.length + page.rows.length > total
    ) {
      throw new Error('TASK_SNAPSHOT_UNAVAILABLE')
    }
    rows.push(...page.rows)
  }
  return rows
}

export type TaskPriceComparison = {
  key?: Pick<TaskPriceRow, 'upstream_id' | 'channel_id' | 'group' | 'model'>
  fields?: Record<string, { type: string; unit?: string; enum?: string[] }>
  target_ratio?: number
  example?: {
    tier: string
    base: number
    upstream: number
    current?: number
    projected: number
  }
  upstream: { branch: string; expr: string }[]
  upstream_ratio: number
  local_ratio?: number
  plugin?: string
  local_expr?: string
  override: boolean
  state: string
}

export async function compareTaskPrices(
  key: Pick<TaskPriceRow, 'upstream_id' | 'channel_id' | 'group' | 'model'>,
  signal: AbortSignal,
  usage?: Record<string, string | number>
) {
  const res = await api.post<{
    success: boolean
    message?: string
    data?: TaskPriceComparison
  }>('/api/option/price_sync/task_compare', usage ? { ...key, usage } : key, {
    signal,
  })
  return requireServerSuccess(res.data).data
}

export async function saveTaskPolicy(
  policy:
    | TaskPolicy
    | {
        items: (NonNullable<TaskPriceRow['review']> & { policy: TaskPolicy })[]
      },
  proofToken: string,
  snapshot: { batch?: string; checked_at?: number; channel_id?: number }
) {
  return authResult<{ revision?: number; approved?: number }>(
    api.put(
      '/api/option/price_sync/task_policy',
      { ...policy, ...snapshot },
      {
        ...authRequestOptions,
        headers: { 'X-Security-Proof': proofToken },
        singleUseAuthorization: true,
      }
    ),
    'Failed to update settings'
  )
}

export async function getPriceSyncCredentials() {
  const res = await api.get<PriceSyncCredentialsResponse>(
    '/api/option/price_sync/credentials'
  )
  return requireServerSuccess(res.data).data as PriceSyncCredentials
}

export async function updatePriceSyncCredentials(
  update: PriceSyncCredentialsUpdate
) {
  const res = await api.put<PriceSyncCredentialsResponse>(
    '/api/option/price_sync/credentials',
    update
  )
  return requireServerSuccess(res.data).data as PriceSyncCredentials
}

export async function updatePriceSyncUpstreams(
  expected: ReturnType<typeof packPriceSyncUpstreams>,
  upstreams: ReturnType<typeof packPriceSyncUpstreams>,
  upstreamTokens: Record<string, string>,
  settings?: {
    expected_channels?: ReturnType<typeof packPriceSyncChannels>
    channels?: ReturnType<typeof packPriceSyncChannels>
    default_markup?: number
    max_ratio?: number
  }
) {
  const res = await api.put<PriceSyncCredentialsResponse>(
    '/api/option/price_sync/upstreams',
    { expected, upstreams, upstream_tokens: upstreamTokens, ...settings }
  )
  return requireServerSuccess(res.data).data as PriceSyncCredentials
}

// generatePriceSyncToken replaces the service's access token. The new token
// goes to the service, never to the console.
export async function generatePriceSyncToken(
  proofToken: string,
  signal: AbortSignal
) {
  const status = await authResult<PriceSyncCredentials>(
    api.post(
      '/api/option/price_sync/token',
      {},
      {
        ...authRequestOptions,
        headers: { 'X-Security-Proof': proofToken },
        singleUseAuthorization: true,
        signal,
      }
    ),
    'Failed to generate token'
  )
  if (!status?.token) throw new AuthOperationError('Failed to generate token')
  return status
}

export async function updatePasskeyDomains(
  request: UpdatePasskeyDomainsRequest
) {
  const res = await api.put<UpdatePasskeyDomainsResponse>(
    '/api/option/passkey/domains',
    request,
    {
      validateStatus: (status) =>
        (status >= 200 && status < 300) || status === 409,
    }
  )
  return res.data
}

export async function confirmPaymentCompliance() {
  const res = await api.post<ConfirmPaymentComplianceResponse>(
    '/api/option/payment_compliance',
    { confirmed: true }
  )
  return res.data
}

export async function startLogCleanupTask(targetTimestamp: number) {
  const res = await api.post<SystemTaskResponse<LogCleanupTask>>(
    '/api/system-task/log-cleanup',
    null,
    {
      params: { target_timestamp: targetTimestamp },
    }
  )
  return res.data
}

export async function getCurrentLogCleanupTask() {
  const res = await api.get<SystemTaskResponse<LogCleanupTask | null>>(
    '/api/system-task/current',
    {
      params: { type: 'log_cleanup' },
    }
  )
  return res.data
}

export async function getSystemTask(taskId: string) {
  const res = await api.get<SystemTaskResponse<LogCleanupTask>>(
    `/api/system-task/${taskId}`
  )
  return res.data
}

export async function listSystemTasks(
  limit = 20,
  filters: SystemTaskFilters = {}
) {
  const res = await api.get<SystemTaskListResponse>('/api/system-task/list', {
    params: { limit, ...filters },
  })
  return res.data
}

export async function resetModelRatios() {
  const res = await api.post<UpdateOptionResponse>(
    '/api/option/rest_model_ratio'
  )
  return res.data
}

export async function getUpstreamChannels() {
  const res = await api.get<UpstreamChannelsResponse>(
    '/api/ratio_sync/channels'
  )
  return res.data
}

export async function fetchUpstreamRatios(request: FetchUpstreamRatiosRequest) {
  const res = await api.post<UpstreamRatiosResponse>(
    '/api/ratio_sync/fetch',
    request
  )
  return res.data
}
