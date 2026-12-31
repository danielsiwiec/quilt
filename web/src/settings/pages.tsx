import type { ComponentType } from 'react'
import {
    BookOpenText,
    BookMarked,
    CircleArrowDown,
    House,
    KeyRound,
    LibraryBig,
    Mail,
    Palette,
    Rss,
} from 'lucide-react'
export const areas: {
    label: string
    pages: [string, string, ComponentType<{ size: number }>, string][]
}[] = [
    {
        label: 'Preferences',
        pages: [
            ['reader', 'Reader', BookOpenText, 'EPUB typography, page colors and controls'],
            ['appearance', 'Appearance', Palette, 'App theme, cover sizes and ratings'],
            ['home', 'Home shelves', House, 'Reorder the rows on Home'],
            ['offline', 'Offline reading', CircleArrowDown, 'Downloads and device storage'],
        ],
    },
    {
        label: 'Collection',
        pages: [
            ['library', 'Library', LibraryBig, 'Catalog, scans and skipped files'],
            ['recipients', 'Recipients', Mail, 'Email destinations and delivery history'],
        ],
    },
    {
        label: 'Connections',
        pages: [
            ['goodreads', 'Goodreads', GoodreadsIcon, 'Ratings, reviews and shelves'],
            ['hardcover', 'Hardcover', BookMarked, 'Genres, reviews and sync'],
            ['opds', 'OPDS & KOReader', Rss, 'Set up a catalog and progress sync'],
            ['api-keys', 'API keys', KeyRound, 'Reader keys and personal access keys'],
        ],
    },
]
function GoodreadsIcon({ size }: { size: number }) {
    return <span aria-hidden="true" className="g-mark" style={{ width: size }} />
}
export const pages = areas.flatMap((a) => a.pages)
export function settingName(section: string) {
    return pages.find((p) => p[0] === section)?.[1]
}
