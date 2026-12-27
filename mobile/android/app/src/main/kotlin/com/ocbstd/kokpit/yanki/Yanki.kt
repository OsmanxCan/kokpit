package com.ocbstd.kokpit.yanki

import android.annotation.SuppressLint
import android.content.Context
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.webkit.CookieManager
import android.webkit.WebStorage
import com.ocbstd.kokpit.AdminLock
import java.io.IOException
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.ExecutionException
import java.util.concurrent.FutureTask

/**
 * The mesh and the conversations. Lives as long as the process and works without Bluetooth: what is
 * written while it is off leaves at the next meeting. [YankiService] adds the radio.
 */
@SuppressLint("StaticFieldLeak") // application context only
class Yanki private constructor(private val context: Context) {
    private val prefs = context.getSharedPreferences("yanki", Context.MODE_PRIVATE)
    private val main = Handler(Looper.getMainLooper())
    private val log = ArrayDeque<String>()

    /** [mesh] and [chats] may only be used on this thread. */
    val handler = Handler(HandlerThread("yanki").apply { start() }.looper)
    val db = YankiDatabase(context)
    private val secrets = Secrets(prefs, ::log)
    private val identity: Identity = secrets.load(IDENTITY)?.let(Identity::import)
        ?: Identity.create().also { secrets.save(IDENTITY, it.export()) }
    val myId: String = identity.public.id

    val mesh: MeshCore = MeshCore(
        EmergencyControl.savedNode(context) ?: Crypto.randomBytes(NODE_ID).toHex(), db, System::currentTimeMillis,
        object : MeshCore.Listener {
            override fun accept(packet: Packet) = chats.accept(packet)
            override fun onPacket(packet: Packet) {
                if (server?.handle(packet) != true) chats.handle(packet)
                if (packet.kind == Packet.GROUP) link?.kick()
            }
            override fun onPeersChanged() {
                service?.refresh()
            }
            override fun onShake(node: String) = emergency.neighbourShook(node)
            override fun log(text: String) = this@Yanki.log(text)
        },
    )

    val chats: ChatCore = ChatCore(
        identity, db, { name }, System::currentTimeMillis, { mesh.publish(it) }, db::groupPackets,
        object : ChatCore.Listener {
            override fun onMessage(message: ChatMessage) = arrived(message)
            override fun onRequest(person: Person) {
                changed(CHATS)
                service?.notifyRequest(person)
            }
            override fun onStatus(person: Person, status: Status) {
                changed(EMERGENCY)
                service?.notifyStatus(person, status)
            }
            override fun onRollCall(person: Person, group: Group, at: Long) = emergency.asked(person, group, at)
            override fun onSearch() = changed(SEARCH)
            override fun onRing() = emergency.ring()
            override fun onChanged() = changed(CHATS)
        },
    )

    /** Like [mesh] and [chats], only on the mesh thread. */
    val emergency = EmergencyControl(context, this)

    /** Which list of earthquakes we have. Not kept over restarts, so that the list comes again. */
    @Volatile
    var quakesHash = ""
        private set

    /** The Kokpit account, or null when Yankı is used without a server. */
    @Volatile
    var account: Account? = null
        private set

    /** Like [mesh] and [chats], only on the mesh thread. */
    var server: ServerCore? = null
        private set

    @Volatile
    var link: ServerLink? = null
        private set

    /** Called on the main thread with [STATUS], [CHATS], [EMERGENCY] or [SEARCH]. */
    @Volatile
    var listener: ((String) -> Unit)? = null

    /** The conversation on screen right now; it needs no notifications. */
    @Volatile
    var visibleChat: String? = null

    @Volatile
    var service: YankiService? = null

    /** The user wants Yankı on; it starts again after a reboot. */
    var enabled: Boolean
        get() = prefs.getBoolean("enabled", false)
        set(value) = prefs.edit().putBoolean("enabled", value).apply()

    /**
     * Whether the user takes part in the open room, which everyone nearby can read. Calls for help
     * from strangers arrive either way, and packets are always carried on.
     */
    var openRoom: Boolean
        get() = prefs.getBoolean("open_room", false)
        set(value) = prefs.edit().putBoolean("open_room", value).apply()

    var name: String
        get() = prefs.getString("name", "").orEmpty()
        set(value) = prefs.edit().putString("name", value).apply()

    /** A screen is in front. */
    val onScreen get() = screens > 0

    @Volatile
    private var screens = 0

    /** From each activity when it appears and disappears. The next one appears before the last one is gone. */
    fun screen(shown: Boolean) {
        screens += if (shown) 1 else -1
        if (shown) link?.kick()
    }

    /** The panel's own chat is on screen; it shows new messages itself. */
    @Volatile
    var panelChat = false

    /** Whether anyone needs the server right now. */
    val active get() = service != null || onScreen

    init {
        handler.post(::trim)
        secrets.load(ACCOUNT)?.let { Account.decode(it.toString(Charsets.UTF_8)) }?.let(::attach)
        handler.post(emergency::restore)
    }

    /** Drops expired packets. */
    fun trim() {
        val now = System.currentTimeMillis()
        val expired = now - MeshCore.LIFETIME_MS
        db.trim(expired, if (account != null) now - KEEP_UNSENT_MS else expired)
        db.trimSightings(expired)
        for (g in db.groups()) {
            try {
                chats.repeatHousehold(g.id, now - REPEAT_HOME_MS)
            } catch (e: ChatException) {
                log("daire bilgisi yenilenemedi: ${e.message}")
            }
        }
    }

    // ---- the Kokpit account ------------------------------------------------------------------

    /** Blocks; call it from a background thread. */
    fun signIn(url: String, username: String, password: String, code: String, device: String) {
        val a = ServerApi(url, null).enroll(username, password, code, device, identity.public)
        onMesh {
            detach()
            secrets.save(ACCOUNT, a.encode().toByteArray())
            if (name.isEmpty()) name = clip(a.displayName)
            attach(a)
        }
    }

    /** Blocks. The phone forgets the account even if the server can't be told right now. */
    fun signOut() {
        val a = account ?: return
        onMesh(::detach)
        try {
            ServerApi(a.url, a.token).removeDevice(a.deviceId)
        } catch (e: IOException) {
            log("sunucuya çıkış bildirilemedi: ${e.message}")
        }
    }

    private fun attach(a: Account) {
        account = a
        server = ServerCore(
            identity, a.server, a.userId, { clip(a.displayName) }, db, System::currentTimeMillis,
            {
                mesh.publish(it)
                link?.kick()
            },
            db::groupPackets,
            object : ServerCore.Listener {
                override fun onMessage(message: ChatMessage) = arrived(message)
                override fun onChanged() = changed(CHATS)
            },
        )
        link = ServerLink(context, this, a).also { it.start() }
        changed(STATUS)
    }

    private fun detach() {
        link?.stop()
        link = null
        server = null
        account = null
        secrets.remove(ACCOUNT)
        syncState = SyncState()
        quakesHash = ""
        db.forgetServer()
        main.post {
            AdminLock.lock()
            try { // what the panel's screens kept in this phone
                CookieManager.getInstance().removeAllCookies(null)
                WebStorage.getInstance().deleteAllData()
            } catch (e: RuntimeException) {
                log("panel verisi silinemedi: ${e.message}")
            }
        }
        changed(STATUS)
        changed(CHATS)
    }

    var syncState: SyncState
        get() = SyncState(
            prefs.getLong("sync_cursor", 0), prefs.getLong("sync_changed", 0), prefs.getLong("sync_carry", 0),
            prefs.getString("sync_chats", "").orEmpty(), prefs.getLong("sync_notices", 0),
        )
        private set(value) = prefs.edit().putLong("sync_cursor", value.cursor).putLong("sync_changed", value.changed)
            .putLong("sync_carry", value.carry).putString("sync_chats", value.chatsHash).putLong("sync_notices", value.notices).apply()

    /** On the mesh thread. The state is saved last: after a crash the same news simply comes again. */
    fun apply(result: SyncResult, first: Boolean) {
        val s = server ?: return
        result.chats?.let { s.update(it, result.people) }
        s.news(result.messages, quiet = first)
        if (first) result.messages.map { ServerChat.CHAT + it.chatId }.distinct().forEach(db::markSeen)
        db.uploaded(result.accepted)
        for (p in result.packets) mesh.inject(p)
        // The server made these itself; it doesn't need them back.
        db.uploaded(result.packets.map { it.id.hex })
        syncState = result.state
        result.quakes?.let(emergency::quakes)
        result.notices.forEach { service?.notifyNotice(it) }
        quakesHash = result.quakesHash
    }

    /** Runs [block] on the mesh thread and waits for it. */
    fun <T> onMesh(block: () -> T): T {
        val task = FutureTask(block)
        handler.post(task)
        return try {
            task.get()
        } catch (e: ExecutionException) {
            throw e.cause ?: e
        }
    }

    fun send(chat: String, body: String): ChatMessage =
        if (chat.startsWith(ServerChat.CHAT)) {
            (server ?: throw ChatException("Bir Kokpit sunucusuna bağlı değilsin")).send(chat, body)
        } else if (chat == ChatCore.OPEN_ROOM && !openRoom) {
            throw ChatException("Açık oda kapalı")
        } else {
            chats.send(chat, body)
        }

    /** Tells everyone except [untold] how we are. Nothing that goes wrong with one may stop the others. */
    fun report(status: Status, untold: Set<String>, nearby: Boolean) {
        val people = db.people().filter { it.trust == Trust.CONTACT }.map { "u:${it.id}" }
        val groups = db.groups().map { "g:${it.id}" }
        chats.report(status, (people + groups).filter { it !in untold }, nearby)
        val s = server ?: return
        for (chat in db.serverChats()) {
            if (chat.chat in untold) continue
            try {
                s.send(chat.chat, status.describe(), status.priority)
            } catch (e: ChatException) {
                log("${chat.title}: durum gönderilemedi: ${e.message}")
            }
        }
    }

    private fun arrived(message: ChatMessage) {
        changed(CHATS)
        if (message.own || message.chat == ChatCore.OPEN_ROOM && !openRoom) return
        log("mesaj geldi (${if (message.hops == 0) "sunucudan" else "${message.hops}. telefon"})")
        if (visibleChat != message.chat && !(panelChat && message.chat.startsWith(ServerChat.CHAT))) service?.notifyMessage(message)
    }

    /** Account names can be longer than names on the mesh. */
    private fun clip(text: String): String {
        var t = text.trim()
        while (t.toByteArray().size > Content.MAX_NAME) t = t.dropLast(1)
        return if (Content.validName(t)) t else "?"
    }

    fun changed(event: String) {
        main.post { listener?.invoke(event) }
    }

    fun log(text: String) {
        val line = SimpleDateFormat("HH:mm:ss", Locale.ROOT).format(Date()) + "  " + text
        synchronized(log) {
            log.addLast(line)
            while (log.size > MAX_LOG) log.removeFirst()
        }
        changed(STATUS)
    }

    val logLines: List<String> get() = synchronized(log) { log.toList() }

    companion object {
        const val STATUS = "status"
        const val CHATS = "chats"
        const val EMERGENCY = "emergency"
        const val SEARCH = "search"
        const val NODE_ID = 8
        private const val MAX_LOG = 400
        private const val IDENTITY = "identity"
        private const val ACCOUNT = "account"

        /** Well before the packet that carries it expires. */
        private const val REPEAT_HOME_MS = 2L * 24 * 60 * 60 * 1000

        /** The server accepts messages up to 30 days old. */
        private const val KEEP_UNSENT_MS = 30L * 24 * 60 * 60 * 1000

        @SuppressLint("StaticFieldLeak")
        @Volatile
        private var instance: Yanki? = null

        fun get(context: Context): Yanki = instance ?: synchronized(this) {
            instance ?: Yanki(context.applicationContext).also { instance = it }
        }
    }
}
