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
import type { TFunction } from 'i18next'
import * as z from 'zod'

// The price sync service of the deploy kit reads these settings and writes
// its report; the server only stores and checks them.
export const PRICE_SYNC_KEYS = {
  enabled: 'upstream_price_sync.enabled',
  channels: 'upstream_price_sync.channels',
  command: 'upstream_price_sync.command',
  report: 'upstream_price_sync.report',
} as const

// The same rules as the server.
export const PRICE_SYNC_MAX_MARKUP = 10

const channelSchema = z.object({
  channel_id: z.number().int().positive('Select a channel'),
  upstream_group: z
    .string()
    .min(1, 'Enter the upstream group')
    .max(64, 'The upstream group name is at most 64 characters')
    .refine((value) => value.trim() === value, {
      message: 'Remove the leading and trailing spaces',
    }),
  markup: z
    .number()
    .min(1, 'The markup must be from 1 to 10')
    .max(PRICE_SYNC_MAX_MARKUP, 'The markup must be from 1 to 10'),
  max_ratio: z.number().min(0, 'The ratio limit must be 0 or more'),
  auto_apply: z.boolean(),
})

export const priceSyncSettingsSchema = z
  .object({ enabled: z.boolean(), channels: z.array(channelSchema) })
  .superRefine((value, ctx) => {
    const seen = new Set<number>()
    value.channels.forEach((channel, index) => {
      if (seen.has(channel.channel_id)) {
        ctx.addIssue({
          code: 'custom',
          path: ['channels', index, 'channel_id'],
          message: 'Each channel can be listed once',
        })
      }
      seen.add(channel.channel_id)
    })
  })

export type PriceSyncSettings = z.infer<typeof priceSyncSettingsSchema>
export type PriceSyncChannel = PriceSyncSettings['channels'][number]

export type PriceSyncAction =
  | 'check'
  | 'apply'
  | 'confirm_removals'
  | 'acknowledge_alerts'

export type PriceSyncCommand = {
  id: string
  action: PriceSyncAction
  channel_ids?: number[]
  removal_id?: string
  requested_at: number
}

type Params = Record<string, string | number | null>

export type PriceSyncAlert = {
  key: string
  code: string
  params: Params
  since: number
  acknowledged: boolean
}

export type PriceSyncChannelRow = {
  channel_id: number
  name: string
  group: string
  upstream_group: string
  state: 'in_step' | 'pending' | 'skipped'
  issue: string | null
  ratio: { cost: number; current: number | null; target: number } | null
  add: string[]
  remove: Array<{ model: string; reason: string }>
  waiting: Array<{ model: string; rounds: number }>
  blocked: Array<{ model: string; code: string }>
  prices: Array<{ model: string; direction: string; state: string }>
}

export type PriceSyncReport = {
  checked_at: number
  upstream_checked_at: number
  enabled: boolean
  upstreams: Array<{ url: string; ok: boolean; code?: string }>
  channels: PriceSyncChannelRow[]
  removal: {
    id: string
    items: Array<{ channel_id: number; model: string; reason: string }>
  } | null
  unmapped_groups: Array<{ group: string; ratio: number; models: number }>
  alerts: PriceSyncAlert[]
  last_command: {
    id: string
    action: PriceSyncAction
    done_at: number
    ok: boolean
    code?: string
  } | null
  history: Array<{ at: number; code: string; params: Params }>
}

function parseJson(raw: string): unknown {
  try {
    return JSON.parse(raw)
  } catch {
    return null
  }
}

function list<T>(value: unknown): T[] {
  return Array.isArray(value) ? (value as T[]) : []
}

export function parsePriceSyncChannels(raw: string): PriceSyncChannel[] {
  return list<PriceSyncChannel>(parseJson(raw)).filter(
    (channel) => typeof channel?.channel_id === 'number'
  )
}

// The report is written by the service: anything missing reads as empty.
export function parsePriceSyncReport(raw: string): PriceSyncReport | null {
  const value = parseJson(raw)
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return null
  }
  const report = value as Partial<PriceSyncReport>
  return {
    checked_at: Number(report.checked_at) || 0,
    upstream_checked_at: Number(report.upstream_checked_at) || 0,
    enabled: report.enabled === true,
    upstreams: list(report.upstreams),
    channels: list<PriceSyncChannelRow>(report.channels).map((row) => ({
      ...row,
      add: list(row.add),
      remove: list(row.remove),
      waiting: list(row.waiting),
      blocked: list(row.blocked),
      prices: list(row.prices),
    })),
    removal:
      report.removal && Array.isArray(report.removal.items)
        ? report.removal
        : null,
    unmapped_groups: list(report.unmapped_groups),
    alerts: list<PriceSyncAlert>(report.alerts).map((alert) => ({
      ...alert,
      params: alert.params ?? {},
    })),
    last_command: report.last_command ?? null,
    history: list<PriceSyncReport['history'][number]>(report.history).map(
      (entry) => ({ ...entry, params: entry.params ?? {} })
    ),
  }
}

export function parsePriceSyncCommand(raw: string): PriceSyncCommand | null {
  const value = parseJson(raw) as Partial<PriceSyncCommand> | null
  return typeof value?.id === 'string' && typeof value.action === 'string'
    ? (value as PriceSyncCommand)
    : null
}

export function priceSyncAlertText(t: TFunction, alert: PriceSyncAlert) {
  const params = alert.params
  switch (alert.code) {
    case 'markup_invalid':
      return t(
        'The markup of channel {{channel}} is below 1, so the sync round stopped',
        params
      )
    case 'channel_missing':
      return t('Channel {{channel}} does not exist', params)
    case 'several_groups':
      return t(
        'Channel {{channel}} serves several groups and cannot be synced',
        params
      )
    case 'model_mapping':
      return t('Channel {{channel}} redirects models and is not synced', params)
    case 'no_base_url':
      return t('Channel {{channel}} has no API address', params)
    case 'upstream_unreachable':
      return t('The upstream prices at {{url}} cannot be read', params)
    case 'upstream_group_missing':
      return t(
        'The upstream no longer has group {{group}}; channel {{channel}} was left as it is',
        params
      )
    case 'channel_empty':
      return t(
        'Channel {{channel}} (upstream group {{group}}) would have no models left, and the console API cannot save an empty model list. Disable the channel or take it off the synced channels',
        params
      )
    case 'channel_empty_unpriced':
      return t(
        'Channel {{channel}} (upstream group {{group}}) only has models left whose upstream price cannot be copied, and its model list cannot be emptied. Disable the channel now: until then they sell at the old price',
        params
      )
    case 'no_overlap':
      return t(
        'None of the models of channel {{channel}} are in upstream group {{group}}, which usually means the group is wrong, so the channel was left as it is. To replace all its models, empty its model list first',
        params
      )
    case 'price_unreadable':
      return t('The price of {{model}} here cannot be read', params)
    case 'price_held':
      return t(
        '{{model}} got cheaper or changed its pricing upstream, but other channels sell it too, so its price was left as it is',
        params
      )
    case 'price_raised_shared':
      return t(
        '{{model}} got more expensive upstream and its price was raised; other channels sell it too, so check their costs',
        params
      )
    case 'removal_needs_confirmation':
      return t(
        '{{count}} models would leave synced channels at once; review and confirm the removals',
        params
      )
    case 'ratio_cut_large':
      return t(
        'The ratio of group {{group}} drops from {{from}} to {{to}}; check that the upstream is all right',
        params
      )
    case 'ratio_over_limit':
      return t(
        'The ratio of group {{group}} is {{ratio}}, above its limit of {{limit}}; it still follows the upstream',
        params
      )
    case 'special_ratio_below_cost':
      return t(
        'The special ratio {{ratio}} of user group {{user_group}} in group {{group}} is below the upstream cost of {{cost}}',
        params
      )
    case 'group_has_other_channels':
      return t(
        'Group {{group}} also has channels that are not synced; its ratio follows the cost of the synced channels',
        params
      )
    case 'pending_raise':
      return t(
        'Channel {{channel}} has price raises that are not applied; until they are, its requests lose money',
        params
      )
    case 'group_ratios_differ':
      return t(
        'The two stored copies of the group ratios differ; save the group ratios once to align them'
      )
    case 'model_blocked':
      return t(
        '{{model}} cannot be priced here ({{message}}) and was taken out of synced channels',
        params
      )
    case 'safety_removal':
      return t(
        'Channel {{channel}} stopped selling {{models}}: their upstream prices cannot be copied',
        params
      )
    case 'write_failed':
      return t('Changing {{target}} failed: {{message}}', params)
    case 'api_refused':
      return t('The console refused the service token: {{message}}', params)
    case 'api_unreachable':
      return t('The service cannot reach the console API')
    default:
      return alert.code
  }
}

export function priceSyncIssueText(t: TFunction, issue: string) {
  switch (issue) {
    case 'channel_missing':
      return t('Channel not found')
    case 'several_groups':
      return t('Serves several groups')
    case 'model_mapping':
      return t('Redirects models')
    case 'no_base_url':
      return t('No API address')
    case 'upstream_unreachable':
      return t('Upstream unreachable')
    case 'upstream_group_missing':
      return t('Upstream group gone')
    case 'no_overlap':
      return t('Models do not match the upstream group')
    default:
      return issue
  }
}

export function priceSyncReasonText(t: TFunction, reason: string) {
  switch (reason) {
    case 'moved':
      return t('Moved to another upstream group')
    case 'vanished':
      return t('Gone upstream')
    case 'blocked':
    case 'write_refused':
      return t('Cannot be priced here')
    case 'price_held':
      return t('Price held for review')
    case 'unsupported_pricing':
      return t('Priced by token ratios upstream')
    case 'upstream_conflict':
      return t('Upstreams disagree on its price')
    default:
      return reason
  }
}

export function priceSyncDirectionText(t: TFunction, direction: string) {
  switch (direction) {
    case 'raise':
      return t('Price raise')
    case 'cut':
      return t('Price cut')
    case 'same':
      return t('Same price, new wording')
    default:
      return t('Price change')
  }
}

export function priceSyncHistoryText(
  t: TFunction,
  entry: PriceSyncReport['history'][number]
) {
  const params = entry.params
  switch (entry.code) {
    case 'ratio_set':
      return t('Group {{group}}: ratio {{from}} → {{to}}', {
        ...params,
        from: params.from ?? '-',
      })
    case 'price_set':
      return t('{{model}}: price updated', params)
    case 'models_added':
      return t('Channel {{channel}}: added {{models}}', params)
    case 'models_removed':
      return t('Channel {{channel}}: removed {{models}} ({{reason}})', {
        ...params,
        reason: priceSyncReasonText(t, String(params.reason ?? '')),
      })
    case 'group_ratios_aligned':
      return t('The two copies of the group ratios were aligned')
    default:
      return entry.code
  }
}

export function priceSyncCommandResultText(
  t: TFunction,
  result: NonNullable<PriceSyncReport['last_command']>
) {
  if (result.ok) return t('Done')
  switch (result.code) {
    case 'paused':
      return t('Turn on Allow changes and save first')
    case 'expired':
      return t('The service picked the request up too late; send it again')
    case 'removals_changed':
      return t('The removals changed meanwhile; review them again')
    default:
      return t('The service could not finish the request')
  }
}
