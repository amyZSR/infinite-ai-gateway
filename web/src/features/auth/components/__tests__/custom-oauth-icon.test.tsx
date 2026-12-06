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
import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { OAuthProviders } from '../oauth-providers'

function renderGoogleButton(icon: string) {
  render(
    <OAuthProviders
      status={{
        custom_oauth_providers: [
          {
            id: 1,
            name: 'Google',
            slug: 'google',
            icon,
            client_id: 'client-id',
            authorization_endpoint:
              'https://accounts.google.com/o/oauth2/v2/auth',
            scopes: 'openid email profile',
          },
        ],
      }}
    />
  )
  return screen.getByRole('button', { name: 'Continue with Google' })
}

describe('custom OAuth provider icon on the sign-in button', () => {
  it('shows the image when the icon setting is a path on the site', () => {
    const button = renderGoogleButton('/brand/google.svg')

    expect(within(button).getByRole('presentation')).toHaveAttribute(
      'src',
      '/brand/google.svg'
    )
  })

  it('shows no image when the icon setting is a preset name', () => {
    const button = renderGoogleButton('github')

    expect(within(button).queryByRole('presentation')).toBeNull()
  })

  it('removes the image and keeps the label when the image does not load', () => {
    const button = renderGoogleButton('https://cdn.example.com/google.svg')

    fireEvent.error(within(button).getByRole('presentation'))

    expect(within(button).queryByRole('presentation')).toBeNull()
    expect(button).toHaveAccessibleName('Continue with Google')
  })
})
