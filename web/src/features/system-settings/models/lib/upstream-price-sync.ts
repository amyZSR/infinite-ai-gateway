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
// its report; the server only stores and checks them. Credentials are not
// settings: they go to the service in a file (see the credentials API below).
export const PRICE_SYNC_CREDENTIALS_KEY = ['upstream-price-sync', 'credentials']

export const PRICE_SYNC_KEYS = {
  enabled: 'upstream_price_sync.enabled',
  locked: 'upstream_price_sync.locked',
  sync_metadata: 'upstream_price_sync.sync_metadata',
  poll_seconds: 'upstream_price_sync.poll_seconds',
  upstream_seconds: 'upstream_price_sync.upstream_seconds',
  full_seconds: 'upstream_price_sync.full_seconds',
  default_markup: 'upstream_price_sync.default_markup',
  max_ratio: 'upstream_price_sync.max_ratio',
  max_drop_ratio: 'upstream_price_sync.max_drop_ratio',
  max_removal_ratio: 'upstream_price_sync.max_removal_ratio',
  upstreams: 'upstream_price_sync.upstreams',
  auto_channel: 'upstream_price_sync.auto_channel',
  notify: 'upstream_price_sync.notify',
  channels: 'upstream_price_sync.channels',
  command: 'upstream_price_sync.command',
  report: 'upstream_price_sync.report',
} as const

// The same rules as the server.
export const PRICE_SYNC_MAX_MARKUP = 10
export const PRICE_SYNC_NOTIFY_TYPES = [
  'prices',
  'models',
  'channels',
  'relay_keys',
  'locks',
  'alerts',
] as const
export type PriceSyncNotifyType = (typeof PRICE_SYNC_NOTIFY_TYPES)[number]

const ID_PATTERN = /^[a-z0-9][a-z0-9-]{0,31}$/
const BASE_URL_PATTERN = /^https?:\/\/[^\s/?#@]+(\/[^\s?#]*[^\s/?#])?$/

const trimmed = (value: string) => value.trim() === value

// validGroupName is the server's rule for group names: 1 to 64 characters,
// no spaces at either end, no commas (channels list their groups with commas).
export function validGroupName(value: string): boolean {
  return (
    value !== '' &&
    trimmed(value) &&
    [...value].length <= 64 &&
    !value.includes(',')
  )
}

// insideServer reports a host on the server's own network: a name without
// dots (a compose service) or a loopback or private address.
function insideServer(hostname: string): boolean {
  const host = hostname.replaceAll(/^\[|\]$/g, '').toLowerCase()
  if (!host.includes('.') && !host.includes(':')) return true
  const ipv4 = /^(\d+)\.(\d+)\.\d+\.\d+$/.exec(host)
  if (ipv4) {
    const first = Number(ipv4[1])
    const second = Number(ipv4[2])
    return (
      first === 10 ||
      first === 127 ||
      (first === 172 && second >= 16 && second <= 31) ||
      (first === 192 && second === 168)
    )
  }
  return host === '::1' || /^f[cd]/.test(host)
}

// validBaseUrl is the server's rule for upstream addresses: the service sends
// the upstream's token there, so https, or http only inside the server.
function validBaseUrl(value: string): boolean {
  if (!BASE_URL_PATTERN.test(value)) return false
  if (value.startsWith('https://')) return true
  try {
    return insideServer(new URL(value).hostname)
  } catch {
    return false
  }
}

// The sender, as the server parses it: an address, optionally with a name.
const SENDER_PATTERN = /^(?:[^<>@]*<[^\s<>@]+@[^\s<>@]+>|[^\s<>@]+@[^\s<>@]+)$/

// splitGroups reads a comma-separated list of group names. Only ASCII commas
// and line breaks separate them: a group name may hold a Chinese comma.
export function splitGroups(value: string): string[] {
  return [
    ...new Set(
      value
        .split(/[,\n]/)
        .map((item) => item.trim())
        .filter(Boolean)
    ),
  ]
}

const autoChannelSchema = z.object({
  type: z.number().int().positive('Choose a channel type'),
  priority: z.number().int('Enter a whole number'),
  weight: z
    .number()
    .int('Enter a whole number')
    .min(0, 'From 0 to 10000')
    .max(10000, 'From 0 to 10000'),
  relay_key_daily_usd: z
    .number()
    .min(0, 'From 0 to 1000000 USD')
    .max(1_000_000, 'From 0 to 1000000 USD'),
  token_prefix: z
    .string()
    .min(1, 'Enter a prefix of up to 20 characters')
    .max(20, 'Enter a prefix of up to 20 characters')
    .refine(trimmed, { message: 'Remove the leading and trailing spaces' }),
  group_types: z.string().superRefine((value, ctx) => {
    if (value.trim() === '') return
    try {
      if (isGroupTypes(JSON.parse(value))) return
    } catch {
      // reported below
    }
    ctx.addIssue({
      code: 'custom',
      message:
        'Enter a JSON object that maps upstream group names to channel type numbers',
    })
  }),
})

const upstreamSchema = z.object({
  id: z
    .string()
    .regex(ID_PATTERN, 'Use lowercase letters, digits and dashes, up to 32'),
  name: z
    .string()
    .min(1, 'Enter a name')
    .max(64, 'The name is at most 64 characters')
    .refine(trimmed, { message: 'Remove the leading and trailing spaces' }),
  base_url: z
    .string()
    .max(256, 'The address is at most 256 characters')
    .refine(validBaseUrl, {
      message: 'Enter an https address without a trailing slash',
    }),
  enabled: z.boolean(),
  auto_create: z.boolean(),
  markup: z
    .number()
    .min(1, 'The markup must be from 1 to 10')
    .max(PRICE_SYNC_MAX_MARKUP, 'The markup must be from 1 to 10')
    .nullable()
    .optional(),
  max_ratio: z
    .number()
    .min(0, 'The ratio limit must be 0 or more')
    .nullable()
    .optional(),
  auto_channel: autoChannelSchema.optional(),
  user_id: z
    .number()
    .int('Enter a whole number')
    .min(0, 'The user ID must be 0 or more'),
  group_prefix: z
    .string()
    .max(32, 'The group prefix is at most 32 characters')
    .refine((value) => trimmed(value) && !value.includes(','), {
      message: 'No commas or spaces at either end',
    }),
  // Comma-separated in the form, a list once saved.
  excluded_groups: z
    .string()
    .refine((value) => splitGroups(value).every(validGroupName), {
      message: 'Each excluded group is a group name of up to 64 characters',
    }),
})

const channelSchema = z.object({
  channel_id: z.number().int().positive('Select a channel'),
  // Empty finds the upstream by the channel's API address.
  upstream_id: z.string(),
  upstream_group: z
    .string()
    .min(1, 'Enter the upstream group')
    .max(64, 'The upstream group name is at most 64 characters')
    .refine(trimmed, { message: 'Remove the leading and trailing spaces' })
    .refine((value) => !value.includes(','), {
      message: 'Group names cannot contain commas',
    }),
  // 0 uses the default markup.
  markup: z
    .number()
    .refine(
      (value) => value === 0 || (value >= 1 && value <= PRICE_SYNC_MAX_MARKUP),
      { message: 'The markup must be from 1 to 10' }
    ),
  max_ratio: z.number().min(0, 'The ratio limit must be 0 or more'),
  auto_apply: z.boolean(),
  auto_created: z.boolean(),
  relay_key_name: z.string().optional(),
})

function isGroupTypes(value: unknown): value is Record<string, number> {
  return (
    typeof value === 'object' &&
    value !== null &&
    !Array.isArray(value) &&
    Object.entries(value).every(
      ([group, type]) =>
        validGroupName(group) && Number.isInteger(type) && Number(type) > 0
    )
  )
}

export const priceSyncSettingsSchema = z
  .object({
    enabled: z.boolean(),
    locked: z.boolean(),
    sync_metadata: z.boolean(),
    poll_seconds: z
      .number()
      .int('Enter a whole number')
      .min(5, 'From 5 to 600 seconds')
      .max(600, 'From 5 to 600 seconds'),
    upstream_seconds: z
      .number()
      .int('Enter a whole number')
      .min(60, 'From 60 to 86400 seconds')
      .max(86400, 'From 60 to 86400 seconds'),
    full_seconds: z
      .number()
      .int('Enter a whole number')
      .min(600, 'From 600 to 604800 seconds')
      .max(604800, 'From 600 to 604800 seconds'),
    default_markup: z
      .number()
      .min(1, 'The markup must be from 1 to 10')
      .max(PRICE_SYNC_MAX_MARKUP, 'The markup must be from 1 to 10'),
    max_ratio: z.number().min(0, 'The ratio limit must be 0 or more'),
    max_drop_ratio: z
      .number()
      .min(0, 'The share must be from 0 to 1')
      .max(1, 'The share must be from 0 to 1'),
    max_removal_ratio: z
      .number()
      .min(0, 'The share must be from 0 to 1')
      .max(1, 'The share must be from 0 to 1'),
    upstreams: z.array(upstreamSchema),
    auto_channel: autoChannelSchema,
    notify: z.object({
      enabled: z.boolean(),
      types: z.array(z.enum(PRICE_SYNC_NOTIFY_TYPES)),
      digest_minutes: z
        .number()
        .int('Enter a whole number')
        .min(0, 'From 0 to 1440 minutes')
        .max(1440, 'From 0 to 1440 minutes'),
      from: z
        .string()
        .max(256, 'The sender is at most 256 characters')
        .refine((value) => value === '' || SENDER_PATTERN.test(value), {
          message:
            'The sender must be an email address, optionally with a name',
        }),
    }),
    channels: z.array(channelSchema),
  })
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
    const ids = new Set<string>()
    const addresses = new Set<string>()
    value.upstreams.forEach((upstream, index) => {
      if (ids.has(upstream.id)) {
        ctx.addIssue({
          code: 'custom',
          path: ['upstreams', index, 'id'],
          message: 'Each upstream needs its own ID',
        })
      }
      if (addresses.has(upstream.base_url)) {
        ctx.addIssue({
          code: 'custom',
          path: ['upstreams', index, 'base_url'],
          message: 'Another upstream has this address',
        })
      }
      ids.add(upstream.id)
      addresses.add(upstream.base_url)
    })
  })

export type PriceSyncSettings = z.infer<typeof priceSyncSettingsSchema>
export type PriceSyncChannel = PriceSyncSettings['channels'][number]
export type PriceSyncUpstream = PriceSyncSettings['upstreams'][number]

export const DEFAULT_PRICE_SYNC_SETTINGS: PriceSyncSettings = {
  enabled: false,
  locked: false,
  sync_metadata: true,
  poll_seconds: 15,
  upstream_seconds: 300,
  full_seconds: 3600,
  default_markup: 1.3,
  max_ratio: 0,
  max_drop_ratio: 0.5,
  max_removal_ratio: 0.5,
  upstreams: [],
  auto_channel: {
    type: 60,
    priority: 0,
    weight: 0,
    relay_key_daily_usd: 50,
    token_prefix: 'price-sync-',
    group_types: '',
  },
  notify: {
    enabled: false,
    types: [...PRICE_SYNC_NOTIFY_TYPES],
    digest_minutes: 60,
    from: '',
  },
  channels: [],
}

function parseJson(raw: unknown): unknown {
  if (typeof raw !== 'string') return null
  try {
    return JSON.parse(raw)
  } catch {
    return null
  }
}

function list<T>(value: unknown): T[] {
  return Array.isArray(value) ? (value as T[]) : []
}

function record(value: unknown): Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {}
}

function numberOr(value: unknown, fallback: number): number {
  const parsed = typeof value === 'string' ? Number(value) : value
  return typeof parsed === 'number' && Number.isFinite(parsed)
    ? parsed
    : fallback
}

function textOr(value: unknown, fallback: string): string {
  return typeof value === 'string' ? value : fallback
}

// splitList reads a comma-separated list, such as group names or email
// addresses; Chinese commas count too.
export function splitList(value: string): string[] {
  return [
    ...new Set(
      value
        .split(/[,，\n]/)
        .map((item) => item.trim())
        .filter(Boolean)
    ),
  ]
}

export type PriceSyncOptionValues = Record<
  (typeof PRICE_SYNC_KEYS)[keyof typeof PRICE_SYNC_KEYS],
  unknown
>

// priceSyncSettingsFromOptions turns the stored options into form values;
// anything missing or unreadable reads as the default.
export function priceSyncSettingsFromOptions(
  options: Partial<PriceSyncOptionValues>
): PriceSyncSettings {
  const defaults = DEFAULT_PRICE_SYNC_SETTINGS
  const autoChannel = record(parseJson(options[PRICE_SYNC_KEYS.auto_channel]))
  const notify = record(parseJson(options[PRICE_SYNC_KEYS.notify]))
  const types = list<string>(notify.types).filter(
    (kind): kind is PriceSyncNotifyType =>
      (PRICE_SYNC_NOTIFY_TYPES as readonly string[]).includes(kind)
  )
  return {
    enabled: options[PRICE_SYNC_KEYS.enabled] === true,
    locked: options[PRICE_SYNC_KEYS.locked] === true,
    sync_metadata: options[PRICE_SYNC_KEYS.sync_metadata] !== false,
    poll_seconds: numberOr(
      options[PRICE_SYNC_KEYS.poll_seconds],
      defaults.poll_seconds
    ),
    upstream_seconds: numberOr(
      options[PRICE_SYNC_KEYS.upstream_seconds],
      defaults.upstream_seconds
    ),
    full_seconds: numberOr(
      options[PRICE_SYNC_KEYS.full_seconds],
      defaults.full_seconds
    ),
    default_markup: numberOr(
      options[PRICE_SYNC_KEYS.default_markup],
      defaults.default_markup
    ),
    max_ratio: numberOr(options[PRICE_SYNC_KEYS.max_ratio], defaults.max_ratio),
    max_drop_ratio: numberOr(
      options[PRICE_SYNC_KEYS.max_drop_ratio],
      defaults.max_drop_ratio
    ),
    max_removal_ratio: numberOr(
      options[PRICE_SYNC_KEYS.max_removal_ratio],
      defaults.max_removal_ratio
    ),
    upstreams: list<Record<string, unknown>>(
      parseJson(options[PRICE_SYNC_KEYS.upstreams])
    )
      .filter((item) => typeof item?.id === 'string')
      .map((item) => ({
        id: String(item.id),
        name: textOr(item.name, ''),
        base_url: textOr(item.base_url, ''),
        enabled: item.enabled === true,
        auto_create: item.auto_create === true,
        user_id: numberOr(item.user_id, 0),
        group_prefix: textOr(item.group_prefix, ''),
        excluded_groups: list<string>(item.excluded_groups).join(', '),
        markup: typeof item.markup === 'number' ? item.markup : null,
        max_ratio: typeof item.max_ratio === 'number' ? item.max_ratio : null,
        ...(item.auto_channel
          ? { auto_channel: readChannelTemplate(record(item.auto_channel)) }
          : {}),
      })),
    auto_channel: readChannelTemplate(autoChannel),
    notify: {
      enabled: notify.enabled === true,
      types: Array.isArray(notify.types) ? types : defaults.notify.types,
      digest_minutes: numberOr(
        notify.digest_minutes,
        defaults.notify.digest_minutes
      ),
      from: textOr(notify.from, ''),
    },
    channels: list<Record<string, unknown>>(
      parseJson(options[PRICE_SYNC_KEYS.channels])
    )
      .filter((item) => typeof item?.channel_id === 'number')
      .map((item) => ({
        channel_id: Number(item.channel_id),
        upstream_id: textOr(item.upstream_id, ''),
        upstream_group: textOr(item.upstream_group, ''),
        markup: numberOr(item.markup, 0),
        max_ratio: numberOr(item.max_ratio, 0),
        auto_apply: item.auto_apply === true,
        auto_created: item.auto_created === true,
        ...(typeof item.relay_key_name === 'string' && item.relay_key_name
          ? { relay_key_name: item.relay_key_name }
          : {}),
      })),
  }
}

// priceSyncOptionValues is what each setting saves as.
function readChannelTemplate(autoChannel: Record<string, unknown>) {
  const groupTypes = record(autoChannel.group_types)
  return {
    type: numberOr(
      autoChannel.type,
      DEFAULT_PRICE_SYNC_SETTINGS.auto_channel.type
    ),
    priority: numberOr(autoChannel.priority, 0),
    weight: numberOr(autoChannel.weight, 0),
    relay_key_daily_usd: numberOr(
      autoChannel.relay_key_daily_usd,
      DEFAULT_PRICE_SYNC_SETTINGS.auto_channel.relay_key_daily_usd
    ),
    token_prefix: textOr(
      autoChannel.token_prefix,
      DEFAULT_PRICE_SYNC_SETTINGS.auto_channel.token_prefix
    ),
    group_types:
      Object.keys(groupTypes).length > 0
        ? JSON.stringify(groupTypes, null, 2)
        : '',
  }
}

export function packPriceSyncUpstreams(upstreams: PriceSyncUpstream[]) {
  return upstreams.map((upstream) => ({
    id: upstream.id,
    name: upstream.name,
    base_url: upstream.base_url,
    enabled: upstream.enabled,
    auto_create: upstream.auto_create,
    ...(upstream.user_id > 0 ? { user_id: upstream.user_id } : {}),
    ...(upstream.group_prefix ? { group_prefix: upstream.group_prefix } : {}),
    excluded_groups: splitGroups(upstream.excluded_groups),
    ...(upstream.markup != null ? { markup: upstream.markup } : {}),
    ...(upstream.max_ratio != null ? { max_ratio: upstream.max_ratio } : {}),
    ...(upstream.auto_channel
      ? { auto_channel: packChannelTemplate(upstream.auto_channel) }
      : {}),
  }))
}

function packChannelTemplate(template: PriceSyncSettings['auto_channel']) {
  return {
    ...template,
    group_types:
      template.group_types.trim() === ''
        ? {}
        : JSON.parse(template.group_types),
  }
}

export function packPriceSyncChannels(channels: PriceSyncSettings['channels']) {
  return channels.map((channel) => ({
    channel_id: channel.channel_id,
    ...(channel.upstream_id ? { upstream_id: channel.upstream_id } : {}),
    upstream_group: channel.upstream_group,
    markup: channel.markup,
    max_ratio: channel.max_ratio,
    auto_apply: channel.auto_apply,
    ...(channel.auto_created ? { auto_created: true } : {}),
    ...(channel.relay_key_name
      ? { relay_key_name: channel.relay_key_name }
      : {}),
  }))
}

export function priceSyncOptionValues(
  values: PriceSyncSettings
): Record<string, string | number | boolean> {
  return {
    [PRICE_SYNC_KEYS.enabled]: values.enabled,
    [PRICE_SYNC_KEYS.locked]: values.locked,
    [PRICE_SYNC_KEYS.sync_metadata]: values.sync_metadata,
    [PRICE_SYNC_KEYS.poll_seconds]: values.poll_seconds,
    [PRICE_SYNC_KEYS.upstream_seconds]: values.upstream_seconds,
    [PRICE_SYNC_KEYS.full_seconds]: values.full_seconds,
    [PRICE_SYNC_KEYS.default_markup]: values.default_markup,
    [PRICE_SYNC_KEYS.max_ratio]: values.max_ratio,
    [PRICE_SYNC_KEYS.max_drop_ratio]: values.max_drop_ratio,
    [PRICE_SYNC_KEYS.max_removal_ratio]: values.max_removal_ratio,
    [PRICE_SYNC_KEYS.upstreams]: JSON.stringify(
      packPriceSyncUpstreams(values.upstreams)
    ),
    [PRICE_SYNC_KEYS.notify]: JSON.stringify(values.notify),
    [PRICE_SYNC_KEYS.channels]: JSON.stringify(
      packPriceSyncChannels(values.channels)
    ),
  }
}

export function priceSyncUpdates(
  values: PriceSyncSettings,
  saved: PriceSyncSettings
): Array<{ key: string; value: string | number | boolean }> {
  const next = priceSyncOptionValues(values)
  const before = priceSyncOptionValues(saved)
  return Object.keys(next)
    .filter((key) => next[key] !== before[key])
    .map((key) => ({ key, value: next[key] }))
}

export type PriceSyncAction =
  | 'recheck_task'
  | 'check'
  | 'apply'
  | 'confirm_removals'
  | 'acknowledge_alerts'
  | 'accept_drop'
  | 'test_notify'

export type PriceSyncCommand = {
  id: string
  action: PriceSyncAction
  channel_ids?: number[]
  removal_id?: string
  upstream_id?: string
  requested_at: number
}

type Params = Record<string, string | number | boolean | null>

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
  upstream_id: string | null
  upstream_url?: string | null
  upstream_group: string
  auto_created: boolean
  locked: boolean
  status: number | null
  disabled_reason: string | null
  state: 'in_step' | 'pending' | 'skipped'
  issue: string | null
  markup: number | null
  max_ratio?: number
  ratio: { cost: number; current: number | null; target: number } | null
  add: string[]
  remove: Array<{ model: string; reason: string }>
  waiting: Array<{ model: string; rounds: number }>
  blocked: Array<{ model: string; code: string }>
  prices: Array<{ model: string; direction: string; state: string }>
}

export type PriceSyncAdmission = {
  upstream_id: string | null
  url: string
  group: string
  downstream_group: string
  models: number
  priceable: number
  listed?: number
  awaiting_approval?: number
  needs_adaptation?: number
  cost: number
  target: number
  state:
    | 'synced'
    | 'locked'
    | 'candidate'
    | 'blocked'
    | 'adopt'
    | 'not_admitted'
    | 'excluded'
    | 'unmapped'
  reason: string | null
  channel_id: number | null
}

export function priceSyncRatioText(row: PriceSyncChannelRow) {
  if (row.ratio === null) return '-'
  const current = row.ratio.current === null ? '-' : String(row.ratio.current)
  return row.ratio.current === row.ratio.target
    ? current
    : `${current} → ${row.ratio.target}`
}

export type PriceSyncUpstreamState = {
  id: string | null
  name: string | null
  url: string
  ok: boolean
  code: string | null
  groups: number | null
  models: number | null
  has_token: boolean
  token_error: string | null
  message: string | null
  drop: {
    groups_from: number
    groups_to: number
    models_from: number
    models_to: number
  } | null
}

export type PriceSyncRemoval = {
  id: string
  channel_id: number
  total: number
  items: Array<{ model: string; reason: string }>
}

export type PriceSyncRelayKey = {
  url: string
  group: string
  name: string
  unlimited: boolean
  left_usd: number | null
  daily_usd: number | null
}

export type TaskPricePlugin = {
  plugin: string
  plugin_version: string
  sha256: string
  protocol: string
}
export type TaskPriceRow = Partial<TaskPricePlugin> & {
  billing_kinds?: string[]
  upstream_id: string
  group: string
  channel_id: number
  model: string
  state: string
  managed?: boolean
  price_current?: boolean
  listed?: boolean
  channel_enabled?: boolean
  inspect_only?: boolean
  branch_issues?: Record<string, string[]>
  review?: {
    price_hash: string
    input: { channel_id: number; rules: { branch: string }[] }
    version: string
  }
  branch?: string
  contracts?: Record<string, string>
  usage?: Record<string, string>
  protocols?: string[]
  issues?: string[]
  adapter?: TaskPricePlugin
}
export type TaskPolicy = TaskPricePlugin & {
  upstream_id: string
  group: string
  model: string
  branch: string
  contract: string
  enabled: boolean
  bind: boolean
  install: boolean
  evidence: string
  revision: number
}
export type TaskCategory = 'approval' | 'adaptation' | 'diagnostic' | 'managed'
export type TaskDiagnostics = {
  follow_version?: number
  total: number
  checked_at: number
  rows: TaskPriceRow[]
  batch?: string
  stale?: boolean
  config_revision?: string
  counts?: Record<TaskCategory, number>
}
export type TaskTarget = {
  source?: string
  group?: string
  kind?: TaskCategory
  model?: string
}

export type PriceSyncReport = {
  preview_supported?: boolean
  task_pricing?: TaskDiagnostics
  checked_at: number
  upstream_checked_at: number
  enabled: boolean
  locked: boolean
  credentials: { token: boolean; problem: string | null } | null
  upstreams: PriceSyncUpstreamState[]
  channels: PriceSyncChannelRow[]
  removals: PriceSyncRemoval[]
  admission: PriceSyncAdmission[]
  relay_keys: PriceSyncRelayKey[]
  alerts: PriceSyncAlert[]
  notify: {
    ready: boolean
    queued: number
    last_sent_at: number
    last_error: string | null
  } | null
  last_command: {
    id: string
    action: PriceSyncAction
    preview?: {
      config_revision?: string
      total: number
      counts: Record<string, number>
      changes: { kind: string; target: string; detail: string }[]
    }
    done_at: number
    ok: boolean
    code?: string
    message?: string
  } | null
  history: Array<{ at: number; code: string; params: Params }>
}

// The report is written by the service: anything missing reads as empty. A
// report from the service before upstreams were listed has one removal list.
export function parsePriceSyncReport(
  raw: string,
  revision?: string
): PriceSyncReport | null {
  const value = parseJson(raw)
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return null
  }
  // A report of a service from before brand.10 lacks some fields; the next
  // report of the new service replaces it within a round.
  const report = value as Partial<PriceSyncReport>
  const removals = list<PriceSyncRemoval>(report.removals).map((removal) => ({
    ...removal,
    items: list<PriceSyncRemoval['items'][number]>(removal.items),
  }))
  return {
    preview_supported: report.preview_supported === true,
    task_pricing: report.task_pricing
      ? {
          follow_version: report.task_pricing.follow_version,
          batch: report.task_pricing.batch,
          stale:
            report.task_pricing.stale ||
            (!!revision && report.task_pricing.config_revision !== revision),
          counts: report.task_pricing.counts,
          total: Number(report.task_pricing.total) || 0,
          checked_at: Number(report.task_pricing.checked_at) || 0,
          rows: list<TaskPriceRow>(report.task_pricing.rows).filter(
            (row) =>
              row &&
              typeof row.model === 'string' &&
              typeof row.group === 'string'
          ),
        }
      : undefined,
    checked_at: Number(report.checked_at) || 0,
    upstream_checked_at: Number(report.upstream_checked_at) || 0,
    enabled: report.enabled === true,
    locked: report.locked === true,
    credentials: report.credentials ?? null,
    upstreams: list<PriceSyncUpstreamState>(report.upstreams).map(
      (upstream) => ({
        ...upstream,
        groups: typeof upstream.groups === 'number' ? upstream.groups : null,
        models: typeof upstream.models === 'number' ? upstream.models : null,
        has_token: upstream.has_token === true,
        drop: upstream.drop ?? null,
      })
    ),
    channels: list<PriceSyncChannelRow>(report.channels).map((row) => ({
      ...row,
      add: list(row.add),
      remove: list(row.remove),
      waiting: list(row.waiting),
      blocked: list(row.blocked),
      prices: list(row.prices),
    })),
    removals,
    admission: list<PriceSyncAdmission>(report.admission),
    relay_keys: list<PriceSyncRelayKey>(report.relay_keys),
    alerts: list<PriceSyncAlert>(report.alerts).map((alert) => ({
      ...alert,
      params: alert.params ?? {},
    })),
    notify: report.notify ?? null,
    last_command:
      report.last_command?.preview &&
      revision &&
      report.last_command.preview.config_revision !== revision
        ? null
        : (report.last_command ?? null),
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

// ---------- credentials ----------

export type PriceSyncCredentials = {
  available: boolean
  token: {
    id: number
    hint: string
    created_at: number
    expires_at: number
    active: boolean
  } | null
  token_scopes: string[]
  // The last characters of each upstream's token, and the address it was
  // entered for: the service sends it nowhere else.
  upstream_tokens: Record<string, { hint: string; base_url: string }>
  recipients: string[]
}

export type PriceSyncCredentialsUpdate = {
  upstream_tokens?: Record<string, string>
  recipients?: string[]
}

// ---------- text ----------

export function priceSyncAlertText(t: TFunction, alert: PriceSyncAlert) {
  const params = alert.params
  switch (alert.code) {
    case 'markup_invalid':
      return t(
        'The markup of channel {{channel}} is below 1, so the sync round stopped',
        params
      )
    case 'markup_below_margin':
      return t(
        'The markup {{markup}} of channel {{channel}} does not keep the minimum margin; the channel is still synced, raise its markup',
        params
      )
    case 'channel_missing':
      return t(
        'Channel {{channel}} does not exist any more. Its upstream group {{group}} is not synced or created again; to resell it again, remove the channel from the synced channels',
        params
      )
    case 'upstream_missing':
      return t(
        'The upstream of channel {{channel}} was removed from the upstreams',
        params
      )
    case 'several_groups':
      return t(
        'Channel {{channel}} serves several groups and cannot be synced',
        params
      )
    case 'model_mapping':
      return t('Channel {{channel}} redirects models and is not synced', params)
    case 'no_base_url':
      return t('Channel {{channel}} has no API address', params)
    case 'upstream_invalid':
      return t('Invalid upstream response')
    case 'upstream_unreachable':
      if (params.message) {
        return t(
          'The upstream prices at {{url}} cannot be read: {{message}}',
          params
        )
      }
      return t('The upstream prices at {{url}} cannot be read', params)
    case 'upstream_dropped':
      return t(
        'Upstream {{url}} went from {{groups_from}} groups and {{models_from}} models to {{groups_to}} and {{models_to}}, more than the pause share, so its channels are paused. If the upstream really removed them, accept the change',
        params
      )
    case 'upstream_token_refused':
      return t(
        'Upstream {{upstream}} refused its access token ({{message}}): its channels are held and no channel is created for it. Set a new token',
        params
      )
    case 'upstream_token_unbound':
      return t(
        'The address of upstream {{upstream}} changed after its token was entered, so the token is not sent there and its channels are held. If the address is right, enter the token again',
        params
      )
    case 'token_expiring':
      return t(
        'The service credential expires in {{days}} days. Check the gateway logs for the rotation failure.',
        params
      )
    case 'groups_not_admitted':
      return t(
        'Upstream {{upstream}} has groups without channels. Check pricing and group names for {{groups}}',
        params
      )
    case 'removal_needs_confirmation':
      return t('Removals wait for your confirmation')
    case 'upstream_group_unconfirmed':
      return t(
        'Could not confirm that the upstream group is gone. Kept {{target}}.',
        {
          target: `#${params.channel} / ${params.group}`,
        }
      )
    case 'upstream_group_missing':
      return t(
        'The upstream no longer has group {{group}}; channel {{channel}} was left as it is',
        params
      )
    case 'channel_empty':
      return t(
        'Channel {{channel}} (upstream group {{group}}) would have no models left and is locked, so it was not disabled. Disable it or take it off the synced channels',
        params
      )
    case 'channel_empty_unpriced':
      return t(
        'Channel {{channel}} (upstream group {{group}}) only has models left whose upstream price cannot be copied, and its model list cannot be emptied. Disable the channel now: until then they sell at the old price',
        params
      )
    case 'upstream_address_mismatch':
      return t('The channel address differs from its upstream address.')
    case 'no_overlap':
      return t(
        'None of the models of channel {{channel}} are in upstream group {{group}}, which usually means the group is wrong, so the channel was left as it is. To replace all its models, empty its model list first',
        params
      )
    case 'price_unreadable':
      return t('The price of {{model}} here cannot be read', params)
    case 'price_held':
      return t(
        '{{model}} got cheaper or changed its pricing upstream, but other channels (not synced, or locked) sell it too, so its price was left as it is',
        params
      )
    case 'price_raised_shared':
      return t(
        '{{model}} got more expensive upstream and its price was raised; other channels sell it too, so check their costs',
        params
      )
    case 'removal_held':
      return t(
        'Channel {{channel}} would lose {{count}} of its {{total}} models at once, more than the pause share, which can mean the upstream is having trouble. Review and confirm the removals',
        params
      )
    case 'ratio_cut_large':
      return t(
        'The ratio of group {{group}} drops from {{from}} to {{to}}; check that the upstream is all right',
        params
      )
    case 'ratio_over_limit':
      if (typeof params.upstream === 'string') {
        const message = t(
          '{{upstream}} / {{upstream_group}} → {{group}}: target ratio {{ratio}} exceeds {{limit}}',
          params
        )
        return params.channel ? `${message} (#${params.channel})` : message
      }
      if (!params.channel) {
        return t(
          'Group {{group}} has target ratio {{ratio}}, above its limit of {{limit}}',
          params
        )
      }
      return t(
        'Group {{group}} (channel #{{channel}}) has target ratio {{ratio}}, above its limit of {{limit}}',
        params
      )
    case 'group_ratio_below_cost':
      return t(
        'Group {{group}} has ratio {{ratio}}, below the upstream cost of {{cost}}',
        params
      )
    case 'binding_conflict':
      return t('Channel #{{channel}} has a conflicting group binding', params)
    case 'margin_low':
      return t(
        'Group {{group}} is locked and its ratio {{ratio}} is below the upstream cost of {{cost}} plus the minimum margin',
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
    case 'group_taken':
      return t(
        'Group {{group}} already has another channel, so no channel was created for upstream group {{upstream_group}}. To sync that channel, add it to the synced channels; to sell both, give the upstream a group prefix',
        params
      )
    case 'relay_key_failed':
      return t(
        'No relay key could be created upstream for group {{group}}: {{message}}',
        params
      )
    case 'channel_create_failed':
      return t(
        'No channel could be created for upstream group {{group}}: {{message}}',
        params
      )
    case 'relay_key_low':
      return t(
        'The relay key of group {{group}} has {{left_usd}} USD left today of {{daily_usd}}',
        params
      )
    case 'relay_key_exhausted':
      return t(
        'The relay key of group {{group}} used up today’s limit; it resets tomorrow, or raise the daily limit',
        params
      )
    case 'channel_tests_off':
      return t(
        'Channels are created automatically, but scheduled channel tests, disabling on failure or re-enabling on success are off in the channel health settings'
      )
    case 'task_pricing':
      return [
        t('Task pricing'),
        params.model,
        priceSyncReasonText(t, String(params.reason)),
      ].join(' · ')
    case 'model_blocked':
      return t(
        'Price update rejected for {{model}} ({{message}}). Check the channel history for listing changes.',
        params
      )
    case 'safety_removal':
      return t(
        'Channel {{channel}} stopped selling {{models}}: their upstream prices cannot be copied',
        params
      )
    case 'write_failed':
      if (params.message === 'UPSTREAM_GROUP_REMOVAL_UNCONFIRMED') {
        return t(
          'Could not confirm that the upstream group is gone. Kept {{target}}.',
          params
        )
      }
      if (params.message === 'PRICE_SYNC_CHANNEL_HAS_PENDING_TASKS') {
        return t(
          '{{target}} has unfinished tasks. Cleanup will retry on the next sync.',
          params
        )
      }
      if (params.message === 'PRICE_SYNC_GROUP_REMOVAL_FAILED') {
        return t(
          'Failed to remove {{target}}. Check the channel binding and group settings.',
          params
        )
      }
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
    case 'binding_conflict':
      return t('Conflicting group binding')
    case 'upstream_address_mismatch':
      return t('Channel address differs from the upstream')
    case 'ratio_over_limit':
      return t('Ratio over limit')
    case 'channel_missing':
      return t('Channel not found')
    case 'upstream_missing':
      return t('Upstream removed')
    case 'upstream_disabled':
      return t('Upstream turned off')
    case 'upstream_dropped':
      return t('Upstream paused')
    case 'several_groups':
      return t('Serves several groups')
    case 'model_mapping':
      return t('Redirects models')
    case 'no_base_url':
      return t('No API address')
    case 'upstream_unreachable':
      return t('Upstream unreachable')
    case 'upstream_token':
      return t('Upstream token not working')
    case 'upstream_group_unconfirmed':
      return t('Upstream group status unconfirmed')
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
    case 'plugin_missing':
      return t('No matching plugin')
    case 'approval_required':
      return t('Approval required')
    case 'binding_limit':
    case 'binding_required':
      return t('Plugin binding required')
    case 'protocol_mismatch':
      return t('Incompatible protocol')
    case 'usage_mismatch':
      return t('Incompatible usage fields')
    case 'branch_ambiguous':
    case 'alias_review':
    case 'route_conflict':
      return t('Check plugin routing')
    case 'price_conflict':
      return t('Price conflict')
    case 'invalid_rule':
      return t('Invalid pricing rule')
    case 'verification_required':
      return t('Verification required')
    case 'stopped':
      return t('Disabled')
    case 'unknown':
      return t('Check failed')
    case 'candidate':
    case 'publish':
    case 'price':
    case 'prepare':
      return t('Pending')
    case 'synced':
      return t('Synced')
    case 'ratio_over_limit':
      return t('Ratio over limit')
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
    case 'group_gone':
      return t('Upstream group gone')
    case 'emptied':
      return t('All its models are gone')
    case 'new':
      return t('New, opens once its prices are set')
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

export function priceSyncAdmissionText(
  t: TFunction,
  entry: Pick<PriceSyncAdmission, 'state' | 'reason'>
) {
  switch (entry.state) {
    case 'synced':
      return t('Synced')
    case 'locked':
      return t('Locked')
    case 'candidate':
      return t('Channel to be created')
    case 'blocked':
      if (entry.reason === 'channel_create_failed') {
        return t('Blocked: the channel could not be created')
      }
      return t('Blocked: the relay key could not be created')
    case 'adopt':
      return t('Channel to be listed again')
    case 'excluded':
      return t('Excluded')
    case 'unmapped':
      return t('Not resold')
    case 'not_admitted':
      switch (entry.reason) {
        case 'ratio_over_limit':
          return t('Ratio over limit, never listed')
        case 'empty':
          return t('Waiting for upstream models')
        case 'unpriceable':
          return t('Not resold: no model can be priced here')
        case 'group_taken':
          return t('Not resold: the group has another channel')
        case 'group_name':
          return t('Not resold: the group name cannot be used here')
        case 'removed':
          return t('Not resold: its channel was taken off the synced channels')
        default:
          return t('Not resold')
      }
    default:
      return entry.state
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
    case 'channel_created':
      return t(
        'Created channel {{channel}} for upstream group {{upstream_group}}: group {{group}}, {{models}} models, ratio {{ratio}}',
        params
      )
    case 'channel_adopted':
      return t(
        'Listed channel {{channel_id}} again for upstream group {{upstream_group}}',
        params
      )
    case 'channel_enabled':
      return t('Enabled channel {{channel}} ({{reason}})', {
        ...params,
        reason: priceSyncReasonText(t, String(params.reason ?? '')),
      })
    case 'channel_group_removed':
      return t(
        'Upstream group {{upstream_group}} disappeared. Removed channel {{channel}} and group {{group}}.',
        params
      )
    case 'channel_removed_shared_group':
      return t(
        'Removed channel {{channel}}. Other channels still use group {{group}}.',
        params
      )
    case 'channel_disabled':
      return t('Disabled channel {{channel}} ({{reason}})', {
        ...params,
        reason: priceSyncReasonText(t, String(params.reason ?? '')),
      })
    case 'usable_group_added':
      return t('Users can now choose group {{group}}', params)
    case 'relay_key_created':
      return t(
        'Created relay key {{name}} upstream for group {{group}}',
        params
      )
    case 'lock_changed':
      if (params.scope === 'global') {
        return params.locked
          ? t('Global lock turned on')
          : t('Global lock turned off')
      }
      return params.locked
        ? t('Channel {{channel}} locked', params)
        : t('Channel {{channel}} unlocked', params)
    case 'metadata_updated':
      return t(
        'Model details synced: {{models}} models, {{vendors}} new vendors',
        params
      )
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
    case 'unknown_upstream':
      return t('That upstream is no longer listed')
    case 'notify_not_configured':
      return t('Set the system email provider and add at least one recipient.')
    case 'notify_failed':
      return t('The test email could not be sent: {{message}}', {
        message: result.message ?? '',
      })
    default:
      return t('The service could not finish the request')
  }
}

// upstreamStateText says how the last read of an upstream went.
export function upstreamStateText(
  t: TFunction,
  upstream: PriceSyncUpstreamState
) {
  if (upstream.ok) {
    return t('{{groups}} groups, {{models}} models', {
      groups: upstream.groups ?? '-',
      models: upstream.models ?? '-',
    })
  }
  switch (upstream.code) {
    case 'upstream_invalid':
      return t('Invalid upstream response')
    case 'upstream_token_refused':
      return t('Paused: token refused')
    case 'upstream_token_unbound':
      return t('Paused: token entered for another address')
    default:
      return t('Unreachable')
  }
}
