package com.ocbstd.kokpit.yanki

class ServerMember(val id: String, val name: String)

class ServerKey(val groupId: String, val key: ByteArray, val current: Boolean)

/** A Kokpit conversation. Its keys come from the server, so it also works over Bluetooth. */
class ServerChat(
    val id: Long, val title: String, val direct: Boolean, val members: List<ServerMember>, val keys: List<ServerKey>,
) {
    val chat get() = CHAT + id

    companion object {
        const val CHAT = "s:"
    }
}

/** A message as the server knows it. [clientId] is the packet id, the same as over Bluetooth. */
class ServerMessage(
    val clientId: String, val chatId: Long, val authorId: String, val authorName: String, val body: String,
    val system: Boolean, val deleted: Boolean, val files: Int, val sentAt: Long,
)

interface ServerStore {
    fun serverChats(): List<ServerChat>

    /** [people] maps the keys of members' phones to their user ids. */
    fun replaceServer(chats: List<ServerChat>, people: Map<String, String>)
    fun userOf(identity: String): String?
    fun add(message: ChatMessage): Boolean

    /** Changes the text of a message we already have; null keeps it. Own ones are now on the server. */
    fun reached(messageId: String, body: String?)
}

/**
 * The conversations of a Kokpit account. The same message may arrive over Bluetooth, from the server
 * or both; its id is the same everywhere, so it is shown once. Has no Android dependency. Not thread
 * safe: call it from a single thread.
 */
class ServerCore(
    private val me: Identity,
    /** The server's own key: it signs what people write in the browser. */
    private val server: PublicIdentity,
    private val userId: String,
    private val myName: () -> String,
    private val store: ServerStore,
    private val now: () -> Long,
    private val publish: (Packet) -> Unit,
    private val storedGroupPackets: () -> List<Packet>,
    private val listener: Listener,
) {
    interface Listener {
        fun onMessage(message: ChatMessage)
        fun onChanged()
    }

    /** From Bluetooth. Returns whether the packet belongs to one of our conversations. */
    fun handle(packet: Packet): Boolean {
        if (packet.kind != Packet.GROUP) return false
        for (chat in store.serverChats()) for (key in chat.keys) {
            val opened = Sealer.openGroup(key.groupId, key.key, packet) ?: continue
            receive(packet, opened, chat)
            return true
        }
        return false
    }

    private fun receive(packet: Packet, opened: Opened, chat: ServerChat) {
        val content = Content.decode(opened.content)
        val (author, name, body) = if (opened.sender.id == server.id) {
            val relayed = content as? Content.Relayed ?: return
            Triple(relayed.userId, relayed.name, relayed.body)
        } else {
            // The name comes from the server's list, not from what the packet claims.
            val user = store.userOf(opened.sender.raw.toHex()) ?: return
            val member = chat.members.firstOrNull { it.id == user } ?: return
            Triple(user, member.name, (content as? Content.Text ?: return).body)
        }
        add(
            ChatMessage(
                packet.id.hex, chat.chat, author, name, body, packet.createdAt, now(), packet.hops, own = author == userId,
            ),
            quiet = false,
        )
    }

    private fun add(message: ChatMessage, quiet: Boolean): Boolean {
        if (!store.add(message)) return false
        if (!quiet) listener.onMessage(message)
        return true
    }

    fun send(chat: String, body: String, priority: Byte = Packet.CHAT): ChatMessage {
        val text = body.trim()
        if (text.isEmpty()) throw ChatException("Mesaj boş")
        if (text.toByteArray().size > Content.MAX_BODY) throw ChatException("Mesaj çok uzun")
        val target = store.serverChats().firstOrNull { it.chat == chat } ?: throw ChatException("Bu sohbetin üyesi değilsin")
        val key = target.keys.firstOrNull { it.current } ?: throw ChatException("Sohbet henüz eşitlenmedi")
        val content = Content.Text(myName(), text).encode()
        val packet = Sealer.group(me, key.groupId, key.key, MessageId(Crypto.randomBytes(MessageId.SIZE)), now(), priority, content)
        val message = ChatMessage(packet.id.hex, chat, userId, myName(), text, packet.createdAt, now(), 0, own = true)
        store.add(message)
        publish(packet)
        listener.onMessage(message)
        return message
    }

    /** New list of conversations from the server. */
    fun update(chats: List<ServerChat>, people: Map<String, String>) {
        store.replaceServer(chats, people)
        // Packets may have arrived over Bluetooth before the key that opens them.
        storedGroupPackets().sortedBy { it.createdAt }.forEach { handle(it) }
        listener.onChanged()
    }

    /** Messages from the server; [quiet] for the first load, which must not ring for old messages. */
    fun news(messages: List<ServerMessage>, quiet: Boolean) {
        for (m in messages) {
            val body = when {
                m.deleted -> "Bu mesaj silindi"
                m.files > 0 -> (m.body + "\n[${m.files} dosya, Kokpit'ten açılabilir]").trim()
                else -> m.body
            }
            if (body.isEmpty()) continue // its files have not been uploaded yet
            val own = m.authorId == userId && !m.system
            val message = ChatMessage(
                m.clientId, ServerChat.CHAT + m.chatId, if (m.system) "" else m.authorId, if (m.system) "" else m.authorName,
                body, m.sentAt, now(), 0, own,
            )
            add(message, quiet || own || m.system || m.deleted)
            store.reached(m.clientId, body)
        }
        if (messages.isNotEmpty()) listener.onChanged()
    }
}
