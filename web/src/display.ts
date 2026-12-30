import { useLayoutEffect, useState } from 'react'
import { preference, remember } from './preferences'

export type Display = {
  mode: 'day' | 'night' | 'system'
  density: 'roomy' | 'compact'
  showRatings: boolean
  source: 'hardcover' | 'goodreads' | 'library'
  hardcover: boolean
  goodreads: boolean
}
export type DisplayControl = { display: Display; change: (next: Partial<Display>) => void }

function stored(): Display {
  const mode = preference('appTheme')
  const source = preference('ratingSource')
  return {
    mode: mode === 'night' || mode === 'system' ? mode : 'day',
    density: preference('density') === 'compact' ? 'compact' : 'roomy',
    showRatings: preference('showRatings') !== 'false',
    source: source === 'goodreads' || source === 'library' ? source : 'hardcover',
    hardcover: preference('hardcover') !== 'false',
    goodreads: preference('goodreads') !== 'false',
  }
}

export function useDisplay(): DisplayControl {
  const [display, set] = useState(stored)
  useLayoutEffect(() => {
    const media = matchMedia('(prefers-color-scheme: dark)')
    const apply = () => {
      const night = display.mode === 'system' ? media.matches : display.mode === 'night'
      document.documentElement.dataset.theme = night ? 'night' : 'day'
      document.documentElement.dataset.density = display.density
      document.documentElement.dataset.ratings = display.showRatings ? 'on' : 'off'
      document
        .querySelector('meta[name="theme-color"]')
        ?.setAttribute('content', night ? '#1d1d1b' : '#fcf8ef')
    }
    apply()
    media.addEventListener('change', apply)
    return () => media.removeEventListener('change', apply)
  }, [display])
  return {
    display,
    change(patch) {
      const next = { ...display, ...patch }
      remember('appTheme', next.mode)
      remember('density', next.density)
      remember('showRatings', String(next.showRatings))
      remember('ratingSource', next.source)
      remember('hardcover', String(next.hardcover))
      remember('goodreads', String(next.goodreads))
      set(next)
    },
  }
}
