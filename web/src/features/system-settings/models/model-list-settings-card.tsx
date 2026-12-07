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
import { zodResolver } from '@hookform/resolvers/zod'
import { useEffect } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { JsonCodeEditor } from '@/components/json-code-editor'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'

import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const BADGE_TONES = new Set(['neutral', 'info', 'success', 'warning'])
const BADGE_MAX_CHARS = 12

const badgesExample = JSON.stringify(
  {
    'deepseek-v4.1-flash': { text: 'Free now', tone: 'success' },
    'gpt-5': { text: 'Pro Only', tone: 'info' },
  },
  null,
  2
)

// The same rules as the server: DeepSeek Harness shows a badge text of one
// line, 1 to 12 characters (counted as code points, which is stricter than
// its grapheme count), without control characters.
function isBadgeLine(value: unknown): boolean {
  if (typeof value !== 'string' || value.trim() === '') return false
  if ([...value].length > BADGE_MAX_CHARS) return false
  return !/\p{Cc}/u.test(value)
}

function isBadgeText(text: unknown): boolean {
  if (typeof text === 'string') return isBadgeLine(text)
  if (typeof text !== 'object' || text === null || Array.isArray(text)) {
    return false
  }
  const byLanguage = Object.entries(text)
  return (
    Object.hasOwn(text, 'en') &&
    byLanguage.every(
      ([language, line]) =>
        language !== '' &&
        language === language.toLowerCase() &&
        isBadgeLine(line)
    )
  )
}

function isBadge(badge: unknown): boolean {
  if (typeof badge !== 'object' || badge === null || Array.isArray(badge)) {
    return false
  }
  const entry = badge as { text?: unknown; tone?: unknown }
  const toneValid =
    entry.tone === undefined ||
    entry.tone === '' ||
    (typeof entry.tone === 'string' && BADGE_TONES.has(entry.tone))
  return isBadgeText(entry.text) && toneValid
}

const schema = z.object({
  display_name_enabled: z.boolean(),
  deepseek_native_enabled: z.boolean(),
  badges: z.string().superRefine((value, ctx) => {
    const trimmed = value.trim()
    if (!trimmed) return
    let parsed: unknown
    try {
      parsed = JSON.parse(trimmed)
    } catch {
      ctx.addIssue({ code: 'custom', message: 'Invalid JSON format' })
      return
    }
    if (
      typeof parsed !== 'object' ||
      parsed === null ||
      Array.isArray(parsed) ||
      Object.keys(parsed).some((name) => name.trim() === '')
    ) {
      ctx.addIssue({
        code: 'custom',
        message:
          'Model badges must be a JSON object that maps model names to badges',
      })
      return
    }
    if (!Object.values(parsed).every(isBadge)) {
      ctx.addIssue({
        code: 'custom',
        message:
          'Each badge needs a text of 1 to 12 characters on one line, or such texts by lowercase language code including en, and a tone of neutral, info, success or warning',
      })
    }
  }),
})

type ModelListSettingsFormValues = z.infer<typeof schema>

const OPTION_KEYS = {
  display_name_enabled: 'model_list_setting.display_name_enabled',
  deepseek_native_enabled: 'model_list_setting.deepseek_native_enabled',
  badges: 'model_list_setting.badges',
} as const

// The server stores an empty badge list as {}.
function normalizeBadges(value: string) {
  return value.trim() || '{}'
}

type ModelListSettingsCardProps = {
  defaultValues: ModelListSettingsFormValues
}

export function ModelListSettingsCard(props: ModelListSettingsCardProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const form = useForm<ModelListSettingsFormValues>({
    resolver: zodResolver(schema),
    defaultValues: props.defaultValues,
  })

  useEffect(() => {
    form.reset(props.defaultValues)
  }, [props.defaultValues, form])

  const onSubmit = async (values: ModelListSettingsFormValues) => {
    const saved = {
      ...props.defaultValues,
      badges: normalizeBadges(props.defaultValues.badges),
    }
    const next = { ...values, badges: normalizeBadges(values.badges) }
    const updates = (
      Object.keys(OPTION_KEYS) as Array<keyof typeof OPTION_KEYS>
    ).filter((field) => next[field] !== saved[field])

    if (updates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }

    for (const field of updates) {
      await updateOption.mutateAsync({
        key: OPTION_KEYS[field],
        value: next[field],
      })
    }
  }

  return (
    <SettingsSection title={t('Model List')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />
          <FormField
            control={form.control}
            name='display_name_enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>
                    {t('Show the group ratio in model names')}
                  </FormLabel>
                  <FormDescription>
                    {t(
                      "Each model of the /v1/models list gets a name with the group ratio of the caller's API key, such as gpt-5 · x0.065. Some clients send this name back as the model ID, so check the clients your users run before turning it on."
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />

          <FormField
            control={form.control}
            name='deepseek_native_enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>
                    {t('DeepSeek-format model list at /models')}
                  </FormLabel>
                  <FormDescription>
                    {t(
                      "Requests for /models that carry an API key get the model list in DeepSeek's format, which DeepSeek Harness reads: the models that support the Anthropic Messages API, named with the group ratio, with the badges below. Browsers still get the console's Models page."
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />

          <FormField
            control={form.control}
            name='badges'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Model badges')}</FormLabel>
                <FormControl>
                  <JsonCodeEditor
                    value={field.value}
                    onChange={(value) => field.onChange(value)}
                    name={field.name}
                    onBlur={field.onBlur}
                    textareaRef={field.ref}
                    placeholder={`${t('Example:')}\n${badgesExample}`}
                    heightClassName='h-40 min-h-40 max-h-40'
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    "DeepSeek Harness shows a badge next to a model's name in the DeepSeek-format list. Map each model name to a text of 1 to 12 characters, or such texts by lowercase language code including en, and a tone: neutral, info, success or warning. Models without a badge show none."
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
