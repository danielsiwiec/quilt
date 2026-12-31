import { useEffect, useRef, useState, type PointerEvent } from 'react'
import { ChevronDown, ChevronUp, GripVertical, RotateCcw } from 'lucide-react'
import type { HomeLayout } from '../home'

type Drag = {
    pointer: number
    from: number
    order: string
    start: number
    rects: DOMRect[]
}

// Keep the DOM in its original order until release. Shift each neighbor
// when the dragged edge crosses its midpoint, including rows with wrapped text.
function position({ from, start, rects }: Drag, y: number) {
    const row = rects[from]
    const offset = Math.max(
        rects[0].top - row.top,
        Math.min(y + window.scrollY - start, rects[rects.length - 1].bottom - row.bottom),
    )
    let to = from
    if (offset < 0) {
        while (to > 0 && row.top + offset < rects[to - 1].top + rects[to - 1].height / 2) to--
    } else {
        while (
            to < rects.length - 1 &&
            row.bottom + offset > rects[to + 1].top + rects[to + 1].height / 2
        )
            to++
    }
    return { to, offset }
}

export function HomeShelves({ rows, save, custom, temporary }: HomeLayout) {
    const list = useRef<HTMLOListElement>(null)
    const pointerY = useRef(0)
    const [drag, setDrag] = useState<Drag>()
    const [preview, setPreview] = useState({ to: 0, offset: 0 })
    const [announcement, announce] = useState('')
    const order = JSON.stringify(rows.map((row) => row.id))

    function move(from: number, to: number, button?: HTMLButtonElement) {
        if (from === to) return
        const next = [...rows]
        const [shelf] = next.splice(from, 1)
        next.splice(to, 0, shelf)
        save(next)
        announce(`${shelf.label} moved to position ${to + 1} of ${rows.length}.`)
        if (button) {
            // Moving a focused element can blur it. Keep arrow controls reachable
            // for consecutive moves and switch direction at the ends of the list.
            requestAnimationFrame(() => {
                const row = button.closest('li')
                if (button.disabled)
                    row?.querySelector<HTMLButtonElement>('button:enabled')?.focus({
                        preventScroll: true,
                    })
                else button.focus({ preventScroll: true })
                row?.scrollIntoView({ block: 'nearest' })
            })
        }
    }

    function start(e: PointerEvent, from: number) {
        if (!e.isPrimary || e.button !== 0 || drag) return
        e.currentTarget.setPointerCapture(e.pointerId)
        pointerY.current = e.clientY
        setPreview({ to: from, offset: 0 })
        setDrag({
            pointer: e.pointerId,
            from,
            order,
            start: e.clientY + window.scrollY,
            rects: Array.from(list.current!.children, (child) => child.getBoundingClientRect()),
        })
    }

    useEffect(() => {
        if (!drag) return
        if (order !== drag.order) {
            setDrag(undefined)
            return
        }
        const root = getComputedStyle(document.documentElement)
        const top = parseFloat(root.scrollPaddingTop) + 36
        const bottom = window.innerHeight - parseFloat(root.scrollPaddingBottom) - 36
        let frame: number
        const update = () => {
            const y = pointerY.current
            const distance = y < top ? y - top : y > bottom ? y - bottom : 0
            if (distance && Math.abs(y + window.scrollY - drag.start) > 4)
                window.scrollBy(0, Math.max(-12, Math.min(12, distance / 3)))
            const next = position(drag, y)
            setPreview((old) => (old.offset === next.offset ? old : next))
            frame = requestAnimationFrame(update)
        }
        const cancel = () => setDrag(undefined)
        const escape = (e: KeyboardEvent) => {
            if (e.key === 'Escape') cancel()
        }
        frame = requestAnimationFrame(update)
        window.addEventListener('keydown', escape)
        window.addEventListener('resize', cancel)
        return () => {
            cancelAnimationFrame(frame)
            window.removeEventListener('keydown', escape)
            window.removeEventListener('resize', cancel)
        }
    }, [drag, order])

    function shift(i: number) {
        if (!drag) return
        const { from, rects } = drag
        if (i === from) return preview.offset
        if (i > from && i <= preview.to) return -rects[from].height
        if (i < from && i >= preview.to) return rects[from].height
    }

    return (
        <>
            <p className="order-hint">
                Drag a handle or use the arrows to reorder shelves.
                {rows.some((row) => row.empty) && ' Empty shelves stay hidden on Home.'}
            </p>
            <ol
                className="home-order"
                ref={list}
                role="list"
                aria-label="Home shelf order"
                onPointerMove={(e) => {
                    if (drag?.pointer === e.pointerId) pointerY.current = e.clientY
                }}
                onPointerUp={(e) => {
                    if (drag?.pointer !== e.pointerId) return
                    if (order === drag.order) move(drag.from, position(drag, e.clientY).to)
                    setDrag(undefined)
                }}
                onLostPointerCapture={(e) => {
                    if (drag?.pointer === e.pointerId) setDrag(undefined)
                }}
                onPointerCancel={() => setDrag(undefined)}
            >
                {rows.map(({ id, label, view, empty }, i) => (
                    <li
                        key={id}
                        className={drag?.from === i ? 'lifted' : undefined}
                        style={{ transform: drag ? `translateY(${shift(i) || 0}px)` : undefined }}
                    >
                        <span
                            className="shelf-grip"
                            aria-hidden="true"
                            onPointerDown={(e) => start(e, i)}
                        >
                            <GripVertical size={19} />
                        </span>
                        <span className="order-label">
                            <strong>{label}</strong>
                            {empty ? <small>Empty</small> : view === 'genre' && <small>Genre</small>}
                        </span>
                        <button
                            className="icon"
                            aria-label={`Move ${label} up`}
                            disabled={i === 0}
                            onClick={(e) => move(i, i - 1, e.currentTarget)}
                        >
                            <ChevronUp size={20} />
                        </button>
                        <button
                            className="icon"
                            aria-label={`Move ${label} down`}
                            disabled={i === rows.length - 1}
                            onClick={(e) => move(i, i + 1, e.currentTarget)}
                        >
                            <ChevronDown size={20} />
                        </button>
                    </li>
                ))}
            </ol>
            <div className="section-title order-footer">
                {temporary ? (
                    <p className="settings-foot" role="alert">
                        Storage is unavailable. This order lasts until you reload.
                    </p>
                ) : (
                    <p className="settings-foot">Saved on this device.</p>
                )}
                <button
                    className="text-link"
                    disabled={!custom}
                    onClick={() => {
                        save([])
                        announce('Default shelf order restored.')
                    }}
                >
                    <RotateCcw size={15} /> Reset order
                </button>
            </div>
            <span className="visually-hidden" role="status">
                {announcement}
            </span>
        </>
    )
}
