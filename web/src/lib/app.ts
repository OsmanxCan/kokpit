// Kokpit Mobil: panel ekranları uygulamanın içinde açıldığında uygulamayla konuşur.
// Uygulama `KokpitApp` nesnesini sayfa yüklenmeden ekler; tarayıcıda bu nesne yoktur.

interface Bridge {
  /** Ekranı kapatır, uygulamanın ana ekranına döner. */
  close: () => void
  /** Oturum düştü: uygulama yenisini alıp sayfayı yeniden açar. */
  expired: () => void
  /** Tarayıcıda oluşan dosyayı İndirilenler'e kaydeder. */
  save: (name: string, type: string, base64: string) => void
}

const bridge = (window as unknown as { KokpitApp?: Bridge }).KokpitApp

export const inApp = !!bridge
export const closeApp = () => bridge?.close()
export const sessionExpired = () => bridge?.expired()

/** Uygulamada açılabilen sayfalar; diğerlerini sunucu da reddeder. */
const pages = ['/fener', '/veritabanlari', '/kisiler', '/notlar', '/gorevler', '/dosyalarim', '/kod', '/galeri', '/medya', '/sohbet', '/ayarlar']
export const openInApp = (path: string) => pages.some((p) => path === p || path.startsWith(p + '/'))

export function saveInApp(blob: Blob, name: string) {
  const r = new FileReader()
  r.onload = () => bridge?.save(name, blob.type || 'application/octet-stream', String(r.result).split(',', 2)[1] ?? '')
  r.readAsDataURL(blob)
}
