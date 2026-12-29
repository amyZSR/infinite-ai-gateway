import { skipToken, useQuery } from '@tanstack/react-query'
import type { TFunction } from 'i18next'

import { compareTaskPrices } from '../../api'
import type { TaskPolicy, TaskPriceRow } from './upstream-price-sync'

export function approvalMessage(t: TFunction, code: string) {
  switch (code) {
    case 'TASK_SAVE_UNKNOWN':
      return t(
        'Save could not be confirmed. Review the current status before trying again.'
      )
    case 'TASK_GRANT_SETTLEMENT_MISMATCH':
      return t('Settlement mismatch. Review manually.')
    case 'TASK_GRANT_LEDGER_UNAVAILABLE':
      return t('Settlement unavailable')
    case 'TASK_GRANT_RATIO_OR_CHANNEL':
      return t('Check channel status and group ratio')
    case 'TASK_GRANT_WORKER_UPGRADE':
      return t('Update the sync service to enable automatic pricing.')
    case 'TASK_POLICY_CHANGED':
      return t(
        'Pricing results changed. Review the latest details before approving.'
      )
    case 'TASK_REPORT_EXPIRED':
      return t('The report is incomplete or expired. Recheck pricing.')
    case 'TASK_CONFIG_CHANGED':
      return t('Sync settings changed. Check the group and channel.')
    case 'TASK_REPORT_CHANGED':
      return t(
        'Pricing results changed. Review the latest details before approving.'
      )
    case 'TASK_RULE_CHANGED':
      return t('Check the latest formula, price and billing branch.')
    case 'TASK_PLUGIN_CHANGED':
      return t(
        'Check the plugin version, digest, protocol and installation permission.'
      )
    case 'TASK_CHANNEL_CHANGED':
      return t(
        'Check the upstream, group eligibility and channel binding permission.'
      )
    case 'TASK_UPSTREAM_UNAVAILABLE':
      return t(
        'Cannot read upstream pricing. Check connectivity and credentials.'
      )
    case 'TASK_MODEL_UNAVAILABLE':
      return t(
        'The upstream did not confirm this model in the group. Check access.'
      )
    case 'TASK_REVISION_CHANGED':
      return t(
        'The saved policy changed. Reopen the model to check its current status.'
      )
    case 'TASK_BATCH_INVALID':
      return t(
        'Batch not saved. Check each model and select compatible routes again.'
      )
    case 'TASK_SNAPSHOT_UNAVAILABLE':
      return t('Cannot read local pricing or policies. Retry later.')
    case 'TASK_POLICY_SAVE_FAILED':
      return t(
        'Could not save the policy. Check the current status before retrying.'
      )
    case 'TASK_GRANT_ACTIVE':
      return t(
        'An automatic approval is active. Check its authorization first.'
      )
    case 'INVALID_TASK_POLICY':
      return t(
        'Check the model, branch, plugin, protocol and settlement reference.'
      )
    default:
      return ''
  }
}

export function needsRecheck(code: string) {
  return [
    'TASK_SAVE_UNKNOWN',
    'TASK_POLICY_CHANGED',
    'TASK_REPORT_CHANGED',
    'TASK_REPORT_EXPIRED',
    'TASK_CONFIG_CHANGED',
    'TASK_RULE_CHANGED',
    'TASK_PLUGIN_CHANGED',
    'TASK_CHANNEL_CHANGED',
    'TASK_MODEL_UNAVAILABLE',
    'TASK_REVISION_CHANGED',
    'TASK_BATCH_INVALID',
  ].includes(code)
}

// Resolve a lost write response only when *every* requested policy is
// present at exactly the next revision, with the requested permissions.
export function matchesSavedPolicies(
  requested: TaskPolicy[],
  saved: TaskPolicy[]
) {
  const keys = [
    'plugin',
    'plugin_version',
    'protocol',
    'sha256',
    'branch',
    'contract',
    'evidence',
    'install',
    'bind',
  ] as const
  return (
    requested.length > 0 &&
    requested.every((p) =>
      saved.some(
        (row) =>
          row.upstream_id === p.upstream_id &&
          row.group === p.group &&
          row.model === p.model &&
          row.enabled === p.enabled &&
          row.revision === p.revision + 1 &&
          (!p.enabled || keys.every((key) => p[key] === row[key]))
      )
    )
  )
}

export function referenceError(t: TFunction, value: string) {
  if (!value.trim()) return t('Enter the settlement test reference.')
  return new TextEncoder().encode(value).length > 128
    ? t('The settlement reference exceeds 128 bytes.')
    : ''
}

export function canReview(item: TaskPriceRow, candidate: boolean) {
  return (
    !item.inspect_only &&
    Object.values(item.contracts ?? {}).some(Boolean) &&
    ![
      'protocol_mismatch',
      'route_conflict',
      'price_conflict',
      'invalid_rule',
      'usage_mismatch',
      'unknown',
      'alias_review',
      'binding_limit',
    ].includes(item.state) &&
    (item.state !== 'approval_required' || candidate)
  )
}

export function draftPolicy(item: TaskPriceRow, old?: TaskPolicy): TaskPolicy {
  const choices = Object.keys(item.contracts ?? {})
  const branch =
    (old && choices.includes(old.branch) ? old.branch : item.branch) ??
    (choices.length === 1 ? choices[0] : '')
  return {
    upstream_id: item.upstream_id,
    group: item.group,
    model: item.model,
    branch,
    contract: item.contracts?.[branch] ?? '',
    revision: old?.revision ?? 0,
    plugin: item.plugin ?? old?.plugin ?? '',
    plugin_version: item.plugin_version ?? old?.plugin_version ?? '',
    sha256: item.sha256 ?? old?.sha256 ?? '',
    protocol:
      old?.protocol &&
      (!item.protocols?.length || item.protocols.includes(old.protocol))
        ? old.protocol
        : (item.protocols?.[0] ?? ''),
    bind: false,
    install: false,
    enabled: true,
    evidence: '',
  }
}

// Read-only details may share a result. Each approval and explicit reload
// needs its own comparison, even if the report fingerprint did not change.
export function useTaskFormulaComparison(row?: TaskPriceRow, review?: number) {
  const key = row && {
    upstream_id: row.upstream_id,
    group: row.group,
    channel_id: row.channel_id,
    model: row.model,
  }
  return useQuery({
    queryKey: ['price-sync', 'formula-comparison', key, review],
    queryFn: key ? ({ signal }) => compareTaskPrices(key, signal) : skipToken,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
}
