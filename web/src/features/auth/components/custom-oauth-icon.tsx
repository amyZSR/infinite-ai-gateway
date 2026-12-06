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
import { useState, type ReactNode } from 'react'

import { cn } from '@/lib/utils'

type CustomOAuthIconProps = {
  icon?: string
  className?: string
  fallback?: ReactNode
}

// A path on this site or an http(s) address. Other icon settings, such as the
// names the provider presets fill in, are never requested as images.
const IMAGE_ADDRESS = /^(?:https?:\/\/|\/(?!\/))/i

/**
 * The image set as a custom OAuth provider's icon. Shows the fallback when the
 * setting is not an image address or the image does not load.
 */
export function CustomOAuthIcon(props: CustomOAuthIconProps) {
  const [failedSrc, setFailedSrc] = useState('')
  const src = props.icon?.trim() ?? ''
  if (!IMAGE_ADDRESS.test(src) || src === failedSrc) {
    return props.fallback ?? null
  }
  return (
    <img
      src={src}
      alt=''
      draggable={false}
      referrerPolicy='no-referrer'
      className={cn(
        'h-4 w-4 shrink-0 rounded-sm object-contain',
        props.className
      )}
      onError={() => setFailedSrc(src)}
    />
  )
}
