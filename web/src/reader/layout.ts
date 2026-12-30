import { clamp } from './view'

// Only nearby pages are mounted. Prefix offsets let jumps across hundreds of
// unmeasured pages stay cheap and stable when their true dimensions arrive.
export function layout(count: number, width: number, ratios: Map<number, number>, gap: number) {
  const fallback = ratios.values().next().value ?? 1.42
  const offsets = [0]
  for (let page = 1; page <= count; page++) {
    // WebKit floors scrollTop. Use integral page edges so a jump to page n
    // never lands fractionally inside n-1 and traps the Next button.
    const height = Math.max(1, Math.round((ratios.get(page) ?? fallback) * width))
    offsets.push(offsets[page - 1] + height + gap)
  }

  function locate(y: number) {
    let low = 0,
      high = count
    while (low + 1 < high) {
      const mid = (low + high) >> 1
      if (offsets[mid] <= y) low = mid
      else high = mid
    }
    return { page: low + 1, offset: clamp((y - offsets[low]) / (offsets[low + 1] - offsets[low]), 0, 1) }
  }

  function top(page: number, offset = 0) {
    const index = clamp(page, 1, count) - 1
    return offsets[index] + (offsets[index + 1] - offsets[index]) * offset
  }

  return { locate, top, width, height: offsets[count] - gap }
}
