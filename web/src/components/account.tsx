// Hesapla ilgili ortak parçalar: 2FA QR'ı, 6 haneli kod alanı, yeni şifre alanları ve oturum listesi.
// Ayarlar → Güvenlik, Kullanıcılar ve davet sayfası aynı parçaları kullanır.
import { useEffect, useState } from 'react'
import QRCode from 'qrcode'
import { Copy, KeyRound, Monitor, Smartphone } from 'lucide-react'
import type { SessionT } from '../lib/api'
import { ago, dateTime } from '../lib/format'
import { copyText } from './db/common'
import { ConfirmButton, Field, Input, Tag, cn } from './ui'

export const MIN_PASSWORD = 12

export function QR({ url }: { url: string }) {
  const [src, setSrc] = useState('')
  useEffect(() => { QRCode.toDataURL(url, { margin: 1, width: 360, errorCorrectionLevel: 'M' }).then(setSrc) }, [url])
  return src ? <img src={src} alt="2FA QR kodu" className="size-44 shrink-0 rounded-lg border bg-white p-2" /> : <div className="size-44 shrink-0 animate-pulse rounded-lg bg-muted" />
}

// QR + elle girilecek anahtar
export function TwoFAQR({ secret, url }: { secret: string; url: string }) {
  // Telefonda kendi ekranındaki QR okutulamaz: anahtar uygulamaya doğrudan gönderilir
  const phone = window.matchMedia('(pointer: coarse)').matches
  const grouped = secret.match(/.{1,4}/g)?.join(' ')
  return (
    <div className="flex flex-col items-center gap-5 sm:flex-row sm:items-start">
      <QR url={url} />
      <div className="min-w-0 space-y-3 text-sm">
        <p className="text-muted-foreground">Aegis, 2FAS veya Google Authenticator gibi bir uygulamayla QR kodu okut. Uygulama her 30 saniyede yeni bir 6 haneli kod üretir.</p>
        {phone && (
          <a href={url} className="flex items-center justify-center gap-2 rounded-lg border px-3 py-2.5 font-medium hover:bg-accent">
            <KeyRound size={16} className="shrink-0" /> Bu telefondaki uygulamaya ekle
          </a>
        )}
        <div>
          <div className="mb-1 text-xs text-muted-foreground">QR okunmazsa anahtarı elle gir</div>
          <button type="button" onClick={() => copyText(secret)}
            className="inline-flex items-center gap-2 rounded-md border bg-muted/50 px-2.5 py-1.5 text-left font-mono text-xs break-all hover:bg-accent cursor-pointer">
            {grouped} <Copy size={12} className="shrink-0" />
          </button>
        </div>
      </div>
    </div>
  )
}

export function OtpInput({ value, onChange, id, autoFocus, large }: { value: string; onChange: (v: string) => void; id?: string; autoFocus?: boolean; large?: boolean }) {
  return (
    <Input id={id} inputMode="numeric" autoComplete="one-time-code" maxLength={6} placeholder="000000" value={value} autoFocus={autoFocus}
      onChange={(e) => onChange(e.target.value.replace(/\D/g, '').slice(0, 6))}
      className={cn('text-center font-mono', large ? 'h-11 text-lg tracking-[0.5em]' : 'tracking-[0.3em]')} />
  )
}

export function passwordStrength(pw: string) {
  return pw.length === 0 ? 0 : pw.length < MIN_PASSWORD ? 1 : pw.length < 16 ? 2 : 3
}

// Yeni şifre + tekrar. ok: kurallara uyuyor ve iki alan eşleşiyor.
export function NewPasswordFields({ pw, pw2, onPw, onPw2, label = 'Yeni şifre' }: {
  pw: string; pw2: string; onPw: (v: string) => void; onPw2: (v: string) => void; label?: string
}) {
  const strength = passwordStrength(pw)
  return (
    <>
      <Field label={label} hint={`En az ${MIN_PASSWORD} karakter. Uzun bir cümle hatırlaması kolay ve güçlüdür.`}>
        <Input type="password" autoComplete="new-password" value={pw} onChange={(e) => onPw(e.target.value)} required />
        <div className="mt-1 flex gap-1" aria-hidden>
          {[1, 2, 3].map((i) => <div key={i} className={cn('h-1 flex-1 rounded-full', strength >= i ? ['', 'bg-destructive', 'bg-warning', 'bg-success'][strength] : 'bg-muted')} />)}
        </div>
      </Field>
      <Field label={`${label} (tekrar)`} hint={pw2 && pw !== pw2 ? 'Şifreler eşleşmiyor' : undefined}>
        <Input type="password" autoComplete="new-password" value={pw2} onChange={(e) => onPw2(e.target.value)} required aria-invalid={!!pw2 && pw !== pw2} />
      </Field>
    </>
  )
}

export const passwordOk = (pw: string, pw2: string) => pw.length >= MIN_PASSWORD && pw === pw2

export function device(ua: string) {
  const b = /Firefox\//.test(ua) ? 'Firefox' : /Edg\//.test(ua) ? 'Edge' : /OPR\//.test(ua) ? 'Opera' : /SamsungBrowser\//.test(ua) ? 'Samsung Internet'
    : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : 'Tarayıcı'
  const os = /Android/.test(ua) ? 'Android' : /iPhone|iPad/.test(ua) ? 'iOS' : /Windows/.test(ua) ? 'Windows' : /Mac OS/.test(ua) ? 'macOS' : /Linux/.test(ua) ? 'Linux' : ''
  return { name: `${b}${os ? ' · ' + os : ''}`, mobile: /Android|iPhone|iPad|Mobile/.test(ua) }
}

// Oturum listesi. onEnd verilirse (bu cihaz hariç) her satırda "Sonlandır" çıkar.
export function SessionList({ list, onEnd }: { list: SessionT[]; onEnd?: (id: string) => void }) {
  return (
    <ul className="divide-y">
      {list.map((s) => {
        const d = device(s.ua)
        const Icon = d.mobile ? Smartphone : Monitor
        return (
          <li key={s.id} className="flex items-center gap-3 py-3">
            <div className="grid size-9 shrink-0 place-items-center rounded-lg bg-muted"><Icon size={16} className="text-muted-foreground" /></div>
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2 text-sm font-medium">{d.name} {s.current && <Tag tone="yesil">bu cihaz</Tag>}</div>
              <div className="flex flex-wrap gap-x-1.5 text-xs text-muted-foreground">
                <span className="font-mono">{s.ip}</span><span aria-hidden>·</span><span>son işlem {ago(s.lastSeen)}</span><span aria-hidden>·</span><span>açıldı {dateTime(s.createdAt ?? s.created ?? 0)}</span>
              </div>
            </div>
            {onEnd && !s.current && (
              <ConfirmButton size="sm" variant="ghost" onConfirm={() => onEnd(s.id)} confirmText="Emin misin?">Sonlandır</ConfirmButton>
            )}
          </li>
        )
      })}
    </ul>
  )
}
