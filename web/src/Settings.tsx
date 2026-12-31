import { useEffect, useState } from 'react'
import {
    ArrowLeft,
    ArrowRight,
    Check,
    Clock3,
    ChevronRight,
    HardDrive,
    Minus,
    Plus,
    RefreshCw,
} from 'lucide-react'
import { areas, pages } from './settings/pages'
import { DeviceSettings, sizeLabel } from './Email'
import { ReaderSetup, ReaderKeys } from './Connections'
import {
    fitOptions,
    fontOptions,
    spaceOptions,
    fonts,
    lineSpacing,
    preference,
    remember,
    useAppearance,
} from './preferences'
import type { useLibrary } from './library'
import type { DisplayControl, Display } from './display'
import type { HomeLayout } from './home'
import { HomeShelves } from './settings/HomeShelves'
import { Choices, Row, Switch } from './settings/shared'
import { AccessKeys } from './settings/AccessKeys'
import { Goodreads } from './settings/Goodreads'
import { Hardcover } from './settings/Hardcover'
import './settings/settings.css'

type Props = DisplayControl & {
    store: ReturnType<typeof useLibrary>
    section: string
    home: HomeLayout
    go: (view: string) => void
}

export default function Settings({ section, go, store, home, display, change }: Props) {
    const offline = store.status === 'offline'
    const items = store.data?.items || []
    const selected = pages.find((p) => p[0] === section)
    const [active, title] = selected || pages[0]
    const controls = { display, change }
    const close = () => {
        if (history.state?.parent === 'settings') history.back()
        else go('settings')
    }
    return (
        <div className={'settings' + (selected ? ' subpage' : ' overview')}>
            <header className="setting-heading">
                <button className="back-settings" onClick={close}>
                    <ArrowLeft size={17} /> Settings
                </button>
                <h1>Settings</h1>
            </header>
            <div className="setting-layout">
                <nav className="setting-nav" aria-label="Settings">
                    {areas.map(({ label, pages }) => (
                        <div key={label}>
                            <h2>{label}</h2>
                            {pages.map(([id, text, Icon, subtitle]) => (
                                <button
                                    key={id}
                                    aria-current={id === active ? 'page' : undefined}
                                    onClick={() => go('settings/' + id)}
                                >
                                    <Icon size={18} />
                                    <span>
                                        {text}
                                        <small>{subtitle}</small>
                                    </span>
                                    <ChevronRight size={16} />
                                </button>
                            ))}
                        </div>
                    ))}
                </nav>
                <div className="setting-body" key={active}>
                    <h2>{title}</h2>
                    {active === 'reader' && <ReaderSettings />}
                    {active === 'appearance' && <Appearance {...controls} />}
                    {active === 'home' && <HomeShelves {...home} />}
                    {active === 'offline' && <Offline store={store} go={go} />}
                    {active === 'library' && <Library store={store} />}
                    {active === 'opds' && <ReaderSetup manage={() => go('settings/api-keys')} />}
                    {active === 'recipients' && <DeviceSettings offline={offline} items={items} />}
                    {active === 'api-keys' && (
                        <>
                            <ReaderKeys offline={offline} setup={() => go('settings/opds')} />
                            <AccessKeys offline={offline} />
                        </>
                    )}
                    {active === 'goodreads' && <Goodreads {...controls} store={store} />}
                    {active === 'hardcover' && <Hardcover {...controls} store={store} />}
                </div>
            </div>
        </div>
    )
}

function ReaderSettings() {
    const { theme, fontSize, setTheme, setFontSize, font, setFont, spacing, setSpacing, fit, setFit } =
        useAppearance()
    const [immersive, setImmersive] = useState(() => preference('immersive') === 'true')
    return (
        <>
            <section className="setting-card reader-prefs">
                <div
                    className={'type-preview kr-' + theme}
                    style={{
                        fontFamily: fonts[font] || 'serif',
                        fontSize,
                        lineHeight: lineSpacing[spacing],
                    }}
                >
                    <small>Chapter one</small>
                    <div>
                        The little bookshop was still open. A lamp glowed by the window, where a quilt
                        lay folded over the arm of a chair.
                    </div>
                </div>
                <Row title="Page color">
                    <div className="theme-options">
                        {(['paper', 'sepia', 'night'] as const).map((t) => (
                            <button
                                key={t}
                                className={'kr-' + t}
                                aria-pressed={t === theme}
                                onClick={() => setTheme(t)}
                            >
                                {t}
                            </button>
                        ))}
                    </div>
                </Row>
                <Row title="EPUB text size">
                    <div className="font-controls">
                        <button
                            aria-label="Smaller text"
                            disabled={fontSize <= 13}
                            onClick={() => setFontSize(fontSize - 1)}
                        >
                            <Minus size={17} />
                        </button>
                        <button
                            aria-label={fontSize + ' px, reset text size'}
                            onClick={() => setFontSize(19)}
                        >
                            {fontSize} px
                        </button>
                        <button
                            aria-label="Larger text"
                            disabled={fontSize >= 34}
                            onClick={() => setFontSize(fontSize + 1)}
                        >
                            <Plus size={17} />
                        </button>
                    </div>
                </Row>
                <Row title="Typeface">
                    <Choices name="Typeface" value={font} change={setFont} choices={fontOptions} />
                </Row>
                <Row title="Line spacing">
                    <Choices
                        name="Line spacing"
                        value={spacing}
                        change={setSpacing}
                        choices={spaceOptions}
                    />
                </Row>
            </section>
            <section className="setting-card">
                <Row title="PDF and comic size" description="Immersive mode always uses the full width.">
                    <Choices
                        name="PDF and comic size"
                        value={fit}
                        change={setFit}
                        choices={fitOptions}
                    />
                </Row>
                <Switch
                    title="Open in immersive mode"
                    description="Hide the controls until you tap the center of the page."
                    checked={immersive}
                    onChange={(v) => {
                        setImmersive(v)
                        remember('immersive', String(v))
                    }}
                />
            </section>
            <p className="settings-foot">
                Your reading preferences are saved on this device. Printed pages in PDFs and comics keep
                their original typography.
            </p>
        </>
    )
}

function Appearance({ display, change }: DisplayControl) {
    const modes: [Display['mode'], string][] = [
        ['day', 'Paper'],
        ['night', 'Dark'],
        ['system', 'System'],
    ]
    return (
        <>
            <section className="setting-card">
                <h3>App theme</h3>
                <div className="theme-picker">
                    {modes.map(([id, label]) => (
                        <button
                            key={id}
                            aria-pressed={display.mode === id}
                            onClick={() => change({ mode: id })}
                        >
                            <span className={'mini-theme ' + id}>
                                <i />
                                <i />
                                <i />
                            </span>
                            <span>
                                {label}
                                {display.mode === id && <Check size={15} />}
                            </span>
                        </button>
                    ))}
                </div>
                <p>Choose a theme for the library. The reader has its own page colors.</p>
            </section>
            <section className="setting-card">
                <Row title="Cover size">
                    <Choices
                        name="Cover size"
                        value={display.density}
                        choices={[
                            ['compact', 'Small'],
                            ['roomy', 'Large'],
                        ]}
                        change={(density) => change({ density })}
                    />
                </Row>
                <Switch
                    title="Show ratings on shelves"
                    checked={display.showRatings}
                    onChange={(showRatings) => change({ showRatings })}
                />
                <Row
                    title="Preferred rating"
                    description="Use the library rating if a match is unavailable."
                >
                    <select
                        aria-label="Preferred rating"
                        value={display.source}
                        onChange={(e) => change({ source: e.target.value as Display['source'] })}
                    >
                        <option value="hardcover">Hardcover</option>
                        <option value="goodreads">Goodreads</option>
                        <option value="library">Library</option>
                    </select>
                </Row>
            </section>
            <p className="settings-foot">Appearance is saved on this device.</p>
        </>
    )
}

function Library({ store }: { store: Props['store'] }) {
    const items = store.data?.items || []
    const skipped = store.data?.unreadableEPUBs || []
    return (
        <>
            <section className="setting-card">
                <div className="section-title">
                    <h3>{items.length.toLocaleString()} titles</h3>
                    <span className="status-dot">
                        {store.status === 'offline'
                            ? 'Offline'
                            : store.status === 'ready'
                              ? 'Connected'
                              : 'Connecting…'}
                    </span>
                </div>
                <div className="setting-stats">
                    {['book', 'magazine', 'comic'].map((k) => (
                        <div key={k}>
                            <b>{items.filter((b) => b.kind === k).length}</b>
                            {k === 'magazine' ? 'Magazines' : k === 'comic' ? 'Comics' : 'Books'}
                        </div>
                    ))}
                </div>
                <p>
                    Quilt watches your folders for changes. New books, magazines and comics appear
                    automatically.
                </p>
                <button
                    className="secondary"
                    disabled={store.busy || store.status !== 'ready'}
                    onClick={() => void store.rescan()}
                >
                    <RefreshCw size={16} className={store.busy ? 'rotate' : ''} />
                    {store.busy ? 'Scanning…' : 'Refresh library'}
                </button>
            </section>
            {skipped.length > 0 && (
                <section className="setting-card">
                    <h3>
                        {skipped.length} unreadable EPUB{skipped.length === 1 ? '' : 's'} skipped
                    </h3>
                    <ul>
                        {skipped.map((title, i) => (
                            <li key={i}>{title}</li>
                        ))}
                    </ul>
                    <p>Quilt will try again as soon as you replace the damaged file.</p>
                </section>
            )}
        </>
    )
}
function Offline({ store, go }: Pick<Props, 'store' | 'go'>) {
    const saved = (store.data?.items || []).filter(store.isSaved)
    const recent = (store.data?.items || []).filter(store.cachedUntil)
    const offline = [...saved, ...recent]
    const [space, setSpace] = useState<StorageEstimate>()
    useEffect(() => {
        navigator.storage
            ?.estimate?.()
            .then(setSpace)
            .catch(() => {})
    }, [saved.length, recent.length])
    return (
        <>
            <section className="setting-card">
                <h3>On this device</h3>
                <Row
                    title={
                        offline.length + (offline.length === 1 ? ' title offline' : ' titles offline')
                    }
                    description={
                        sizeLabel(offline.reduce((sum, b) => sum + b.bytes, 0)) + ' in original files'
                    }
                >
                    <button className="secondary" onClick={() => go('offline')}>
                        View offline
                        <ArrowRight size={15} />
                    </button>
                </Row>
                <Row
                    title={recent.length + ' recently opened'}
                    description="Fully loaded titles stay on this device for seven days after you last open them."
                >
                    <Clock3 size={18} />
                </Row>
                {space?.quota && space.usage !== undefined ? (
                    <Row
                        title="Site storage"
                        description={
                            sizeLabel(space.usage) +
                            ' used of ' +
                            sizeLabel(space.quota) +
                            ' available to this site, including caches.'
                        }
                    >
                        <HardDrive size={18} />
                    </Row>
                ) : null}
                <p>
                    Choose Save offline to keep a title beyond seven days or to download every page of a
                    comic. Saved copies stay until you remove them or the device clears site data.
                </p>
            </section>
            <section className="setting-card">
                <h3>On iPhone and iPad</h3>
                <p>
                    Open Quilt in Safari and choose Share → Add to Home Screen. Launch the installed app
                    online, then check Saved offline inside that app before disconnecting.
                </p>
            </section>
        </>
    )
}
