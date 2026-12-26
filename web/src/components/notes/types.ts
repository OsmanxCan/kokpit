// Notlar uygulamasının API tipleri (bkz. /api/notes sözleşmesi).
export interface Attachment { id: number; filename: string; mime: string; size: number; createdAt: number; url: string }
export interface NoteShare { username: string; displayName: string; canEdit: boolean }

export interface NoteListItem {
  id: number; title: string; excerpt: string; folderId: number | null; tags: string[] | null
  pinned: boolean; archived: boolean; owner: string; ownerName: string
  shared: boolean; canEdit: boolean; sharedWith: number; updatedAt: number; updatedBy: string
}

export interface Note {
  id: number; title: string; body: string; folderId: number | null; tags: string[] | null
  pinned: boolean; archived: boolean; owner: string; ownerName: string
  canEdit: boolean; isOwner: boolean; version: number
  createdAt: number; updatedAt: number; updatedBy: string
  shares?: NoteShare[] | null; attachments?: Attachment[] | null
}

export interface NoteFolder { id: number; name: string; parentId: number | null; count: number }
export interface NoteTag { tag: string; count: number }

// Sol paneldeki seçim
export type NoteFilter =
  | { kind: 'all' } | { kind: 'pinned' } | { kind: 'shared' } | { kind: 'archived' }
  | { kind: 'folder'; id: number | 'none' } | { kind: 'tag'; tag: string }

// Düz klasör listesinden ağaç sırası (her klasörün derinliğiyle)
export function folderTree(folders: NoteFolder[]): { f: NoteFolder; depth: number }[] {
  const ids = new Set(folders.map((f) => f.id))
  const kids = new Map<number | null, NoteFolder[]>()
  for (const f of folders) {
    const p = f.parentId != null && ids.has(f.parentId) ? f.parentId : null
    kids.set(p, [...(kids.get(p) ?? []), f])
  }
  for (const l of kids.values()) l.sort((a, b) => a.name.localeCompare(b.name, 'tr'))
  const out: { f: NoteFolder; depth: number }[] = []
  const seen = new Set<number>()
  const walk = (p: number | null, d: number) => {
    for (const f of kids.get(p) ?? []) {
      if (seen.has(f.id)) continue
      seen.add(f.id)
      out.push({ f, depth: d })
      walk(f.id, d + 1)
    }
  }
  walk(null, 0)
  return out
}

// Bir klasör ve altındaki bütün klasörler (taşırken döngüyü önlemek için)
export function descendants(folders: NoteFolder[], id: number): Set<number> {
  const out = new Set<number>([id])
  let grew = true
  while (grew) {
    grew = false
    for (const f of folders) if (f.parentId != null && out.has(f.parentId) && !out.has(f.id)) { out.add(f.id); grew = true }
  }
  return out
}
