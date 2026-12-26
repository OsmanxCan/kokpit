// Kokpit service worker (1.2): kurulabilir uygulama, çevrimdışı arayüz kabuğu,
// telefon bildirimleri ve paylaş menüsü. API istekleri asla önbelleğe alınmaz.
const SHELL = 'kokpit-kabuk-v1'
const SHARE = 'kokpit-paylasim'

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(SHELL).then((c) => c.add(new Request('/', { cache: 'reload' }))).catch(() => {}))
  self.skipWaiting()
})

self.addEventListener('activate', (e) => {
  e.waitUntil((async () => {
    for (const k of await caches.keys()) if (k !== SHELL && k !== SHARE) await caches.delete(k)
    await self.clients.claim()
  })())
})

const offlinePage = () => new Response(
  '<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Kokpit</title>' +
  '<body style="font-family:system-ui;background:#0c1224;color:#fff;display:grid;place-items:center;height:100vh;margin:0;text-align:center">' +
  '<div><h1 style="font-size:20px">Sunucuya ulaşılamıyor</h1><p style="opacity:.7">İnternet bağlantını kontrol et; bağlantı gelince sayfa yenilenir.</p>' +
  '<button onclick="location.reload()" style="margin-top:12px;padding:10px 18px;border-radius:10px;border:0">Tekrar dene</button></div>' +
  '<script>addEventListener("online",()=>location.reload())</script>',
  { headers: { 'Content-Type': 'text/html; charset=utf-8' } })

self.addEventListener('fetch', (e) => {
  const req = e.request
  const url = new URL(req.url)
  if (url.origin !== location.origin) return

  // Paylaş menüsünden gelen içerik: dosyaları sakla, paylaşım sayfasına yönlendir
  if (req.method === 'POST' && url.pathname === '/paylas') {
    e.respondWith((async () => {
      try {
        const form = await req.formData()
        const cache = await caches.open(SHARE)
        for (const k of await cache.keys()) await cache.delete(k)
        const files = form.getAll('dosyalar').filter((f) => f && typeof f === 'object' && 'name' in f)
        const meta = { title: form.get('title') || '', text: form.get('text') || '', url: form.get('url') || '', files: [] }
        for (let i = 0; i < files.length && i < 20; i++) {
          const f = files[i]
          meta.files.push({ name: f.name, type: f.type, size: f.size })
          await cache.put('/paylasim/' + i, new Response(f, { headers: { 'Content-Type': f.type || 'application/octet-stream' } }))
        }
        await cache.put('/paylasim/meta', new Response(JSON.stringify(meta), { headers: { 'Content-Type': 'application/json' } }))
      } catch (err) { /* boş paylaşım sayfası açılır */ }
      return Response.redirect('/paylas?hazir=1', 303)
    })())
    return
  }
  if (req.method !== 'GET' || url.pathname.startsWith('/api/')) return

  // Sayfa geçişleri: önce ağ (güncel sürüm), ağ yoksa kayıtlı kabuk
  if (req.mode === 'navigate') {
    e.respondWith((async () => {
      try {
        const res = await fetch(req)
        if (res.ok && res.headers.get('content-type')?.includes('text/html')) {
          const c = await caches.open(SHELL)
          c.put('/', res.clone())
        }
        return res
      } catch {
        return (await caches.match('/')) || offlinePage()
      }
    })())
    return
  }

  // Derlenmiş dosyalar (adlarında içerik özeti var), simgeler ve duvar kağıtları: önce önbellek
  if (/^\/(assets|ikon|duvar)\//.test(url.pathname) || /^\/(uygulama-|apple-touch|rozet|favicon)/.test(url.pathname)) {
    e.respondWith((async () => {
      const hit = await caches.match(req)
      if (hit) return hit
      const res = await fetch(req)
      if (res.ok) (await caches.open(SHELL)).put(req, res.clone())
      return res
    })())
  }
})

async function updateBadge() {
  if (!('setAppBadge' in navigator)) return
  try {
    const n = (await self.registration.getNotifications()).length
    if (n > 0) await navigator.setAppBadge(n); else await navigator.clearAppBadge()
  } catch { /* desteklenmiyor */ }
}

self.addEventListener('push', (e) => {
  let d = {}
  try { d = e.data ? e.data.json() : {} } catch { d = { title: 'Kokpit', body: e.data ? e.data.text() : '' } }
  e.waitUntil((async () => {
    // Uygulama ön plandaysa ve aynı sayfadaysa bildirim gösterme (mesaj zaten görünüyor)
    const wins = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
    const target = d.url ? new URL(d.url, location.origin) : null
    if (target && wins.some((w) => w.focused && w.visibilityState === 'visible' && new URL(w.url).pathname === target.pathname)) return
    await self.registration.showNotification(d.title || 'Kokpit', {
      body: d.body || '', tag: d.tag || undefined, renotify: !!d.tag, data: { url: d.url || '/' },
      icon: '/uygulama-192.png', badge: '/rozet-96.png', lang: 'tr',
    })
    await updateBadge()
  })())
})

self.addEventListener('notificationclick', (e) => {
  e.notification.close()
  const url = new URL((e.notification.data && e.notification.data.url) || '/', location.origin).href
  e.waitUntil((async () => {
    const wins = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
    for (const w of wins) {
      if ('focus' in w) {
        await w.focus()
        w.postMessage({ type: 'kokpit-ac', url })
        await updateBadge()
        return
      }
    }
    await self.clients.openWindow(url)
    await updateBadge()
  })())
})

self.addEventListener('notificationclose', () => { updateBadge() })

// Sayfadan: belirli bir sohbetin bildirimlerini kapat (sohbet açılınca)
self.addEventListener('message', (e) => {
  const m = e.data || {}
  if (m.type === 'bildirimleri-kapat' && m.tag) {
    e.waitUntil(self.registration.getNotifications({ tag: m.tag }).then((l) => { l.forEach((n) => n.close()); return updateBadge() }))
  }
})
