import { useEffect, useState } from 'react'
import { X } from 'lucide-react'

// An installed app can live for days without closing its last tab. Offer a
// controlled upgrade when the full offline shell has finished installing.
export function Updates({ idle, settings }: { idle: boolean; settings: boolean }) {
    const [worker, setWorker] = useState<ServiceWorker>()
    const [later, defer] = useState(false)
    const [updating, setUpdating] = useState(false)
    useEffect(() => {
        if (!import.meta.env.PROD || !('serviceWorker' in navigator)) return
        let registration: ServiceWorkerRegistration | undefined
        let lastCheck = Date.now()
        function watch() {
            const installing = registration?.installing
            if (registration?.waiting && navigator.serviceWorker.controller)
                setWorker(registration.waiting)
            if (!installing) return
            installing.addEventListener('statechange', () => {
                if (installing.state === 'installed' && navigator.serviceWorker.controller) {
                    setWorker(installing)
                    defer(false)
                }
                if (installing.state === 'activated' || installing.state === 'redundant')
                    setWorker((previous) => (previous === installing ? undefined : previous))
            })
        }
        function onWake() {
            if (!document.hidden && Date.now() - lastCheck > 3600_000) {
                lastCheck = Date.now()
                void registration?.update().catch(() => {})
            }
        }
        void navigator.serviceWorker
            .register('/sw.js')
            .then((r) => {
                registration = r
                watch()
                r.addEventListener('updatefound', watch)
                document.addEventListener('visibilitychange', onWake)
            })
            .catch(() => {})
        return () => {
            registration?.removeEventListener('updatefound', watch)
            document.removeEventListener('visibilitychange', onWake)
        }
    }, [])
    if (!worker || !idle || (later && !settings)) return null
    function update() {
        if (!worker || updating) return
        setUpdating(true)
        navigator.serviceWorker.addEventListener('controllerchange', () => location.reload(), {
            once: true,
        })
        if (worker.state === 'activated') location.reload()
        else worker.postMessage('activate-update')
    }
    return (
        <div className="toast app-update" role="status">
            <span>Update available</span>
            <button disabled={updating} onClick={update}>
                {updating ? 'Updating…' : 'Reload'}
            </button>
            {!settings && (
                <button aria-label="Remind me later" onClick={() => defer(true)}>
                    <X size={16} />
                </button>
            )}
        </div>
    )
}
