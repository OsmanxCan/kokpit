// Oturumdaki kullanıcı: yetkilerin tek kaynağı GET /api/auth/me.
// Sayfalar useMe() ile rolü ve uygulama izinlerini okur. Kontrolün asıl yeri API'dir; burası sadece arayüzü sadeleştirir.
import { createContext, useContext, type ReactNode } from 'react'
import { levelRank, type AppId, type Level, type Me } from './api'

interface MeCtx {
  me: Me
  reload: () => Promise<void>
  // Profil fotoğrafı değişince artırılır; <img> adresine eklenip tarayıcı önbelleği atlanır
  avatarVer: number
  bumpAvatar: () => void
}

const Ctx = createContext<MeCtx | null>(null)

export function MeProvider({ value, children }: { value: MeCtx; children: ReactNode }) {
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>
}

export function useMe(): MeCtx {
  const c = useContext(Ctx)
  if (!c) throw new Error('useMe sadece MeProvider içinde kullanılabilir')
  return c
}

// Sağlayıcı dışında da (ör. davet sayfası) güvenle çağrılabilir
export function useAvatarVer() {
  return useContext(Ctx)?.avatarVer ?? 0
}

export const isAdmin = (me: Me) => !!me.role?.admin

// Kullanıcının bir uygulamadaki seviyesi. Yönetici her uygulamada "manage" sayılır.
export function levelOf(me: Me, app: AppId): Level {
  if (isAdmin(me)) return 'manage'
  return me.permissions?.[app] ?? 'none'
}

export function can(me: Me, app: AppId, min: Level) {
  return levelRank[levelOf(me, app)] >= levelRank[min]
}

export function usePerm(app: AppId) {
  const { me } = useMe()
  const level = levelOf(me, app)
  return { level, view: can(me, app, 'view'), edit: can(me, app, 'edit'), manage: can(me, app, 'manage') }
}
