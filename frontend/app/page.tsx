'use client'

import { FormEvent, PointerEvent, useCallback, useEffect, useRef, useState } from 'react'
import Link from 'next/link'
import { useRouter } from 'next/navigation'
import { authErrorMessage } from '../lib/auth-errors'
import { useSession } from '../lib/session'
import { monitorsApi, smileyApi, type Monitor, type MonitorCheck } from '../lib/api'

function MonitorFavicon({ monitor }: { monitor: Monitor }) {
  const [failedUrl, setFailedUrl] = useState<string | null>(null)
  const faviconUrl = monitor.favicon_data && monitor.favicon_type.startsWith('image/')
    ? `data:${monitor.favicon_type};base64,${monitor.favicon_data}`
    : '/default-favicon.svg'

  const showFallback = failedUrl === faviconUrl

  return (
    <img
      className="monitor-favicon"
      src={showFallback ? '/default-favicon.svg' : faviconUrl}
      alt=""
      aria-hidden="true"
      loading="lazy"
      onError={() => setFailedUrl(faviconUrl)}
    />
  )
}

function AvailabilityChart({ checks }: { checks: MonitorCheck[] }) {
  if (checks.length === 0) return <span className="monitor-chart-empty">График появится после первой проверки</span>
  const width = 180
  const bucketSize = Math.ceil(checks.length / width)
  const buckets = Array.from({ length: Math.ceil(checks.length / bucketSize) }, (_, index) => checks.slice(index * bucketSize, (index + 1) * bucketSize))
  const step = width / buckets.length
  return <svg className="availability-chart" viewBox={`0 0 ${width} 24`} role="img" aria-label="Доступность за последние 24 часа">
    {buckets.map((bucket, index) => {
      const latest = bucket[bucket.length - 1]
      const available = bucket.every((check) => check.available)
      return <rect key={latest.id} x={index * step} y="2" width={Math.max(step - 1, 1)} height="20" rx="2" fill={available ? '#16a36a' : '#dc3545'}><title>{new Date(latest.checked_at).toLocaleString()} — {available ? 'Доступен' : 'Есть недоступные проверки'}</title></rect>
    })}
  </svg>
}

function responseDescription(statusCode: number) {
  const descriptions: Record<number, string> = {
    200: 'OK',
    201: 'Создано',
    202: 'Принято',
    204: 'Нет содержимого',
    301: 'Перемещено навсегда',
    302: 'Временное перенаправление',
    304: 'Не изменялось',
    400: 'Некорректный запрос',
    401: 'Требуется авторизация',
    403: 'Доступ запрещён',
    404: 'Не найдено',
    408: 'Время ожидания истекло',
    429: 'Слишком много запросов',
    500: 'Внутренняя ошибка сервера',
    502: 'Ошибка шлюза',
    503: 'Сервис недоступен',
    504: 'Шлюз не отвечает',
  }
  return descriptions[statusCode] ?? 'Неизвестный код ответа'
}

export default function HomePage() {
  const router = useRouter()
  const session = useSession()
  const [error, setError] = useState('')
  const [pending, setPending] = useState(false)
  const [monitorPending, setMonitorPending] = useState(false)
  const [monitorError, setMonitorError] = useState('')
  const [monitors, setMonitors] = useState<Monitor[]>([])
  const [checkHistory, setCheckHistory] = useState<Record<number, MonitorCheck[]>>({})
  const [isFullscreen, setIsFullscreen] = useState(false)
  const [monitorFormOpen, setMonitorFormOpen] = useState(false)
  const [editingMonitor, setEditingMonitor] = useState<Monitor | null>(null)
  const [deletingMonitor, setDeletingMonitor] = useState<Monitor | null>(null)
  const [smileyPosition, setSmileyPosition] = useState({ x: 24, y: 24 })
  const [smileyValue, setSmileyValue] = useState<number | null>(null)
  const [smileyDiameter, setSmileyDiameter] = useState(56)
  const [smileyPositionPinned, setSmileyPositionPinned] = useState(false)
  const [smileyPositionLoaded, setSmileyPositionLoaded] = useState(false)
  const [smileySettingsOpen, setSmileySettingsOpen] = useState(false)
  const [smileySettingsPosition, setSmileySettingsPosition] = useState({ x: 0, y: 0 })
  const smileyDrag = useRef<{ offsetX: number; offsetY: number } | null>(null)

  useEffect(() => {
    let savedPosition: { x: number; y: number } | null = null
    let savedDiameter: number | null = null
    let savedPositionPinned = false
    try {
      const stored = localStorage.getItem('uptimeapp-smiley-position')
      const storedDiameter = localStorage.getItem('uptimeapp-smiley-diameter')
      if (storedDiameter) {
        const diameter = Number(storedDiameter)
        if (Number.isFinite(diameter) && diameter >= 40 && diameter <= 120) savedDiameter = diameter
      }
      if (stored) {
        const parsed: unknown = JSON.parse(stored)
        if (typeof parsed === 'object' && parsed !== null && 'x' in parsed && 'y' in parsed && typeof parsed.x === 'number' && typeof parsed.y === 'number') {
          savedPosition = { x: parsed.x, y: parsed.y }
          savedPositionPinned = true
        }
      }
    } catch {
      // Use the default position if browser storage is unavailable or invalid.
    }
    const timeout = window.setTimeout(() => {
      if (savedDiameter !== null) setSmileyDiameter(savedDiameter)
      if (savedPositionPinned) setSmileyPositionPinned(true)
      setSmileyPosition(savedPosition
        ? { x: Math.max(0, Math.min(window.innerWidth - (savedDiameter ?? 56), savedPosition.x)), y: Math.max(0, Math.min(window.innerHeight - (savedDiameter ?? 56), savedPosition.y)) }
        : { x: Math.max(16, window.innerWidth - 88), y: Math.max(16, window.innerHeight - 88) })
      setSmileyPositionLoaded(true)
    }, 0)
    return () => window.clearTimeout(timeout)
  }, [])

  useEffect(() => {
    if (!smileyPositionLoaded) return
    try {
      if (smileyPositionPinned) {
        localStorage.setItem('uptimeapp-smiley-position', JSON.stringify(smileyPosition))
      } else {
        localStorage.removeItem('uptimeapp-smiley-position')
      }
    } catch {
      // Keep the current position usable if browser storage is unavailable.
    }
  }, [smileyDiameter, smileyPosition, smileyPositionLoaded, smileyPositionPinned])

  useEffect(() => {
    if (!smileyPositionLoaded) return
    try {
      localStorage.setItem('uptimeapp-smiley-diameter', String(smileyDiameter))
    } catch {
      // Keep the current diameter usable if browser storage is unavailable.
    }
  }, [smileyDiameter, smileyPositionLoaded])

  function moveSmiley(event: PointerEvent<HTMLButtonElement>) {
    if (!smileyDrag.current) return
    setSmileyPosition({
      x: Math.max(0, Math.min(window.innerWidth - smileyDiameter, event.clientX - smileyDrag.current.offsetX)),
      y: Math.max(0, Math.min(window.innerHeight - smileyDiameter, event.clientY - smileyDrag.current.offsetY)),
    })
  }

  const loadMonitors = useCallback(async () => {
    const result = await monitorsApi.list()
    setMonitors(result)
    const histories = await Promise.all(result.map(async (monitor) => [monitor.id, await monitorsApi.checks(monitor.id)] as const))
    setCheckHistory(Object.fromEntries(histories))
  }, [])

  useEffect(() => {
    if (session.status === 'anonymous') router.replace('/login')
  }, [router, session.status])

  useEffect(() => {
    const updateFullscreen = () => setIsFullscreen(Boolean(document.fullscreenElement))
    document.addEventListener('fullscreenchange', updateFullscreen)
    return () => document.removeEventListener('fullscreenchange', updateFullscreen)
  }, [])

  async function toggleFullscreen() {
    try {
      if (document.fullscreenElement) await document.exitFullscreen()
      else await document.documentElement.requestFullscreen()
    } catch {
      // Fullscreen may be unavailable or denied by the browser.
    }
  }

  useEffect(() => {
    if (session.status !== 'authenticated') return
    const interval = window.setInterval(() => { void loadMonitors().catch(() => {}) }, 10_000)
    return () => window.clearInterval(interval)
  }, [loadMonitors, session.status])

  useEffect(() => {
    if (session.status !== 'authenticated') return
    let active = true
    async function load() {
      try {
        const result = await monitorsApi.list()
        const histories = await Promise.all(result.map(async (monitor) => [monitor.id, await monitorsApi.checks(monitor.id)] as const))
        if (active) { setMonitors(result); setCheckHistory(Object.fromEntries(histories)) }
      } catch (cause) {
        if (active) setMonitorError(authErrorMessage(cause, 'session'))
      }
    }
    void load()
    return () => { active = false }
  }, [session.status])

  useEffect(() => {
    if (session.status !== 'authenticated') return
    let active = true
    const loadValue = async () => {
      try {
        const value = await smileyApi.value()
        if (active) setSmileyValue(value)
      } catch {
        // Keep the last displayed value when the API is temporarily unavailable.
      }
    }
    void loadValue()
    const interval = window.setInterval(loadValue, 500)
    return () => { active = false; window.clearInterval(interval) }
  }, [session.status])

  function openCreateMonitor() {
    setMonitorError('')
    setEditingMonitor(null)
    setMonitorFormOpen(true)
  }

  function openEditMonitor(monitor: Monitor) {
    setMonitorError('')
    setEditingMonitor(monitor)
    setMonitorFormOpen(true)
  }

  async function saveMonitor(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (monitorPending) return
    setMonitorError('')
    setMonitorPending(true)
    const formElement = event.currentTarget
    const form = new FormData(formElement)
    try {
      const url = String(form.get('url'))
      const interval = Number(form.get('interval'))
      if (editingMonitor) {
        await monitorsApi.update(editingMonitor.id, url, interval)
      } else {
        await monitorsApi.create(url, interval)
      }
      formElement.reset()
      setMonitorFormOpen(false)
      setEditingMonitor(null)
      await loadMonitors()
    } catch (cause) {
      setMonitorError(authErrorMessage(cause, 'session'))
    } finally {
      setMonitorPending(false)
    }
  }

  async function deleteMonitor() {
    if (!deletingMonitor || monitorPending) return
    setMonitorError('')
    setMonitorPending(true)
    try {
      await monitorsApi.delete(deletingMonitor.id)
      setDeletingMonitor(null)
      await loadMonitors()
    } catch (cause) {
      setMonitorError(authErrorMessage(cause, 'session'))
    } finally {
      setMonitorPending(false)
    }
  }

  async function logout() {
    if (pending) return
    setError('')
    setPending(true)
    try {
      await session.logout()
      router.replace('/login')
    } catch (cause) {
      setError(authErrorMessage(cause, 'session'))
    } finally {
      setPending(false)
    }
  }

  if (session.status !== 'authenticated' || !session.user) {
    return <main className="center"><p role="status">Загрузка сессии…</p></main>
  }

  return (
    <div className="dashboard">
      <button
        type="button"
        className="draggable-smiley"
        aria-label="Переместить смайлик"
        title="Перетащите левой кнопкой или нажмите правой для настроек"
        style={{ left: smileyPosition.x, top: smileyPosition.y, width: smileyDiameter, height: smileyDiameter, minHeight: smileyDiameter, fontSize: smileyDiameter * 0.54 }}
        onContextMenu={(event) => { event.preventDefault(); setSmileySettingsPosition({ x: Math.min(event.clientX, window.innerWidth - 232), y: Math.min(event.clientY, window.innerHeight - 112) }); setSmileySettingsOpen(true) }}
        onPointerDown={(event) => {
          if (event.button !== 0) return
          smileyDrag.current = { offsetX: event.clientX - smileyPosition.x, offsetY: event.clientY - smileyPosition.y }
          event.currentTarget.setPointerCapture(event.pointerId)
        }}
        onPointerMove={moveSmiley}
        onPointerUp={() => { smileyDrag.current = null }}
        onPointerCancel={() => { smileyDrag.current = null }}
      >
        🙂
        <span className="smiley-value" aria-live="polite">{smileyValue === null ? '…' : smileyValue.toFixed(1)}</span>
      </button>
      {smileySettingsOpen && (
        <section
          className="smiley-settings"
          role="dialog"
          aria-label="Настройки смайлика"
          style={{ left: smileySettingsPosition.x, top: smileySettingsPosition.y }}
          onKeyDown={(event) => { if (event.key === 'Escape') setSmileySettingsOpen(false) }}
        >
          <div className="smiley-settings-actions">
            <button
              type="button"
              className="smiley-settings-close"
              aria-label="Закрыть настройки смайлика"
              onClick={() => setSmileySettingsOpen(false)}
            >×</button>
          </div>
          <button
            type="button"
            className="smiley-settings-toggle"
            aria-pressed={smileyPositionPinned}
            aria-label={smileyPositionPinned ? 'Не сохранять позицию' : 'Сохранить позицию'}
            title={smileyPositionPinned ? 'Не сохранять позицию' : 'Сохранить позицию'}
            onClick={() => setSmileyPositionPinned((pinned) => !pinned)}
          >📎</button>
          <label htmlFor="smiley-diameter">Диаметр: {smileyDiameter} px</label>
          <input
            id="smiley-diameter"
            type="range"
            min="40"
            max="120"
            step="4"
            value={smileyDiameter}
            onChange={(event) => setSmileyDiameter(Number(event.target.value))}
          />
        </section>
      )}
      <header className="dashboard-header">
        <button
          type="button"
          className={`fullscreen-toggle${isFullscreen ? ' is-active' : ''}`}
          onClick={toggleFullscreen}
          aria-label={isFullscreen ? 'Выйти из полноэкранного режима' : 'Включить полноэкранный режим'}
          aria-pressed={isFullscreen}
          title={isFullscreen ? 'Выйти из полноэкранного режима' : 'Включить полноэкранный режим'}
        >
          <svg viewBox="0 0 24 24" aria-hidden="true" focusable="false">
            <rect x="3" y="4" width="18" height="13" rx="1.5" />
            <path d="M8 21h8m-4-4v4" />
            {isFullscreen
              ? <path d="M7 8h3V5m7 3h-3V5m-7 7h3v3m7-3h-3v3" />
              : <path d="M7 9V7h2m6 0h2v2m0 4v2h-2m-6 0H7v-2" />}
          </svg>
        </button>
        <details className="profile-menu">
          <summary aria-label={`Профиль пользователя ${session.user.name || session.user.login}`}>
            {session.user.avatar_url ? <img className="profile-avatar-image" src={`${process.env.NEXT_PUBLIC_API_URL ?? 'http://localhost:8080'}${session.user.avatar_url}`} alt="" /> : <span className="profile-avatar" aria-hidden="true">{(session.user.name || session.user.login).slice(0, 1).toUpperCase()}</span>}
            <span className="profile-name">{session.user.name || session.user.login}</span>
            <span className="profile-chevron" aria-hidden="true">⌄</span>
          </summary>
          <div className="profile-dropdown">
            <p className="profile-dropdown-title">Профиль</p>
            <dl>
              <div><dt>Имя</dt><dd>{session.user.name || session.user.login}</dd></div>
              <div><dt>Логин</dt><dd>{session.user.login}</dd></div>
              <div><dt>Email</dt><dd>{session.user.email}</dd></div>
            </dl>
            <Link className="profile-link" href="/profile">Настроить профиль</Link>
            <button type="button" className="secondary" disabled={pending} onClick={logout}>
              {pending ? 'Выходим…' : 'Выйти из аккаунта'}
            </button>
            {error && <p className="error profile-error" role="alert">{error}</p>}
          </div>
        </details>
      </header>
      <main className="monitor-page">
        <div className="monitor-heading">
          <div><h1>Мониторинг сайтов</h1><p className="muted">Добавьте сайт, чтобы создать точку мониторинга.</p></div>
          <button type="button" className="add-monitor-link" onClick={openCreateMonitor}>Добавить сайт</button>
        </div>
        <section className="monitor-list" aria-label="Точки мониторинга">
          {monitorError && !monitorFormOpen && !deletingMonitor && <p className="error" role="alert">{monitorError}</p>}
          {monitors.length === 0 ? <p className="empty-monitors">Пока нет добавленных сайтов</p> : monitors.map((monitor) => (
            <article className="monitor-card" key={monitor.id}>
              <MonitorFavicon monitor={monitor} />
              <span className={`monitor-indicator ${monitor.latest_check ? monitor.latest_check.available ? 'is-up' : 'is-down' : ''}`} aria-hidden="true" />
              <div className="monitor-info"><a href={monitor.url} target="_blank" rel="noreferrer">{monitor.url}</a><span>Опрос каждые {monitor.interval_seconds} сек.</span></div>
              <span className="monitor-status">{monitor.latest_check ? monitor.latest_check.status_code ? `${monitor.latest_check.status_code} — ${responseDescription(monitor.latest_check.status_code)}` : 'Нет ответа' : 'Ожидает проверки'}</span>
              <AvailabilityChart checks={checkHistory[monitor.id] ?? []} />
              <div className="monitor-actions">
                <button type="button" className="secondary" disabled={monitorPending} onClick={() => openEditMonitor(monitor)}>Редактировать</button>
                <button type="button" className="danger-button" disabled={monitorPending} onClick={() => { setMonitorError(''); setDeletingMonitor(monitor) }}>Удалить</button>
              </div>
            </article>
          ))}
        </section>
      </main>
      {monitorFormOpen && (
        <div className="modal-backdrop" onMouseDown={(event) => { if (event.target === event.currentTarget && !monitorPending) setMonitorFormOpen(false) }}>
          <section className="card monitor-form-card" role="dialog" aria-modal="true" aria-labelledby="monitor-form-title" onKeyDown={(event) => { if (event.key === 'Escape' && !monitorPending) setMonitorFormOpen(false) }}>
            <h2 id="monitor-form-title">{editingMonitor ? 'Редактировать сайт' : 'Добавить сайт'}</h2>
            <p className="muted">{editingMonitor ? 'Измените адрес или частоту опроса.' : 'Создайте точку мониторинга для сайта.'}</p>
            <form key={editingMonitor?.id ?? 'new'} onSubmit={saveMonitor}>
              <label htmlFor="monitor-url">URL сайта</label>
              <input id="monitor-url" name="url" type="url" placeholder="https://example.com" defaultValue={editingMonitor?.url ?? ''} autoFocus required />
              <label htmlFor="monitor-interval">Частота опроса (секунды)</label>
              <input id="monitor-interval" name="interval" type="number" min="10" max="86400" defaultValue={editingMonitor?.interval_seconds ?? 60} required />
              {monitorError && <p className="error" role="alert">{monitorError}</p>}
              <div className="monitor-form-actions">
                <button type="button" className="secondary" disabled={monitorPending} onClick={() => setMonitorFormOpen(false)}>Отмена</button>
                <button type="submit" disabled={monitorPending}>{monitorPending ? 'Сохраняем…' : editingMonitor ? 'Сохранить' : 'Создать'}</button>
              </div>
            </form>
          </section>
        </div>
      )}
      {deletingMonitor && (
        <div className="modal-backdrop" onMouseDown={(event) => { if (event.target === event.currentTarget && !monitorPending) setDeletingMonitor(null) }}>
          <section className="card monitor-form-card" role="alertdialog" aria-modal="true" aria-labelledby="delete-monitor-title" onKeyDown={(event) => { if (event.key === 'Escape' && !monitorPending) setDeletingMonitor(null) }}>
            <h2 id="delete-monitor-title">Удалить сайт?</h2>
            <p className="muted">Сайт {deletingMonitor.url} будет скрыт из списка.</p>
            {monitorError && <p className="error" role="alert">{monitorError}</p>}
            <div className="monitor-form-actions">
              <button type="button" className="secondary" disabled={monitorPending} onClick={() => setDeletingMonitor(null)}>Отмена</button>
              <button type="button" className="danger-button" disabled={monitorPending} onClick={deleteMonitor}>{monitorPending ? 'Удаляем…' : 'Удалить сайт'}</button>
            </div>
          </section>
        </div>
      )}
    </div>
  )
}
