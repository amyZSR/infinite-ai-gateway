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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { ModelListSettingsCard } from '../model-list-settings-card'

function ModelListFixture(props: { badges: string }) {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  return (
    <SettingsPageProvider actionsContainer={actions}>
      <div ref={setActions} />
      <ModelListSettingsCard
        defaultValues={{
          display_name_enabled: false,
          deepseek_native_enabled: false,
          badges: props.badges,
        }}
      />
    </SettingsPageProvider>
  )
}

function renderModelListSettings(badges = '{}') {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <ModelListFixture badges={badges} />
    </QueryClientProvider>
  )
  return userEvent.setup()
}

function setBadges(value: string) {
  fireEvent.input(screen.getByRole('textbox', { name: 'Model badges' }), {
    target: { value },
  })
}

afterEach(() => vi.restoreAllMocks())

describe('Model list settings', () => {
  it('saves only the switch that was turned on', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderModelListSettings()

    await user.click(
      screen.getByRole('switch', {
        name: 'DeepSeek-format model list at /models',
      })
    )
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
    expect(request.mock.calls[0][1]).toEqual({
      key: 'model_list_setting.deepseek_native_enabled',
      value: true,
    })
  })

  it('refuses a badge text longer than 12 characters without saving', async () => {
    const request = vi.spyOn(api, 'put')
    const user = renderModelListSettings()

    setBadges('{"gpt-5":{"text":"Available today","tone":"success"}}')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    expect(
      await screen.findByText(
        'Each badge needs a text of 1 to 12 characters on one line, or such texts by lowercase language code including en, and a tone of neutral, info, success or warning'
      )
    ).toBeInTheDocument()
    expect(request).not.toHaveBeenCalled()
  })

  it('refuses badges given as a list instead of by model name', async () => {
    const request = vi.spyOn(api, 'put')
    const user = renderModelListSettings()

    setBadges('[{"text":"Pro Only"}]')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    expect(
      await screen.findByText(
        'Model badges must be a JSON object that maps model names to badges'
      )
    ).toBeInTheDocument()
    expect(request).not.toHaveBeenCalled()
  })

  it('saves badges by language and saves a cleared list as {}', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = renderModelListSettings('{"gpt-5":{"text":"Pro Only"}}')
    const byLanguage =
      '{"deepseek-chat":{"text":{"en":"Free now","zh":"限免"},"tone":"success"}}'

    setBadges(byLanguage)
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))

    setBadges('')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() => expect(request).toHaveBeenCalledTimes(2))

    expect(request.mock.calls.map((call) => call[1])).toEqual([
      { key: 'model_list_setting.badges', value: byLanguage },
      { key: 'model_list_setting.badges', value: '{}' },
    ])
  })
})
