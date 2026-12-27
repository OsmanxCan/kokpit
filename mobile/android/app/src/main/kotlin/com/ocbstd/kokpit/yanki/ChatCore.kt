package com.ocbstd.kokpit.yanki

/** How we know a person. */
enum class Trust {
    /** Only seen in the open room or in a shared group. */
    SEEN,

    /** Wrote to us privately; waiting for our answer. */
    REQUEST,
    CONTACT,
    BLOCKED,
}

data class Person(
    val identity: PublicIdentity,
    /** The name they chose. Anyone can pick any name. */
    val name: String,
    /** The name we gave them, or empty. */
    val alias: String = "",
    val trust: Trust = Trust.SEEN,
    /** We compared the safety code face to face. */
    val verified: Boolean = false,
) {
    val id get() = identity.id
    val shownName get() = alias.ifEmpty { name }
}

data class Group(val id: String, val key: ByteArray, val title: String, val members: List<String>)

data class ChatMessage(
    val id: String,
    /** [ChatCore.OPEN_ROOM], "u:<person>" or "g:<group>". */
    val chat: String,
    val senderId: String,
    val senderName: String,
    val body: String,
    val createdAt: Long,
    val receivedAt: Long,
    val hops: Int,
    val own: Boolean,
)

/** The latest word from someone in an emergency. */
class PersonStatus(val personId: String, val status: Status, val at: Long, val open: Boolean)

interface ChatStore {
    /** Keeps only the newest status of each person. Returns false when a newer one is known. */
    fun save(status: PersonStatus): Boolean

    /** [id]: of its packet, so that it counts once. */
    fun save(id: String, sighting: Sighting)

    // Of these, too, only the newest counts.
    fun save(household: Household)
    fun household(groupId: String, personId: String): Household?
    fun save(mark: Mark)

    /** Returns false when a newer one is known. */
    fun save(call: RollCall): Boolean

    fun person(id: String): Person?
    fun save(person: Person)
    fun group(id: String): Group?
    fun groups(): List<Group>
    fun save(group: Group)
    fun add(message: ChatMessage): Boolean

    /** Marks our own message in [chat] as delivered. */
    fun delivered(messageId: String, chat: String)

    /** Ids of the newest messages other people wrote in [chat]. */
    fun received(chat: String, limit: Int): List<MessageId>
}

/** A request the user has to see as an error text. */
class ChatException(message: String) : Exception(message)

/**
 * Turns packets into conversations and back: people, private chats, groups and delivery receipts.
 * Has no Android dependency. Not thread safe: call it from a single thread.
 */
class ChatCore(
    private val me: Identity,
    private val store: ChatStore,
    private val myName: () -> String,
    private val now: () -> Long,
    private val publish: (Packet) -> Unit,
    /** Group packets still on this phone, see [invited]. */
    private val storedGroupPackets: () -> List<Packet>,
    private val listener: Listener,
) {
    interface Listener {
        fun onMessage(message: ChatMessage)

        /** Someone who is not in our contacts wants to talk. */
        fun onRequest(person: Person)

        /** Someone reported how they are. */
        fun onStatus(person: Person, status: Status)

        /** Someone asks the whole group how they are. */
        fun onRollCall(person: Person, group: Group, at: Long)

        /** A place where a call for help was heard, or something about a roll call. */
        fun onSearch()

        /** A searcher asks this phone to make a sound. */
        fun onRing()

        /** People, groups or delivery marks changed. */
        fun onChanged()
    }

    /** Broken open messages are not passed on. Private ones can't be judged by a forwarding phone. */
    fun accept(packet: Packet): Boolean {
        if (packet.kind != Packet.OPEN) return true
        val opened = Sealer.openOpen(packet) ?: return false
        // Chatter must not travel with the priority of a call for help.
        val content = Content.decode(opened.content)
        if (content is Content.Seen) return packet.priority == Packet.SAFE
        return packet.priority == Packet.CHAT || (content as? Content.Report)?.status?.priority == packet.priority
    }

    fun handle(packet: Packet) {
        when (packet.kind) {
            Packet.OPEN -> Sealer.openOpen(packet)?.let { handleOpen(packet, it) }
            Packet.DIRECT -> Sealer.openDirect(me, packet)?.let { handleDirect(packet, it) }
            Packet.GROUP -> for (g in store.groups()) {
                val opened = Sealer.openGroup(g.id, g.key, packet) ?: continue
                handleGroup(packet, opened, g)
                break
            }
        }
    }

    // ---- receiving ---------------------------------------------------------------------------

    private fun handleOpen(packet: Packet, opened: Opened) {
        when (val content = Content.decode(opened.content)) {
            is Content.Text -> receive(packet, OPEN_ROOM, meet(opened.sender, content.name) ?: return, content.body)
            is Content.Report -> reported(packet, OPEN_ROOM, meet(opened.sender, content.status.name) ?: return, content.status)
            is Content.Seen -> {
                store.save(packet.id.hex, Sighting(content.beacon, content.place, content.rssi, packet.createdAt))
                listener.onSearch()
            }
            else -> Unit
        }
    }

    private fun handleGroup(packet: Packet, opened: Opened, group: Group) {
        if (opened.sender.id !in group.members) return
        val chat = "g:${group.id}"
        when (val content = Content.decode(opened.content)) {
            is Content.Text -> receive(packet, chat, meet(opened.sender, content.name) ?: return, content.body)
            is Content.Report -> reported(packet, chat, meet(opened.sender, content.status.name) ?: return, content.status)
            is Content.Home -> {
                val person = meet(opened.sender, content.name) ?: return
                store.save(Household(group.id, person.id, content.flat, content.people, content.note, packet.createdAt))
                listener.onSearch()
            }
            is Content.Ask -> {
                val person = meet(opened.sender, content.name) ?: return
                if (store.save(RollCall(group.id, person.id, packet.createdAt))) listener.onRollCall(person, group, packet.createdAt)
                listener.onSearch()
            }
            is Content.About -> {
                val person = meet(opened.sender, content.name) ?: return
                if (content.personId in group.members) {
                    store.save(Mark(group.id, content.personId, content.fine, person.id, packet.createdAt))
                    listener.onSearch()
                }
            }
            else -> Unit
        }
    }

    private fun handleDirect(packet: Packet, opened: Opened) {
        when (val content = Content.decode(opened.content)) {
            is Content.Text -> {
                val person = approach(opened.sender, content.name) ?: return
                receive(packet, "u:${person.id}", person, content.body)
                // A stranger must not learn that we are here before we accept them.
                if (person.trust == Trust.CONTACT) direct(person.identity, Content.Receipt(listOf(packet.id)))
            }
            is Content.Hello -> approach(opened.sender, content.name)
            is Content.Report -> {
                val person = approach(opened.sender, content.status.name) ?: return
                reported(packet, "u:${person.id}", person, content.status)
            }
            is Content.Ring -> if (store.person(opened.sender.id)?.trust != Trust.BLOCKED) listener.onRing()
            is Content.Receipt -> {
                content.ids.forEach { store.delivered(it.hex, "u:${opened.sender.id}") }
                listener.onChanged()
            }
            is Content.Invite -> invited(opened.sender, content)
            // Only the server relays, and only into its own conversations, see [ServerCore].
            is Content.Relayed, is Content.Seen, is Content.Home, is Content.Ask, is Content.About, null -> Unit
        }
    }

    private fun reported(packet: Packet, chat: String, person: Person, status: Status) {
        // The same report comes through several conversations; it rings once.
        val news = store.save(PersonStatus(person.id, status, packet.createdAt, chat == OPEN_ROOM))
        // Without onMessage: the report has its own, louder notification.
        store.add(message(packet, chat, person, status.describe()))
        listener.onChanged()
        if (news) listener.onStatus(person, status)
    }

    private fun receive(packet: Packet, chat: String, person: Person, body: String) {
        val message = message(packet, chat, person, body)
        if (store.add(message)) listener.onMessage(message)
    }

    private fun message(packet: Packet, chat: String, person: Person, body: String) = ChatMessage(
        packet.id.hex, chat, person.id, person.name, body, packet.createdAt, now(), packet.hops, own = false,
    )

    /** Remembers a person's keys and latest name. Null when blocked or when it is us. */
    private fun meet(identity: PublicIdentity, name: String): Person? {
        if (identity.id == me.public.id) return null
        val old = store.person(identity.id)
        if (old?.trust == Trust.BLOCKED) return null
        val person = old?.copy(name = name) ?: Person(identity, name)
        if (person != old) store.save(person)
        return person
    }

    /** Like [meet], for someone who addressed us privately. */
    private fun approach(identity: PublicIdentity, name: String): Person? {
        val person = meet(identity, name) ?: return null
        if (person.trust != Trust.SEEN) return person
        return person.copy(trust = Trust.REQUEST).also {
            store.save(it)
            listener.onRequest(it)
        }
    }

    private fun invited(from: PublicIdentity, invite: Content.Invite) {
        val known = store.group(invite.groupId)
        val ids = invite.members.map { it.identity.id }
        if (me.public.id !in ids || from.id !in ids) return
        if (known == null) {
            if (store.person(from.id)?.trust != Trust.CONTACT) return
        } else if (from.id !in known.members || !known.key.contentEquals(invite.key)) {
            return
        }
        for (m in invite.members) {
            if (m.identity.id != me.public.id && store.person(m.identity.id) == null) store.save(Person(m.identity, m.name))
        }
        val members = (known?.members.orEmpty() + ids).distinct().take(Content.MAX_MEMBERS)
        if (members == known?.members) return
        store.save(Group(invite.groupId, invite.key, known?.title ?: invite.title, members))
        // Who joins now can't have heard where we live.
        if (known != null) repeatHousehold(invite.groupId)
        // Messages may arrive before the invitation that makes them readable.
        storedGroupPackets().sortedBy { it.createdAt }.forEach(::handle)
        listener.onChanged()
    }

    // ---- sending -----------------------------------------------------------------------------

    fun send(chat: String, body: String): ChatMessage {
        val text = body.trim()
        if (text.isEmpty()) throw ChatException("Mesaj boş")
        if (text.toByteArray().size > Content.MAX_BODY) throw ChatException("Mesaj çok uzun")
        val content = Content.Text(name(), text)
        val packet = when {
            chat == OPEN_ROOM -> Sealer.open(me, newId(), now(), Packet.CHAT, content.encode())
            chat.startsWith("u:") -> {
                var person = store.person(chat.drop(2)) ?: throw ChatException("Kişi bulunamadı")
                if (person.trust == Trust.BLOCKED) throw ChatException("Bu kişiyi engelledin")
                // Answering a request accepts it.
                if (person.trust != Trust.CONTACT) person = befriend(person)
                Sealer.direct(me, person.identity, newId(), now(), Packet.CHAT, content.encode())
            }
            chat.startsWith("g:") -> {
                val group = store.group(chat.drop(2)) ?: throw ChatException("Grup bulunamadı")
                Sealer.group(me, group.id, group.key, newId(), now(), Packet.CHAT, content.encode())
            }
            else -> throw ChatException("Sohbet bulunamadı")
        }
        val message = ChatMessage(
            packet.id.hex, chat, me.public.id, content.name, text, packet.createdAt, now(), 0, own = true,
        )
        store.add(message)
        publish(packet)
        listener.onMessage(message)
        return message
    }

    /**
     * Tells [chats] ("u:" and "g:") how we are, and everyone nearby when [open]. Conversations that
     * no longer exist are skipped: nothing may stop a call for help.
     */
    fun report(status: Status, chats: List<String>, open: Boolean) {
        val raw = Content.Report(status).encode()
        // Our own line in the roll calls.
        store.save(PersonStatus(me.public.id, status, now(), open = false))
        val p = status.priority
        if (open) publish(Sealer.open(me, newId(), now(), p, raw))
        for (chat in chats) {
            val packet = if (chat.startsWith("u:")) {
                val person = store.person(chat.drop(2))?.takeIf { it.trust == Trust.CONTACT } ?: continue
                Sealer.direct(me, person.identity, newId(), now(), p, raw)
            } else {
                val group = store.group(chat.drop(2)) ?: continue
                Sealer.group(me, group.id, group.key, newId(), now(), p, raw)
            }
            store.add(ChatMessage(packet.id.hex, chat, me.public.id, status.name, status.describe(), packet.createdAt, now(), 0, own = true))
            publish(packet)
        }
        listener.onChanged()
    }

    /** Tells everyone, without our name or key, where a call for help was heard. */
    fun sighted(s: Sighting) {
        val content = Content.Seen(s.beacon, s.place, s.rssi).encode()
        val packet = Sealer.open(Identity.create(), newId(), s.at, Packet.SAFE, content)
        store.save(packet.id.hex, s)
        publish(packet)
        listener.onSearch()
    }

    // ---- roll calls --------------------------------------------------------------------------

    /** Tells the group where we live and how many we are. */
    fun setHousehold(groupId: String, flat: String, people: Int, note: String) {
        val group = store.group(groupId) ?: throw ChatException("Grup bulunamadı")
        if (!Content.validName(flat.trim())) throw ChatException("Daire bilgisi boş veya çok uzun")
        if (note.trim().toByteArray().size > Content.MAX_NOTE) throw ChatException("Not çok uzun")
        val home = Content.Home(name(), flat.trim(), people, note.trim())
        store.save(Household(groupId, me.public.id, home.flat, people, home.note, now()))
        toGroup(group, home, Packet.CHAT)
    }

    /**
     * Sends our household again: packets live only for days, and a member who was away that long
     * or joined later would never see it.
     */
    fun repeatHousehold(groupId: String, olderThan: Long = Long.MAX_VALUE) {
        val h = store.household(groupId, me.public.id) ?: return
        if (h.at < olderThan && Content.validName(myName())) setHousehold(groupId, h.flat, h.people, h.note)
    }

    /** Asks every member how they are. */
    fun startRollCall(groupId: String) {
        val group = store.group(groupId) ?: throw ChatException("Grup bulunamadı")
        store.save(RollCall(groupId, me.public.id, now()))
        toGroup(group, Content.Ask(name()), Packet.SAFE)
    }

    /** Tells the group about a member whose phone is silent. */
    fun mark(groupId: String, personId: String, fine: Boolean) {
        val group = store.group(groupId) ?: throw ChatException("Grup bulunamadı")
        if (personId !in group.members) throw ChatException("Kişi bu grupta değil")
        store.save(Mark(groupId, personId, fine, me.public.id, now()))
        toGroup(group, Content.About(name(), personId, fine), Packet.SAFE)
    }

    private fun toGroup(group: Group, content: Content, priority: Byte) {
        publish(Sealer.group(me, group.id, group.key, newId(), now(), priority, content.encode()))
        listener.onSearch()
    }

    /** Asks the phone of someone who needs help to make a sound. */
    fun ring(personId: String) {
        val person = store.person(personId) ?: throw ChatException("Kişi bulunamadı")
        publish(Sealer.direct(me, person.identity, newId(), now(), Packet.HELP, Content.Ring().encode()))
    }

    /** Adds someone we have seen, or accepts their request. */
    fun addContact(id: String) {
        val person = store.person(id) ?: throw ChatException("Kişi bulunamadı")
        if (person.trust == Trust.CONTACT) return
        name() // fails before anything is stored
        befriend(person)
        direct(person.identity, Content.Hello(name()))
    }

    private fun befriend(person: Person): Person {
        val friend = person.copy(trust = Trust.CONTACT)
        store.save(friend)
        // While they were a stranger we did not confirm their messages.
        val waiting = store.received("u:${person.id}", Content.MAX_RECEIPTS)
        if (waiting.isNotEmpty()) direct(friend.identity, Content.Receipt(waiting))
        listener.onChanged()
        return friend
    }

    /** Adds someone from the code they shared, see [myCode]. Returns their id. */
    fun addByCode(code: String): String {
        val match = CODE.find(code) ?: throw ChatException("Kod geçersiz")
        val identity = PublicIdentity.parse(match.groupValues[1].fromHex()) ?: throw ChatException("Kod geçersiz")
        if (identity.id == me.public.id) throw ChatException("Bu senin kodun")
        if (store.person(identity.id) == null) store.save(Person(identity, "Kişi ${identity.id.take(4)}"))
        addContact(identity.id)
        return identity.id
    }

    val myCode: String get() = "kokpit:" + me.public.raw.toHex()

    fun update(id: String, change: (Person) -> Person) {
        store.save(change(store.person(id) ?: throw ChatException("Kişi bulunamadı")))
        listener.onChanged()
    }

    fun safetyCode(id: String): String =
        PublicIdentity.safetyCode(me.public, (store.person(id) ?: throw ChatException("Kişi bulunamadı")).identity)

    /** Returns the new group's id. */
    fun createGroup(title: String, contacts: List<String>): String {
        val clean = title.trim()
        if (!Content.validName(clean)) throw ChatException("Grup adı boş veya çok uzun")
        if (contacts.isEmpty()) throw ChatException("En az bir kişi seç")
        val id = Crypto.randomBytes(16).toHex()
        val group = Group(id, Crypto.randomBytes(Content.GROUP_KEY), clean, listOf(me.public.id))
        extend(group, contacts)
        return id
    }

    fun addMembers(groupId: String, contacts: List<String>) =
        extend(store.group(groupId) ?: throw ChatException("Grup bulunamadı"), contacts)

    private fun extend(group: Group, contacts: List<String>) {
        if (contacts.any { store.person(it)?.trust != Trust.CONTACT }) throw ChatException("Sadece kişilerin eklenebilir")
        val bigger = group.copy(members = (group.members + contacts).distinct())
        if (bigger.members.size > Content.MAX_MEMBERS) throw ChatException("Bir grupta en fazla ${Content.MAX_MEMBERS} kişi olabilir")
        store.save(bigger)
        val members = bigger.members.mapNotNull { id ->
            if (id == me.public.id) Member(me.public, name()) else store.person(id)?.let { Member(it.identity, it.name) }
        }
        val invite = Content.Invite(bigger.id, bigger.key, bigger.title, members)
        members.filter { it.identity.id != me.public.id }.forEach { direct(it.identity, invite) }
        repeatHousehold(bigger.id)
        listener.onChanged()
    }

    private fun direct(to: PublicIdentity, content: Content) =
        publish(Sealer.direct(me, to, newId(), now(), Packet.CHAT, content.encode()))

    private fun name() = myName().takeIf { Content.validName(it) } ?: throw ChatException("Önce adını yaz")

    private fun newId() = MessageId(Crypto.randomBytes(MessageId.SIZE))

    companion object {
        const val OPEN_ROOM = "open"
        private val CODE = Regex("kokpit:([0-9a-f]{${PublicIdentity.SIZE * 2}})")
    }
}
