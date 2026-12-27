package com.ocbstd.kokpit.yanki

import android.content.ContentValues
import android.content.Context
import android.database.Cursor
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import org.json.JSONObject

class ChatSummary(val chat: String, val last: ChatMessage?, val unread: Int)

/** Everything Yankı keeps on this phone. Safe to use from several threads. */
class YankiDatabase(context: Context) :
    SQLiteOpenHelper(context, "yanki1.db", null, 3), PacketStore, ChatStore, ServerStore {

    override fun onConfigure(db: SQLiteDatabase) {
        db.enableWriteAheadLogging()
    }

    override fun onCreate(db: SQLiteDatabase) {
        // raw is emptied when space runs out; the id stays so the packet isn't fetched again.
        db.execSQL(
            """CREATE TABLE packets (
                id TEXT PRIMARY KEY NOT NULL, created_at INTEGER NOT NULL, kind INTEGER NOT NULL,
                priority INTEGER NOT NULL, own INTEGER NOT NULL, uploaded INTEGER NOT NULL DEFAULT 0, raw BLOB
            )""",
        )
        db.execSQL("CREATE INDEX packets_order ON packets (priority DESC, created_at DESC)")
        db.execSQL(
            """CREATE TABLE people (
                id TEXT PRIMARY KEY NOT NULL, keys BLOB NOT NULL, name TEXT NOT NULL, alias TEXT NOT NULL,
                trust TEXT NOT NULL, verified INTEGER NOT NULL
            )""",
        )
        db.execSQL(
            """CREATE TABLE groups_ (
                id TEXT PRIMARY KEY NOT NULL, secret BLOB NOT NULL, title TEXT NOT NULL, members TEXT NOT NULL
            )""",
        )
        db.execSQL(
            """CREATE TABLE messages (
                id TEXT PRIMARY KEY NOT NULL, chat TEXT NOT NULL, sender_id TEXT NOT NULL, sender_name TEXT NOT NULL,
                body TEXT NOT NULL, created_at INTEGER NOT NULL, received_at INTEGER NOT NULL, hops INTEGER NOT NULL,
                own INTEGER NOT NULL, delivered INTEGER NOT NULL DEFAULT 0, seen INTEGER NOT NULL DEFAULT 0
            )""",
        )
        db.execSQL("CREATE INDEX messages_chat ON messages (chat, created_at)")
        db.execSQL("CREATE TABLE server_chats (id INTEGER PRIMARY KEY NOT NULL, data TEXT NOT NULL)")
        db.execSQL("CREATE TABLE server_people (identity TEXT PRIMARY KEY NOT NULL, user_id TEXT NOT NULL)")
        createStatuses(db)
        createSearch(db)
    }

    private fun createStatuses(db: SQLiteDatabase) = db.execSQL(
        """CREATE TABLE statuses (
            person_id TEXT PRIMARY KEY NOT NULL, content BLOB NOT NULL, at INTEGER NOT NULL, open INTEGER NOT NULL
        )""",
    )

    override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) {
        if (oldVersion < 2) createStatuses(db)
        if (oldVersion < 3) createSearch(db)
    }

    private fun createSearch(db: SQLiteDatabase) {
        db.execSQL(
            """CREATE TABLE sightings (
                id TEXT PRIMARY KEY NOT NULL, beacon TEXT NOT NULL, latitude REAL NOT NULL, longitude REAL NOT NULL,
                accuracy INTEGER NOT NULL, rssi INTEGER NOT NULL, at INTEGER NOT NULL
            )""",
        )
        db.execSQL("CREATE INDEX sightings_at ON sightings (at)")
        db.execSQL(
            """CREATE TABLE households (
                group_id TEXT NOT NULL, person_id TEXT NOT NULL, flat TEXT NOT NULL, people INTEGER NOT NULL,
                note TEXT NOT NULL, at INTEGER NOT NULL, PRIMARY KEY (group_id, person_id)
            )""",
        )
        db.execSQL(
            """CREATE TABLE marks (
                group_id TEXT NOT NULL, person_id TEXT NOT NULL, fine INTEGER NOT NULL, by_id TEXT NOT NULL,
                at INTEGER NOT NULL, PRIMARY KEY (group_id, person_id)
            )""",
        )
        db.execSQL("CREATE TABLE roll_calls (group_id TEXT PRIMARY KEY NOT NULL, by_id TEXT NOT NULL, at INTEGER NOT NULL)")
    }

    // ---- packets -----------------------------------------------------------------------------

    override fun add(packet: Packet, own: Boolean): Boolean = insert(
        "packets",
        ContentValues().apply {
            put("id", packet.id.hex)
            put("created_at", packet.createdAt)
            put("kind", packet.kind.toInt())
            put("priority", packet.priority.toInt())
            put("own", if (own) 1 else 0)
            put("raw", packet.encode())
        },
    )

    override fun has(id: MessageId): Boolean =
        readableDatabase.rawQuery("SELECT 1 FROM packets WHERE id = ?", arrayOf(id.hex)).use { it.moveToFirst() }

    override fun waiting(since: Long, limit: Int): List<Packet> = packets(
        "created_at >= $since ORDER BY priority DESC, created_at DESC LIMIT $limit",
    )

    fun groupPackets(): List<Packet> = packets("kind = ${Packet.GROUP}")

    private fun packets(where: String): List<Packet> =
        readableDatabase.rawQuery("SELECT raw FROM packets WHERE raw IS NOT NULL AND $where", null)
            .all { Packet.decode(it.getBlob(0)) }.filterNotNull()

    /** Group packets the server has not seen yet, oldest first. Also other people's: we may be their bridge. */
    fun toUpload(limit: Int): List<Packet> = packets("kind = ${Packet.GROUP} AND uploaded = 0 ORDER BY created_at LIMIT $limit")

    fun uploaded(ids: List<String>) {
        for (id in ids) writableDatabase.execSQL("UPDATE packets SET uploaded = 1 WHERE id = ?", arrayOf(id))
    }

    /**
     * Forgets packets created before [before] and keeps other people's within a limit. Own packets
     * are never the victim; those the server still waits for stay until [beforeOwn].
     */
    fun trim(before: Long, beforeOwn: Long) {
        val db = writableDatabase
        db.execSQL(
            "DELETE FROM packets WHERE created_at < $beforeOwn OR " +
                "(created_at < $before AND NOT (own = 1 AND kind = ${Packet.GROUP} AND uploaded = 0))",
        )
        db.execSQL(
            "UPDATE packets SET raw = NULL WHERE own = 0 AND raw IS NOT NULL AND id NOT IN (" +
                "SELECT id FROM packets WHERE own = 0 AND raw IS NOT NULL " +
                "ORDER BY priority DESC, created_at DESC LIMIT $MAX_CARRIED)",
        )
    }

    fun trimSightings(before: Long) {
        writableDatabase.execSQL(
            "DELETE FROM sightings WHERE at < $before OR id NOT IN (SELECT id FROM sightings ORDER BY at DESC LIMIT $MAX_SIGHTINGS)",
        )
    }

    fun carried(): Int = count("SELECT COUNT(*) FROM packets WHERE own = 0 AND raw IS NOT NULL")

    // ---- people and groups -------------------------------------------------------------------

    override fun person(id: String): Person? =
        readableDatabase.rawQuery("$PEOPLE WHERE id = ?", arrayOf(id)).all(::person).firstOrNull()

    fun people(): List<Person> = readableDatabase.rawQuery(PEOPLE, null).all(::person).filterNotNull()

    private fun person(c: Cursor): Person? {
        val keys = PublicIdentity.parse(c.getBlob(0)) ?: return null
        return Person(keys, c.getString(1), c.getString(2), Trust.valueOf(c.getString(3)), c.getInt(4) != 0)
    }

    override fun save(person: Person) = replace(
        "people",
        ContentValues().apply {
            put("id", person.id)
            put("keys", person.identity.raw)
            put("name", person.name)
            put("alias", person.alias)
            put("trust", person.trust.name)
            put("verified", if (person.verified) 1 else 0)
        },
    )

    override fun group(id: String): Group? =
        readableDatabase.rawQuery("$GROUPS WHERE id = ?", arrayOf(id)).all(::group).firstOrNull()

    override fun groups(): List<Group> = readableDatabase.rawQuery(GROUPS, null).all(::group)

    private fun group(c: Cursor) = Group(c.getString(0), c.getBlob(1), c.getString(2), c.getString(3).split(","))

    override fun save(group: Group) = replace(
        "groups_",
        ContentValues().apply {
            put("id", group.id)
            put("secret", group.key)
            put("title", group.title)
            put("members", group.members.joinToString(","))
        },
    )

    // ---- messages ----------------------------------------------------------------------------

    override fun add(message: ChatMessage): Boolean = insert(
        "messages",
        ContentValues().apply {
            put("id", message.id)
            put("chat", message.chat)
            put("sender_id", message.senderId)
            put("sender_name", message.senderName)
            put("body", message.body)
            put("created_at", message.createdAt)
            put("received_at", message.receivedAt)
            put("hops", message.hops)
            put("own", if (message.own) 1 else 0)
            put("seen", if (message.own) 1 else 0)
        },
    )

    override fun delivered(messageId: String, chat: String) {
        writableDatabase.execSQL("UPDATE messages SET delivered = 1 WHERE id = ? AND chat = ? AND own = 1", arrayOf(messageId, chat))
    }

    override fun received(chat: String, limit: Int): List<MessageId> =
        readableDatabase.rawQuery(
            "SELECT id FROM messages WHERE chat = ? AND own = 0 ORDER BY created_at DESC LIMIT $limit", arrayOf(chat),
        ).all { MessageId(it.getString(0).fromHex()) }

    /** Newest first, with whether each one was delivered. */
    fun messages(chat: String, limit: Int): List<Pair<ChatMessage, Boolean>> =
        readableDatabase.rawQuery(
            "$MESSAGES WHERE chat = ? ORDER BY created_at DESC, received_at DESC LIMIT $limit", arrayOf(chat),
        ).all { message(it) to (it.getInt(9) != 0) }

    fun markSeen(chat: String) {
        writableDatabase.execSQL("UPDATE messages SET seen = 1 WHERE chat = ? AND seen = 0", arrayOf(chat))
    }

    fun summary(chat: String): ChatSummary {
        val last = readableDatabase.rawQuery(
            "$MESSAGES WHERE chat = ? ORDER BY created_at DESC, received_at DESC LIMIT 1", arrayOf(chat),
        ).all(::message).firstOrNull()
        return ChatSummary(chat, last, count("SELECT COUNT(*) FROM messages WHERE chat = ? AND seen = 0", chat))
    }

    fun deleteMessages(chat: String) {
        writableDatabase.delete("messages", "chat = ?", arrayOf(chat))
    }

    private fun message(c: Cursor) = ChatMessage(
        c.getString(0), c.getString(1), c.getString(2), c.getString(3), c.getString(4),
        c.getLong(5), c.getLong(6), c.getInt(7), c.getInt(8) != 0,
    )

    // ---- emergencies -------------------------------------------------------------------------

    override fun save(status: PersonStatus): Boolean {
        val old = status(status.personId)
        if (old != null && old.at >= status.at) return false
        replace(
            "statuses",
            ContentValues().apply {
                put("person_id", status.personId)
                put("content", Content.Report(status.status).encode())
                put("at", status.at)
                put("open", if (status.open) 1 else 0)
            },
        )
        return true
    }

    fun status(personId: String): PersonStatus? =
        readableDatabase.rawQuery("$STATUSES WHERE person_id = ?", arrayOf(personId)).all(::status).firstOrNull()

    /** Newest first. */
    fun statuses(since: Long): List<PersonStatus> =
        readableDatabase.rawQuery("$STATUSES WHERE at >= $since ORDER BY at DESC", null).all(::status).filterNotNull()

    fun forgetStatus(personId: String) {
        writableDatabase.delete("statuses", "person_id = ?", arrayOf(personId))
    }

    override fun save(id: String, sighting: Sighting) {
        insert(
            "sightings",
            ContentValues().apply {
                put("id", id)
                put("beacon", sighting.beacon)
                put("latitude", sighting.place.latitude)
                put("longitude", sighting.place.longitude)
                put("accuracy", sighting.place.accuracyM)
                put("rssi", sighting.rssi)
                put("at", sighting.at)
            },
        )
    }

    /** Newest first. Limited: anyone can send them. */
    fun sightings(since: Long): List<Sighting> = readableDatabase.rawQuery(
        "SELECT beacon, latitude, longitude, accuracy, rssi, at FROM sightings WHERE at >= $since ORDER BY at DESC LIMIT 2000", null,
    ).all { Sighting(it.getString(0), Place(it.getDouble(1), it.getDouble(2), it.getInt(3), it.getLong(5)), it.getInt(4), it.getLong(5)) }

    // ---- roll calls --------------------------------------------------------------------------

    override fun save(household: Household) {
        if ((household(household.groupId, household.personId)?.at ?: -1) >= household.at) return
        replace(
            "households",
            ContentValues().apply {
                put("group_id", household.groupId)
                put("person_id", household.personId)
                put("flat", household.flat)
                put("people", household.people)
                put("note", household.note)
                put("at", household.at)
            },
        )
    }

    override fun household(groupId: String, personId: String): Household? = households(groupId).firstOrNull { it.personId == personId }

    fun households(groupId: String): List<Household> = readableDatabase.rawQuery(
        "SELECT person_id, flat, people, note, at FROM households WHERE group_id = ?", arrayOf(groupId),
    ).all { Household(groupId, it.getString(0), it.getString(1), it.getInt(2), it.getString(3), it.getLong(4)) }

    override fun save(mark: Mark) {
        if ((marks(mark.groupId).firstOrNull { it.personId == mark.personId }?.at ?: -1) >= mark.at) return
        replace(
            "marks",
            ContentValues().apply {
                put("group_id", mark.groupId)
                put("person_id", mark.personId)
                put("fine", if (mark.fine) 1 else 0)
                put("by_id", mark.byId)
                put("at", mark.at)
            },
        )
    }

    fun marks(groupId: String): List<Mark> = readableDatabase.rawQuery(
        "SELECT person_id, fine, by_id, at FROM marks WHERE group_id = ?", arrayOf(groupId),
    ).all { Mark(groupId, it.getString(0), it.getInt(1) != 0, it.getString(2), it.getLong(3)) }

    override fun save(call: RollCall): Boolean {
        if ((rollCall(call.groupId)?.at ?: -1) >= call.at) return false
        replace(
            "roll_calls",
            ContentValues().apply {
                put("group_id", call.groupId)
                put("by_id", call.byId)
                put("at", call.at)
            },
        )
        return true
    }

    fun rollCall(groupId: String): RollCall? =
        readableDatabase.rawQuery("SELECT by_id, at FROM roll_calls WHERE group_id = ?", arrayOf(groupId))
            .all { RollCall(groupId, it.getString(0), it.getLong(1)) }.firstOrNull()

    private fun status(c: Cursor): PersonStatus? {
        val content = Content.decode(c.getBlob(1)) as? Content.Report ?: return null
        return PersonStatus(c.getString(0), content.status, c.getLong(2), c.getInt(3) != 0)
    }

    // ---- the Kokpit account ------------------------------------------------------------------

    override fun serverChats(): List<ServerChat> =
        readableDatabase.rawQuery("SELECT data FROM server_chats", null).all { ServerApi.chat(JSONObject(it.getString(0))) }

    override fun replaceServer(chats: List<ServerChat>, people: Map<String, String>) {
        val db = writableDatabase
        db.beginTransaction()
        try {
            db.delete("server_chats", null, null)
            db.delete("server_people", null, null)
            for (c in chats) {
                db.execSQL("INSERT INTO server_chats (id, data) VALUES (?, ?)", arrayOf<Any>(c.id, ServerApi.encode(c).toString()))
            }
            for ((identity, user) in people) {
                db.execSQL("INSERT OR REPLACE INTO server_people (identity, user_id) VALUES (?, ?)", arrayOf<Any>(identity, user))
            }
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
    }

    override fun userOf(identity: String): String? =
        readableDatabase.rawQuery("SELECT user_id FROM server_people WHERE identity = ?", arrayOf(identity))
            .all { it.getString(0) }.firstOrNull()

    override fun reached(messageId: String, body: String?) {
        writableDatabase.execSQL(
            "UPDATE messages SET delivered = own, body = COALESCE(?, body) WHERE id = ?", arrayOf(body, messageId),
        )
    }

    /** Signing out: the account's conversations leave this phone. */
    fun forgetServer() {
        replaceServer(emptyList(), emptyMap())
        writableDatabase.delete("messages", "chat LIKE '${ServerChat.CHAT}%'", null)
        writableDatabase.execSQL("UPDATE packets SET uploaded = 0")
    }

    // ---- helpers -----------------------------------------------------------------------------

    private fun insert(table: String, values: ContentValues) =
        writableDatabase.insertWithOnConflict(table, null, values, SQLiteDatabase.CONFLICT_IGNORE) != -1L

    private fun replace(table: String, values: ContentValues) {
        writableDatabase.insertWithOnConflict(table, null, values, SQLiteDatabase.CONFLICT_REPLACE)
    }

    private fun count(sql: String, vararg args: String): Int =
        readableDatabase.rawQuery(sql, args).use { if (it.moveToFirst()) it.getInt(0) else 0 }

    private fun <T> Cursor.all(read: (Cursor) -> T): List<T> =
        use { buildList { while (it.moveToNext()) add(read(it)) } }

    private companion object {
        /** Other people's packets, at most 4 KB each. */
        const val MAX_CARRIED = 5000
        const val MAX_SIGHTINGS = 5000
        const val PEOPLE = "SELECT keys, name, alias, trust, verified FROM people"
        const val GROUPS = "SELECT id, secret, title, members FROM groups_"
        const val STATUSES = "SELECT person_id, content, at, open FROM statuses"
        const val MESSAGES =
            "SELECT id, chat, sender_id, sender_name, body, created_at, received_at, hops, own, delivered FROM messages"
    }
}
